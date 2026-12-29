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
	got, err := snap.Resolve([]upstream.Provider{p}, true)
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
			live := []upstream.Provider{q}
			if got, err := snap.Resolve(live, false); err != nil || len(got) != 0 {
				t.Fatal("reused provider with incompatible destination")
			}
			if _, err := snap.Resolve(live, true); !errors.Is(err, domain.ErrConflict) {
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
