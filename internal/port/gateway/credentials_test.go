package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// pooled returns a provider with credentials of the labels, whose secrets
// are "sk-" and the label.
func pooled(name, url string, labels ...string) upstream.Provider {
	p := newProvider(name, "openai-compatible", map[string]string{"openai": url + "/v1"})
	p.Credential = ""
	for _, l := range labels {
		p.Credentials = append(p.Credentials, upstream.Credential{ID: uuid.NewV7(), ProviderID: p.ID, Label: l, Secret: "sk-" + l})
	}
	return p
}

// byKey answers like openAIUpstream, but with the status of the key the
// request carries, when it has one.
type byKey struct {
	mu     sync.Mutex
	status map[string]int
	calls  map[string]int
}

func (b *byKey) handle(w http.ResponseWriter, r *http.Request, body []byte) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer sk-")
	b.mu.Lock()
	b.calls[key]++
	status := b.status[key]
	b.mu.Unlock()
	switch status {
	case 0, 200:
		openAIUpstream(w, r, body)
	case 401:
		writeBody(w, 401, `{"error":{"message":"invalid api key","type":"invalid_request_error"}}`)
	case 429:
		writeBody(w, 429, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	default:
		writeBody(w, status, `{"error":{"message":"busy","type":"server_error"}}`)
	}
}

func (b *byKey) set(key string, status int) {
	b.mu.Lock()
	b.status[key] = status
	b.mu.Unlock()
}

func (b *byKey) count(key string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[key]
}

func newByKey() *byKey { return &byKey{status: map[string]int{}, calls: map[string]int{}} }

func TestCredentialRateLimitFailsOverWithinProvider(t *testing.T) {
	keys := newByKey()
	up := newFake(t, keys.handle)
	p := pooled("pool", up.srv.URL, "k1", "k2")
	store := &cooldownStore{ch: make(chan struct{}, 4)}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("pool", "up-model", 0, 0))},
		func(o *Options) { o.Cooldowns = store })
	keys.set("k1", 429)
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	rec := e.rec.last(t)
	if rec.Credential != "k2" || rec.Attempts != 2 || rec.Provider != "pool" {
		t.Errorf("record %+v", rec)
	}
	<-store.ch
	if want := "pool|up-model|" + p.Credentials[0].ID.String(); store.got[0].Target != want || !store.got[0].RateLimit {
		t.Errorf("cooldown %+v, want target %s", store.got[0], want)
	}
	// k1 cools down; k2 takes the next request at once.
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if keys.count("k1") != 1 || keys.count("k2") != 2 {
		t.Errorf("calls k1 %d, k2 %d", keys.count("k1"), keys.count("k2"))
	}
	// With every key rate limited weir answers 429 itself.
	keys.set("k2", 429)
	e.clock.advance(time.Second)
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Errorf("all keys limited: %d %v", r.status, r.header)
	}
}

func TestOverloadCoolsEveryCredential(t *testing.T) {
	keys := newByKey()
	up := newFake(t, keys.handle)
	other := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{pooled("pool", up.srv.URL, "k1", "k2"), newProvider("b", "openai-compatible", map[string]string{"openai": other.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("pool", "up-model", 10, 0), target("b", "up-model", 0, 0))})
	keys.set("k1", 529)
	keys.set("k2", 529)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 || e.rec.last(t).Provider != "b" {
		t.Fatalf("status %d, record %+v", r.status, e.rec.last(t))
	}
	// One overloaded answer kept the whole target out: k2 was never asked.
	if keys.count("k1")+keys.count("k2") != 1 {
		t.Errorf("calls k1 %d, k2 %d", keys.count("k1"), keys.count("k2"))
	}
}

