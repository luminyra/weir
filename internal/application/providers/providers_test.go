package providers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// world fakes every port of the service in memory.
type world struct {
	providers map[uuid.UUID]upstream.Provider
	changes   []string
	auditFail error
	events    []string
	spread    int
	read      []upstream.Quota
	probed    string
	renamed   []string
	fail      error
	proxies   map[uuid.UUID]upstream.Proxy
	proxyMu   sync.Mutex // CheckProxies records its tests at once
	listed    []string
	listErr   error
	listedFor string
}

func newWorld() *world {
	return &world{providers: map[uuid.UUID]upstream.Provider{}, proxies: map[uuid.UUID]upstream.Proxy{}}
}

func (w *world) Provider(_ context.Context, id uuid.UUID) (upstream.Provider, error) {
	if p, ok := w.providers[id]; ok {
		p.Credentials = slices.Clone(p.Credentials)
		return p, nil
	}
	return upstream.Provider{}, domain.ErrNotFound
}

func (w *world) Providers(context.Context) ([]upstream.Provider, error) {
	var out []upstream.Provider
	for _, p := range w.providers {
		p.Credentials = slices.Clone(p.Credentials)
		out = append(out, p)
	}
	return out, w.fail
}

func (w *world) ProvidersPage(ctx context.Context, _ page.Query) (page.Page[upstream.Provider], error) {
	list, err := w.Providers(ctx)
	return page.Page[upstream.Provider]{Items: list}, err
}

func (w *world) CreateProvider(_ context.Context, p *upstream.Provider) error {
	p.ID = uuid.NewV7()
	if p.Credential != "" {
		p.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: p.ID, Label: upstream.DefaultCredential, Secret: p.Credential}}
		p.Credential = ""
	}
	w.providers[p.ID] = *p
	return nil
}

func (w *world) RenameTargets(_ context.Context, old, new string) (int, error) {
	w.renamed = append(w.renamed, old+"->"+new)
	return 1, nil
}

func (w *world) UpdateProvider(_ context.Context, p *upstream.Provider) error {
	stored := *p
	stored.Credentials = w.providers[p.ID].Credentials
	w.providers[p.ID] = stored
	return nil
}

func (w *world) DeleteProvider(_ context.Context, id uuid.UUID) error {
	delete(w.providers, id)
	return nil
}

func (w *world) setDisabled(id uuid.UUID, off bool, reason string) (bool, error) {
	p, ok := w.providers[id]
	if !ok || p.Disabled == off {
		return false, w.fail
	}
	p.Disabled, p.DisabledReason = off, reason
	w.providers[id] = p
	return true, nil
}

func (w *world) DisableProvider(_ context.Context, id uuid.UUID, reason string) (bool, error) {
	return w.setDisabled(id, true, reason)
}

func (w *world) EnableProvider(_ context.Context, id uuid.UUID) (bool, error) {
	return w.setDisabled(id, false, "")
}

func (w *world) editCredential(id uuid.UUID, fn func(p *upstream.Provider, i int) bool) bool {
	for pid, p := range w.providers {
		for i, c := range p.Credentials {
			if c.ID == id {
				p.Credentials = slices.Clone(p.Credentials)
				ok := fn(&p, i)
				w.providers[pid] = p
				return ok
			}
		}
	}
	return false
}

func (w *world) CreateCredential(_ context.Context, c *upstream.Credential) error {
	c.ID = uuid.NewV7()
	p := w.providers[c.ProviderID]
	p.Credentials = append(slices.Clone(p.Credentials), *c)
	w.providers[c.ProviderID] = p
	return nil
}

func (w *world) UpdateCredential(_ context.Context, c *upstream.Credential) error {
	w.editCredential(c.ID, func(p *upstream.Provider, i int) bool { p.Credentials[i] = *c; return true })
	return w.fail
}

func (w *world) DeleteCredential(_ context.Context, id uuid.UUID) error {
	w.editCredential(id, func(p *upstream.Provider, i int) bool {
		p.Credentials = slices.Delete(p.Credentials, i, i+1)
		return true
	})
	return nil
}

