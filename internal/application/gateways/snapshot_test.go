package gateways

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A release made before connections were kept serves only providers that are
// still where they were.
func TestSnapshotBinding(t *testing.T) {
	proxy := uuid.NewV7()
	p := upstream.Provider{ID: uuid.NewV7(), Name: "edge", Credential: "secret-key", Headers: map[string]string{"X": "secret-header"}, Endpoints: map[string]string{"openai": "https://secret-url"}, Models: []string{"before"}, ProxyID: &proxy, ProxyAddress: "http://user:secret-pass@private-host:80"}
	snap, err := NewSnapshot(nil, []upstream.Provider{p})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil || strings.Contains(string(b), "secret") || strings.Contains(string(b), "private-host") {
		t.Fatalf("sensitive material in snapshot or marshal error: %v", err)
	}
	p.Credential = "replacement"
	p.ProxyAddress = "http://user:changed@private-host:80"
	p.Disabled = true
	p.Models = []string{"after"}
	got, err := snap.Resolve(Live{Providers: []upstream.Provider{p}}, nil, true)
	if err != nil || len(got) != 1 || !got[0].Disabled || got[0].Credential != "replacement" || got[0].ProxyAddress != p.ProxyAddress || !slices.Equal(got[0].Models, []string{"before"}) {
		t.Fatal("lost live credentials, disable status or published model")
	}
	for name, change := range map[string]func(*upstream.Provider){
		"replacement":   func(v *upstream.Provider) { v.ID = uuid.NewV7() },
		"proxy":         func(v *upstream.Provider) { v.ProxyAddress = "http://other-host:80" },
		"removed proxy": func(v *upstream.Provider) { v.ProxyAddress = "" },
		"endpoint":      func(v *upstream.Provider) { v.Endpoints = map[string]string{"openai": "https://new-url"} },
		"header":        func(v *upstream.Provider) { v.Headers = nil },
	} {
		t.Run(name, func(t *testing.T) {
			q := p
			change(&q)
			live := Live{Providers: []upstream.Provider{q}}
			if got, err := snap.Resolve(live, nil, false); err != nil || len(got) != 0 {
				t.Fatal("reused provider with incompatible destination")
			}
			if _, err := snap.Resolve(live, nil, true); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("rollback error: %v", err)
			}
		})
	}
}