func TestStickySessionsKeepTheirCredential(t *testing.T) {
	keys := newByKey()
	up := newFake(t, keys.handle)
	p := pooled("pool", up.srv.URL, "k1", "k2", "k3")
	rt := newRoute("m", routing.StrategyPriority, target("pool", "up-model", 0, 0))
	rt.Sticky, rt.Stickiness = true, routing.StickySession
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt})
	session := func(i int) string {
		r := e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"),
			map[string]string{"Authorization": "Bearer " + e.key, "X-Session-Id": "s" + strconv.Itoa(i)})
		if r.status != 200 {
			t.Fatalf("status %d", r.status)
		}
		return e.rec.last(t).Credential
	}
	first := map[int]string{}
	used := map[string]int{}
	for i := range 30 {
		first[i] = session(i)
		used[first[i]]++
		if again := session(i); again != first[i] {
			t.Fatalf("session %d moved from %s to %s", i, first[i], again)
		}
	}
	if len(used) != 3 {
		t.Errorf("sessions spread over %v", used)
	}
	// Without k1, only k1's sessions move.
	e.data.Providers[0].Credentials[0].Disabled = true
	e.apply()
	for i := range 30 {
		if got := session(i); got != first[i] && first[i] != "k1" || got == "k1" {
			t.Errorf("session %d of %s went to %s", i, first[i], got)
		}
	}
}

func TestProberRecoversCredential(t *testing.T) {
	keys := newByKey()
	up := newFake(t, keys.handle)
	p := pooled("pool", up.srv.URL, "k1", "k2", "k3")
	p.Credentials[1].Disabled, p.Credentials[1].DisabledBy = true, upstream.DisabledAuto
	p.Credentials[2].Disabled, p.Credentials[2].DisabledBy = true, upstream.DisabledAdmin
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("pool", "up-model", 0, 0))})
	var got []string
	prober := e.gw.NewProber(ProberOptions{MinBackoff: time.Second, RecoverCredential: func(_ context.Context, _ upstream.Provider, c upstream.Credential) (bool, error) {
		got = append(got, c.Label)
		return true, nil
	}})
	keys.set("k2", 401)
	prober.Round(t.Context())
	e.clock.advance(time.Second)
	prober.Round(t.Context())
	if len(got) != 0 || keys.count("k2") != 1 {
		t.Fatalf("recovered %v, k2 probed %d times", got, keys.count("k2"))
	}
	keys.set("k2", 200)
	e.clock.advance(2 * time.Second)
	prober.Round(t.Context())
	if len(got) != 1 || got[0] != "k2" || keys.count("k3") != 0 {
		t.Errorf("recovered %v; k3 probed %d times", got, keys.count("k3"))
	}

	// The admin test picks a credential by label, or the first enabled one.
	if _, err := e.gw.Probe(t.Context(), p, "nope", "", "up-model", nil); err == nil {
		t.Error("probed with an unknown credential")
	}
	res, err := e.gw.Probe(t.Context(), p, "K3", "", "up-model", nil)
	if err != nil || len(res) != 1 || !res[0].OK || keys.count("k3") != 1 {
		t.Errorf("probe with k3: %+v %v", res, err)
	}
}

func TestSplitID(t *testing.T) {
	id := uuid.NewV7()
	for _, c := range []struct {
		in, prov, model string
		cred            bool
	}{
		{"a|m", "a", "m", false},
		{"a|m@1|x", "a", "m@1|x", false},
		{"a|m|" + id.String(), "a", "m", true},
	} {
		prov, model, cred, ok := splitID(c.in)
		if prov != c.prov || model != c.model || ok != c.cred || ok && cred != id {
			t.Errorf("splitID(%q) = %q %q %v %v", c.in, prov, model, cred, ok)
		}
	}
}

func TestChooseCredential(t *testing.T) {
	off := []upstream.Credential{{Label: "a", Disabled: true}, {Label: "b", Disabled: true}}
	if c, err := chooseCredential(off, ""); err != nil || c.Label != "a" {
		t.Errorf("all off: %+v %v", c, err)
	}
	if c, err := chooseCredential(off, off[1].ID.String()); err != nil || c.Label != "a" {
		// Zero IDs: the first matches.
		t.Errorf("by ID: %+v %v", c, err)
	}
	if c, err := chooseCredential(nil, ""); err != nil || c != nil {
		t.Errorf("empty pool: %+v %v", c, err)
	}
	if labelOf(nil) != "" || labelOf(&off[1]) != "b" {
		t.Error("labelOf")
	}
	var m *Metrics
	m.disableCredential(t.Context(), "p", "c")
	m.disable(t.Context(), "p")
}