func (w *world) DisableCredential(_ context.Context, id uuid.UUID, reason string) (bool, error) {
	return w.editCredential(id, func(p *upstream.Provider, i int) bool {
		c := &p.Credentials[i]
		if c.Disabled {
			return false
		}
		c.Disabled, c.DisabledReason = true, reason
		return true
	}), nil
}

func (w *world) EnableCredential(_ context.Context, id uuid.UUID) (bool, error) {
	return w.editCredential(id, func(p *upstream.Provider, i int) bool {
		c := &p.Credentials[i]
		if !c.Disabled {
			return false
		}
		c.Disabled = false
		return true
	}), nil
}

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (w *world) Endpoints(p *upstream.Provider) (map[string]string, error) {
	if len(p.Endpoints) == 0 && p.Preset == "" {
		return nil, domain.Invalid("endpoints", "the provider has none")
	}
	return map[string]string{upstream.DialectOpenAI: "https://api.example.com"}, nil
}

func (w *world) Presets() []upstream.Preset { return []upstream.Preset{{ID: "openai"}} }

func (w *world) Probe(_ context.Context, p upstream.Provider, credential, dialect, model string, _ *http.Client) ([]ProbeResult, error) {
	w.probed = p.Name + "/" + model
	return []ProbeResult{{Dialect: upstream.DialectOpenAI, OK: true}}, nil
}

func (w *world) SpendStatus(c upstream.Credential) (toll.Amount, time.Time, bool) {
	if c.Label == "capped" {
		return 7 * toll.Dollar, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), true
	}
	return 0, time.Time{}, false
}

func (w *world) ListModels(_ context.Context, p upstream.Provider, credential string, _ *http.Client) ([]string, error) {
	w.listedFor = p.Name + "/" + credential
	return w.listed, w.listErr
}

func (w *world) Quotas(name string) []QuotaStatus {
	return []QuotaStatus{{Provider: name}}
}

func (w *world) ReadProvider(context.Context, string) []upstream.Quota { return w.read }

func (w *world) Emit(_ context.Context, e alert.Event) { w.events = append(w.events, e.Type) }

// Commit runs the commands as package changes does, over the world.
func (w *world) Commit() writ.Middleware { return (&changes.Service{Store: w}).Commit() }

func (w *world) Audit(_ context.Context, e audit.Entry) error {
	if w.auditFail != nil {
		return w.auditFail
	}
	w.changes = append(w.changes, e.Action+" "+e.Resource)
	return nil
}

func (w *world) Notify(context.Context) error { return nil }

func (w *world) Spread(context.Context) error {
	w.spread++
	return nil
}

func newService() (*Service, *world) {
	w := newWorld()
	return &Service{Repo: w, Endpoints: w, Runtime: w, Alerts: w, Changes: w}, w
}

// patch is a JSON body as a Patch.
type patch string

func (p patch) Fields() (map[string]bool, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(p), &m); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out, nil
}

func (p patch) Apply(v any) error { return json.Unmarshal([]byte(p), v) }

var root = access.Actor{Member: uuid.NewV7(), Name: "root", Admin: true}