func TestSnapshotValidationAndChanges(t *testing.T) {
	snap := Snapshot{Routes: []routing.Route{{Name: "chat", Targets: []routing.Target{{Provider: "EDGE", Model: "model"}}}}}
	if err := snap.Validate(); err == nil {
		t.Fatal("missing provider accepted")
	}
	snap.Providers = []Provider{{Name: "edge"}, {Name: "added"}}
	if err := snap.Validate(); err != nil {
		t.Fatal(err)
	}
	diff, err := snap.Changes(Snapshot{Providers: []Provider{{Name: "removed"}, {Name: "edge"}}})
	if err != nil || !slices.Equal(diff.Providers, []string{"added", "removed"}) || !slices.Equal(diff.Routes, []string{"chat"}) {
		t.Fatal(diff, err)
	}
	for _, in := range []ReleaseInput{{}, {Revision: -1, Draft: "d"}, {Source: -1}, {Revision: 2, Source: 2}, {Revision: 2, Source: 1, Draft: "d"}} {
		if err := in.Validate(); err == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
}

// A release reaches its providers where it was published, whatever the draft
// says, and sends there only the credentials that belong there.
func TestSnapshotConnections(t *testing.T) {
	proxy := upstream.Proxy{ID: uuid.NewV7(), URL: "http://proxy:80", Username: "u", Password: "first"}
	key := upstream.Credential{ID: uuid.NewV7(), Label: "a", Secret: "sk-1"}
	p := upstream.Provider{ID: uuid.NewV7(), Name: "edge", Endpoints: map[string]string{"openai": "https://published"},
		Headers: map[string]string{"X-Team": "a"}, ProxyID: &proxy.ID, ProxyAddress: proxy.Address(), Credentials: []upstream.Credential{key}}
	snap, err := NewSnapshot(nil, []upstream.Provider{p})
	if err != nil {
		t.Fatal(err)
	}
	connections := NewConnections([]upstream.Provider{p})
	published, err := Address(p)
	if err != nil {
		t.Fatal(err)
	}
	approved := map[uuid.UUID][]string{key.ID: {published}}
	resolve := func(t *testing.T, live Live, rollback bool) upstream.Provider {
		t.Helper()
		got, err := snap.Resolve(live, connections, rollback)
		if err != nil || len(got) != 1 {
			t.Fatalf("resolved %+v %v", got, err)
		}
		if got[0].Endpoints["openai"] != "https://published" || got[0].Headers["X-Team"] != "a" {
			t.Fatalf("not where it was published: %+v", got[0])
		}
		return got[0]
	}
	rotated := upstream.Credential{ID: key.ID, Label: "a", Secret: "sk-2"}
	for name, c := range map[string]struct {
		change    func(*upstream.Provider)
		cred      upstream.Credential
		addresses map[uuid.UUID][]string
		secret    string // that the release may send
	}{
		"unchanged, rotated":     {func(*upstream.Provider) {}, rotated, nil, "sk-2"},
		"header, rotated":        {func(q *upstream.Provider) { q.Headers = map[string]string{"X-Team": "b"} }, rotated, nil, "sk-2"},
		"endpoint":               {func(q *upstream.Provider) { q.Endpoints = map[string]string{"openai": "https://draft"} }, key, approved, "sk-1"},
		"endpoint, then rotated": {func(q *upstream.Provider) { q.Endpoints = map[string]string{"openai": "https://draft"} }, rotated, nil, ""},
		"option, then rotated":   {func(q *upstream.Provider) { q.Options = map[string]string{"region": "x"} }, rotated, nil, ""},
		"proxy, then rotated":    {func(q *upstream.Provider) { q.ProxyID, q.ProxyAddress = nil, "" }, rotated, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			q := p
			q.Credentials = []upstream.Credential{c.cred}
			q.Disabled = true
			c.change(&q)
			live := Live{Providers: []upstream.Provider{q}, Proxies: []upstream.Proxy{proxy}, Addresses: c.addresses}
			got := resolve(t, live, false)
			if cred := got.Credentials[0]; cred.Secret != c.secret || (cred.Problem == "") != (c.secret != "") {
				t.Errorf("credential %+v, want secret %q", cred, c.secret)
			}
			if !got.Disabled || got.ProxyAddress != "http://u:first@proxy:80" {
				t.Errorf("provider %+v", got)
			}
			if q.Credentials[0].Secret != c.cred.Secret {
				t.Error("changed the live provider's credentials")
			}
			if _, err := snap.Resolve(live, connections, true); (c.secret == "") != errors.Is(err, domain.ErrConflict) {
				t.Errorf("rollback: %v", err)
			}
		})
	}

	// The pool proxy's password rotates live, while the proxy stays put.
	moved := proxy
	moved.Password = "second"
	live := Live{Providers: []upstream.Provider{p}, Proxies: []upstream.Proxy{moved}, Addresses: approved}
	if got := resolve(t, live, true); got.ProxyAddress != "http://u:second@proxy:80" {
		t.Errorf("rotated proxy %q", got.ProxyAddress)
	}
	moved.URL = "http://elsewhere:80"
	live.Proxies = []upstream.Proxy{moved}
	live.Providers[0].ProxyAddress = moved.Address()
	if got := resolve(t, live, true); got.ProxyAddress != "http://u:first@proxy:80" {
		t.Errorf("moved proxy %q", got.ProxyAddress)
	}

	// Deleting a provider stays live.
	if got, err := snap.Resolve(Live{}, connections, false); err != nil || len(got) != 0 {
		t.Errorf("deleted provider %+v %v", got, err)
	}
	if _, err := snap.Resolve(Live{}, connections, true); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("rollback to a deleted provider: %v", err)
	}
}

func TestSnapshotSchema(t *testing.T) {
	snap, err := NewSnapshot(nil, []upstream.Provider{{ID: uuid.NewV7(), Name: "edge"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decode(raw); err != nil || got.Schema != Schema || got.Providers[0].Name != "edge" {
		t.Fatalf("decoded %+v %v", got, err)
	}
	if got, err := Decode([]byte(`{"routes":null,"providers":[{"id":"` + uuid.NewV7().String() + `","name":"old","binding":"b"}]}`)); err != nil || got.Schema != 0 {
		t.Errorf("first schema: %+v %v", got, err)
	}
	if _, err := Decode([]byte(`{"schema":99,"routes":[],"providers":[],"later":1}`)); err == nil || !strings.Contains(err.Error(), "schema 99 is newer than 2") {
		t.Errorf("newer schema: %v", err)
	}
	if _, err := Decode([]byte(`{"schema":2,"routes":[],"providers":[],"later":1}`)); err == nil {
		t.Error("unknown member accepted")
	}
}