func TestProviders(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	in := upstream.Provider{Name: "openai", Endpoints: map[string]string{"openai": "https://api.example.com"}, Credential: "sk-1",
		Disabled: true, DisabledBy: upstream.DisabledAuto}
	v, err := s.Create(ctx, root, in)
	if err != nil {
		t.Fatal(err)
	}
	if v.DisabledBy != upstream.DisabledAdmin || !v.HasCredential || v.Credentials[0].Secret != "" || v.ResolvedEndpoints["openai"] == "" {
		t.Errorf("created %+v", v)
	}
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "bare"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no endpoints %v", err)
	}
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "a/b"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad name %v", err)
	}
	if got, err := s.Get(ctx, "OPENAI"); err != nil || got.ID != v.ID {
		t.Errorf("by name %+v %v", got, err)
	}
	if got, err := s.Get(ctx, v.ID.String()); err != nil || got.Name != "openai" {
		t.Errorf("by ID %+v %v", got, err)
	}
	if _, err := s.Get(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	if list, err := s.List(ctx, page.Query{}); err != nil || len(list.Items) != 1 || strings.Contains(list.Items[0].Credentials[0].Secret, "sk") {
		t.Errorf("list %+v %v", list, err)
	}
	if len(s.Presets()) != 1 {
		t.Error("presets")
	}

	// Turning it on alerts; maps the patch names are replaced.
	v, err = s.Update(ctx, root, "openai", patch(`{"disabled":false,"headers":{"X-Team":"a"}}`))
	if err != nil || v.Disabled || v.DisabledBy != "" || v.Headers["X-Team"] != "a" {
		t.Fatalf("enable %+v %v", v, err)
	}
	v, err = s.Update(ctx, root, "openai", patch(`{"disabled":true}`))
	if err != nil || v.DisabledBy != upstream.DisabledAdmin {
		t.Fatalf("disable %+v %v", v, err)
	}
	if strings.Join(w.events, ",") != alert.ProviderRecoveredEvent("").Type+","+alert.ProviderDisabledEvent("", "").Type {
		t.Errorf("events %v", w.events)
	}
	if _, err := s.Update(ctx, root, "openai", patch(`{"credentials":[]}`)); err == nil || !strings.Contains(err.Error(), "/credentials") {
		t.Errorf("credentials %v", err)
	}
	if _, err := s.Update(ctx, root, "openai", patch(`{"name":""}`)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid %v", err)
	}
	if _, err := s.Update(ctx, root, "openai", patch(`{`)); err == nil {
		t.Error("bad body")
	}

	// A rename moves the routes' targets along; keeping the name does not.
	if _, err := s.Update(ctx, root, "openai", patch(`{"name":"openai-main"}`)); err != nil || len(w.renamed) != 1 || w.renamed[0] != "openai->openai-main" {
		t.Fatalf("rename %v %v", w.renamed, err)
	}
	if _, err := s.Update(ctx, root, "openai-main", patch(`{"name":"OpenAI-Main"}`)); err != nil || len(w.renamed) != 1 {
		t.Errorf("case-only rename %v %v", w.renamed, err)
	}
	if _, err := s.Update(ctx, root, "OpenAI-Main", patch(`{"name":"openai"}`)); err != nil {
		t.Fatal(err)
	}

	// The credential replaces the secret of the only credential, and an
	// empty one removes it.
	if v, err = s.Update(ctx, root, "openai", patch(`{"credential":"sk-2"}`)); err != nil || len(w.providers[v.ID].Credentials) != 1 || w.providers[v.ID].Credentials[0].Secret != "sk-2" {
		t.Fatalf("replace %+v %v", w.providers[v.ID], err)
	}
	if v, err = s.Update(ctx, root, "openai", patch(`{"credential":""}`)); err != nil || len(w.providers[v.ID].Credentials) != 0 {
		t.Fatalf("remove %+v %v", w.providers[v.ID], err)
	}
	if v, err = s.Update(ctx, root, "openai", patch(`{"credential":"sk-3"}`)); err != nil || w.providers[v.ID].Credentials[0].Label != upstream.DefaultCredential {
		t.Fatalf("add %+v %v", w.providers[v.ID], err)
	}
	if _, err := s.CreateCredential(ctx, root, "openai", CredentialChange{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, root, "openai", patch(`{"credential":"sk-4"}`)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("two credentials %v", err)
	}

	if err := s.Delete(ctx, root, "openai"); err != nil || len(w.providers) != 0 {
		t.Errorf("delete %v", err)
	}
	if err := s.Delete(ctx, root, "openai"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	if len(w.changes) != 11 { // three of them the renames
		t.Errorf("changes %v", w.changes)
	}
	w.fail = errors.New("down")
	if _, err := s.Get(ctx, "openai"); err != w.fail {
		t.Errorf("failing store %v", err)
	}
	if _, err := s.List(ctx, page.Query{}); err != w.fail {
		t.Errorf("failing list %v", err)
	}
}

func TestTestAndQuotas(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(ctx, "p", Test{}); err == nil || err.Error() != "model is required" {
		t.Errorf("no model %v", err)
	}
	if res, err := s.Test(ctx, "p", Test{Model: "m"}); err != nil || len(res) != 1 || w.probed != "p/m" {
		t.Errorf("test %v %v", res, err)
	}
	if _, err := s.Test(ctx, "q", Test{Model: "m"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}

	// A test goes through the proxy the provider has now.
	var asked []string
	s.Clients = func(proxy string) (*http.Client, error) {
		asked = append(asked, proxy)
		if proxy == "bad" {
			return nil, errors.New("not a URL")
		}
		return http.DefaultClient, nil
	}
	if _, err := s.Update(ctx, root, "p", patch(`{"proxy":"http://127.0.0.1:7890"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(ctx, "p", Test{Model: "m"}); err != nil || len(asked) != 1 || asked[0] != "http://127.0.0.1:7890" {
		t.Errorf("proxy %v %v", asked, err)
	}
	if len(s.Quotas()) != 1 {
		t.Error("quotas")
	}
	if list, err := s.ProviderQuotas(ctx, "p"); err != nil || list[0].Provider != "p" {
		t.Errorf("provider quotas %v %v", list, err)
	}
	if _, err := s.ProviderQuotas(ctx, "q"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	if _, err := s.RefreshQuotas(ctx, "p"); err == nil || err.Error() != "quotas cannot be read here" {
		t.Errorf("no reader %v", err)
	}
	s.Quota = w
	if _, err := s.RefreshQuotas(ctx, "p"); err == nil || err.Error() != "provider p has no quota source" {
		t.Errorf("no source %v", err)
	}
	w.read = []upstream.Quota{{Provider: "p"}}
	if list, err := s.RefreshQuotas(ctx, "p"); err != nil || len(list) != 1 {
		t.Errorf("refresh %v %v", list, err)
	}
	if _, err := s.RefreshQuotas(ctx, "q"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
}

func TestCredentials(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	p, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := s.Credentials(ctx, "p"); err != nil || list == nil || len(list) != 0 {
		t.Errorf("none %v %v", list, err)
	}
	secret, label := "sk-a", "a"
	c, err := s.CreateCredential(ctx, root, "p", CredentialChange{Label: &label, Secret: &secret})
	if err != nil || c.Label != "a" || c.Secret != "" {
		t.Fatalf("create %+v %v", c, err)
	}
	if c, err = s.CreateCredential(ctx, root, "p", CredentialChange{}); err != nil || c.Label != "key-2" {
		t.Errorf("default label %+v %v", c, err)
	}
	if _, err := s.CreateCredential(ctx, root, "q", CredentialChange{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown provider %v", err)
	}
	if list, err := s.Credentials(ctx, "p"); err != nil || len(list) != 2 || list[0].Secret != "" {
		t.Errorf("list %v %v", list, err)
	}
	if _, err := s.Credentials(ctx, "q"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown provider %v", err)
	}
	if got, err := s.Credential(ctx, "p", "A"); err != nil || got.Label != "a" || got.Secret != "" {
		t.Errorf("by label %+v %v", got, err)
	}
	if _, err := s.Credential(ctx, "p", "zzz"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}

	off, reason, weight := true, "rotating", 3
	c, err = s.UpdateCredential(ctx, root, "p", "a", CredentialChange{Disabled: &off, DisabledReason: &reason, Weight: &weight})
	if err != nil || !c.Disabled || c.DisabledBy != upstream.DisabledAdmin || c.DisabledReason != "rotating" || c.Weight != 3 {
		t.Fatalf("disable %+v %v", c, err)
	}
	on := false
	if c, err = s.UpdateCredential(ctx, root, "p", "a", CredentialChange{Disabled: &on}); err != nil || c.Disabled {
		t.Fatalf("enable %+v %v", c, err)
	}
	// A new secret is worth trying on a credential weir turned off.
	if ok, err := s.DisableCredential(ctx, p.ID, c.ID, "refused"); !ok || err != nil {
		t.Fatalf("auto disable %v %v", ok, err)
	}
	w.editCredential(c.ID, func(p *upstream.Provider, i int) bool {
		p.Credentials[i].DisabledBy = upstream.DisabledAuto
		return true
	})
	secret = "sk-new"
	if c, err = s.UpdateCredential(ctx, root, "p", "a", CredentialChange{Secret: &secret}); err != nil || c.Disabled {
		t.Fatalf("new secret %+v %v", c, err)
	}
	if _, err := s.UpdateCredential(ctx, root, "p", "zzz", CredentialChange{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	w.fail = errors.New("down")
	if _, err := s.UpdateCredential(ctx, root, "p", "a", CredentialChange{}); err != w.fail {
		t.Errorf("failing store %v", err)
	}
	w.fail = nil
	if err := s.DeleteCredential(ctx, root, "p", "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCredential(ctx, root, "p", "a"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	want := []string{alert.CredentialDisabled, alert.CredentialRecovered, alert.CredentialDisabled, alert.CredentialRecovered}
	if strings.Join(w.events, ",") != strings.Join(want, ",") {
		t.Errorf("events %v", w.events)
	}
}

func TestHealth(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	p, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai", Credential: "sk"})
	if err != nil {
		t.Fatal(err)
	}
	stored := w.providers[p.ID]
	if ok, err := s.DisableProvider(ctx, p.ID, "refused"); !ok || err != nil {
		t.Fatalf("disable %v %v", ok, err)
	}
	if ok, err := s.DisableProvider(ctx, p.ID, "refused"); ok || err != nil {
		t.Errorf("disable again %v %v", ok, err)
	}
	if ok, err := s.RecoverProvider(ctx, stored); !ok || err != nil {
		t.Fatalf("recover %v %v", ok, err)
	}
	if ok, err := s.RecoverProvider(ctx, stored); ok || err != nil {
		t.Errorf("recover again %v %v", ok, err)
	}
	c := stored.Credentials[0]
	if ok, err := s.DisableCredential(ctx, p.ID, c.ID, "refused"); !ok || err != nil {
		t.Fatalf("disable credential %v %v", ok, err)
	}
	if ok, err := s.RecoverCredential(ctx, stored, c); !ok || err != nil {
		t.Fatalf("recover credential %v %v", ok, err)
	}
	if ok, err := s.RecoverCredential(ctx, stored, c); ok || err != nil {
		t.Errorf("recover credential again %v %v", ok, err)
	}
	if w.spread != 4 || len(w.events) != 4 {
		t.Errorf("spread %d, events %v", w.spread, w.events)
	}
	s.Alerts = nil
	if ok, _ := s.DisableProvider(ctx, p.ID, "refused"); !ok {
		t.Error("without alerts")
	}
}

func TestCredentialPriceAndCap(t *testing.T) {
	s, _ := newService()
	ctx := t.Context()
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai"}); err != nil {
		t.Fatal(err)
	}
	rate := "0.5"
	var ch CredentialChange
	if err := json.Unmarshal([]byte(`{"label":"capped","secret":"sk","price_rate":"0.5","spend_cap":{"amount":"10","window":"month"}}`), &ch); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateCredential(ctx, root, "p", ch)
	if err != nil || c.PriceRate != rate || c.SpendCap == nil || c.SpendCap.Amount != "10" || c.Spent != "7.00" || c.CappedUntil == nil {
		t.Fatalf("create %+v %v", c, err)
	}
	// Absent leaves the cap; null removes it; "" resets the rate.
	ch = CredentialChange{}
	if err := json.Unmarshal([]byte(`{"weight":2}`), &ch); err != nil || ch.SpendCap.Set {
		t.Fatalf("absent %+v %v", ch, err)
	}
	if c, err = s.UpdateCredential(ctx, root, "p", "capped", ch); err != nil || c.SpendCap == nil {
		t.Fatalf("keep %+v %v", c, err)
	}
	ch = CredentialChange{}
	if err := json.Unmarshal([]byte(`{"spend_cap":null,"price_rate":""}`), &ch); err != nil || !ch.SpendCap.Set {
		t.Fatalf("null %+v %v", ch, err)
	}
	if c, err = s.UpdateCredential(ctx, root, "p", "capped", ch); err != nil || c.SpendCap != nil || c.PriceRate != "" || c.Spent != "" || c.CappedUntil != nil {
		t.Fatalf("clear %+v %v", c, err)
	}
	if err := json.Unmarshal([]byte(`{"spend_cap":{"amount":"1","window":"day","extra":1}}`), &ch); err == nil {
		t.Error("unknown member of a cap accepted")
	}
	// The provider view shows what capped credentials spent.
	ch = CredentialChange{}
	_ = json.Unmarshal([]byte(`{"spend_cap":{"amount":"10","window":"day"}}`), &ch)
	if _, err := s.UpdateCredential(ctx, root, "p", "capped", ch); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(ctx, "p")
	if err != nil || len(v.Credentials) != 1 || v.Credentials[0].Spent != "7.00" || v.Credentials[0].Secret != "" {
		t.Errorf("view %+v %v", v.Credentials, err)
	}
}

func TestUpstreamModels(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai", Models: []string{" a ", "b", "a", ""}}); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get(ctx, "p"); !slices.Equal(v.Models, []string{"a", "b"}) {
		t.Errorf("models normalized %v", v.Models)
	}
	w.listed = []string{"z", "a", "z", " "}
	list, err := s.UpstreamModels(ctx, "p", "k")
	if err != nil || len(list) != 2 || list[0].ID != "a" || list[1].ID != "z" || w.listedFor != "p/k" {
		t.Errorf("listed %+v %v %s", list, err, w.listedFor)
	}
	if v, _ := s.Get(ctx, "p"); !slices.Equal(v.Models, []string{"a", "b"}) {
		t.Errorf("listing saved %v", v.Models)
	}
	w.listErr = &UpstreamError{Status: 401, Message: "the upstream answered 401"}
	var ue *UpstreamError
	if _, err := s.UpstreamModels(ctx, "p", ""); !errors.As(err, &ue) || ue.Status != 401 {
		t.Errorf("upstream error %v", err)
	}
	if _, err := s.UpstreamModels(ctx, "q", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	// A PATCH replaces the list; [] clears it.
	if v, err := s.Update(ctx, root, "p", patch(`{"models":["c"]}`)); err != nil || !slices.Equal(v.Models, []string{"c"}) {
		t.Errorf("replace %v %v", v.Models, err)
	}
	if v, err := s.Update(ctx, root, "p", patch(`{"models":[]}`)); err != nil || len(v.Models) != 0 {
		t.Errorf("clear %v %v", v.Models, err)
	}
}

func TestCommandsNeedAdmin(t *testing.T) {
	s, w := newService()
	ctx, member := t.Context(), access.Actor{Member: uuid.NewV7(), Name: "ann"}
	p, err := s.Create(ctx, root, upstream.Provider{Name: "relay", Endpoints: map[string]string{"openai": "https://relay.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	_, perr := s.Create(ctx, member, upstream.Provider{Name: "x"})
	_, uerr := s.Update(ctx, member, "relay", patch(`{"disabled":true}`))
	derr := s.Delete(ctx, member, "relay")
	_, ccerr := s.CreateCredential(ctx, member, "relay", CredentialChange{})
	_, cuerr := s.UpdateCredential(ctx, member, "relay", "key-1", CredentialChange{})
	cderr := s.DeleteCredential(ctx, member, "relay", "key-1")
	_, lerr := s.LinkOAuth(ctx, member, p.ID, "me", upstream.OAuthGrant{})
	_, serr := s.LinkShared(ctx, member, p.ID, CredentialChange{}, upstream.OAuthGrant{})
	_, xcerr := s.CreateProxy(ctx, member, upstream.Proxy{Name: "tokyo"})
	_, xuerr := s.UpdateProxy(ctx, member, "tokyo", patch(`{}`))
	xderr := s.DeleteProxy(ctx, member, "tokyo")
	for i, err := range []error{perr, uerr, derr, ccerr, cuerr, cderr, lerr, serr, xcerr, xuerr, xderr} {
		if !errors.Is(err, writ.ErrForbidden) {
			t.Errorf("command %d: %v", i, err)
		}
	}
	if len(w.changes) != 1 || len(w.events) != 0 {
		t.Errorf("changes %v, events %v", w.changes, w.events)
	}
}

func TestAlertsAfterCommit(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "relay", Endpoints: map[string]string{"openai": "https://relay.example.com"}, Credential: "sk"}); err != nil {
		t.Fatal(err)
	}
	// A change whose audit entry cannot be written fails and alerts nothing.
	w.auditFail = errors.New("down")
	if _, err := s.Update(ctx, root, "relay", patch(`{"disabled":true}`)); err != w.auditFail {
		t.Errorf("provider %v", err)
	}
	on := true
	if _, err := s.UpdateCredential(ctx, root, "relay", upstream.DefaultCredential, CredentialChange{Disabled: &on}); err != w.auditFail {
		t.Errorf("credential %v", err)
	}
	if len(w.events) != 0 {
		t.Errorf("events %v", w.events)
	}
	// The fake kept the failed writes, which a database rolls back.
	w.auditFail = nil
	off := false
	if _, err := s.UpdateCredential(ctx, root, "relay", upstream.DefaultCredential, CredentialChange{Disabled: &off}); err != nil || len(w.events) != 1 {
		t.Errorf("credential %v, events %v", err, w.events)
	}
}

// The password in a provider's own proxy is written and never read: an
// update that sends the URL back as it was shown keeps it.
func TestProxyPassword(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	const secret, shown = "socks5://user:secret@proxy:1080", "socks5://user:***@proxy:1080"
	v, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai", Proxy: secret})
	if err != nil || v.Proxy != shown || w.providers[v.ID].Proxy != secret {
		t.Fatalf("create %q, stored %q, %v", v.Proxy, w.providers[v.ID].Proxy, err)
	}
	if got, err := s.Get(ctx, "p"); err != nil || got.Proxy != shown {
		t.Errorf("get %q %v", got.Proxy, err)
	}
	if list, err := s.List(ctx, page.Query{}); err != nil || list.Items[0].Proxy != shown {
		t.Errorf("list %+v %v", list, err)
	}
	for _, body := range []string{`{"no_probe":true}`, `{"proxy":"` + shown + `","proxy_id":null}`} {
		if v, err = s.Update(ctx, root, "p", patch(body)); err != nil || v.Proxy != shown || w.providers[v.ID].Proxy != secret {
			t.Errorf("%s: %q, stored %q, %v", body, v.Proxy, w.providers[v.ID].Proxy, err)
		}
	}
	if _, err := s.Update(ctx, root, "p", patch(`{"proxy":"socks5://user:***@elsewhere:1080"}`)); !errors.Is(err, domain.ErrInvalid) || w.providers[v.ID].Proxy != secret {
		t.Errorf("another address: %v, stored %q", err, w.providers[v.ID].Proxy)
	}
	if v, err = s.Update(ctx, root, "p", patch(`{"proxy":"socks5://user:new@elsewhere:1080"}`)); err != nil || w.providers[v.ID].Proxy != "socks5://user:new@elsewhere:1080" {
		t.Errorf("a new password: stored %q, %v", w.providers[v.ID].Proxy, err)
	}
	if v, err = s.Update(ctx, root, "p", patch(`{"proxy":""}`)); err != nil || v.Proxy != "" || w.providers[v.ID].Proxy != "" {
		t.Errorf("removed: %q %v", w.providers[v.ID].Proxy, err)
	}
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "copy", Preset: "openai", Proxy: shown}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("created with the mask: %v", err)
	}
}

// A balance set again to the same amount goes on counting, unless the change
// asks for a later start.
func TestBalanceRestarts(t *testing.T) {
	s, _ := newService()
	ctx := t.Context()
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	now := start
	s.Now = func() time.Time { return now }
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "p", Preset: "openai", Credential: "sk"}); err != nil {
		t.Fatal(err)
	}
	set := func(balance string) time.Time {
		t.Helper()
		var ch CredentialChange
		if err := json.Unmarshal([]byte(`{"balance":`+balance+`}`), &ch); err != nil {
			t.Fatal(err)
		}
		c, err := s.UpdateCredential(ctx, root, "p", upstream.DefaultCredential, ch)
		if err != nil {
			t.Fatal(err)
		}
		return c.Balance.Since
	}
	if got := set(`{"amount":"100"}`); !got.Equal(start) {
		t.Fatalf("set at %v", got)
	}
	now = start.Add(48 * time.Hour)
	for _, same := range []string{`{"amount":"100","low":"10"}`, `{"amount":"100","since":"2026-12-01T08:00:00Z"}`} {
		if got := set(same); !got.Equal(start) {
			t.Errorf("%s: counts from %v", same, got)
		}
	}
	if got := set(`{"amount":"100","since":"2026-12-01T08:00:01Z"}`); !got.Equal(now) {
		t.Errorf("a top-up to the same amount counts from %v", got)
	}
}
