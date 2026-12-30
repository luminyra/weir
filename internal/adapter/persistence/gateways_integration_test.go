//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A credential that does not decrypt is out of use alone, and nothing that
// is written around it touches what is stored.
func TestUnreadableCredential(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	p := upstream.Provider{Name: "one", Preset: "openai", Credentials: []upstream.Credential{{Label: "bad", Secret: "sk-bad"}, {Label: "good", Secret: "sk-good"}}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	other := upstream.Provider{Name: "two", Preset: "openai", Credential: "sk-two"}
	if err := st.CreateProvider(ctx, &other); err != nil {
		t.Fatal(err)
	}
	const broken = "wenc1:lost:AAAA"
	bad := p.Credentials[0].ID
	if _, err := db.Exec(ctx, "UPDATE provider_credentials SET secret=@s WHERE id=@id", cask.Args{"s": broken, "id": bad}); err != nil {
		t.Fatal(err)
	}
	stored := func(want string) {
		t.Helper()
		if got, err := db.Get[string](ctx, "SELECT secret FROM provider_credentials WHERE id=@id", cask.Args{"id": bad}); err != nil || got != want {
			t.Fatalf("stored secret %q %v", got, err)
		}
	}
	list, err := st.Providers(ctx)
	if err != nil || len(list) != 2 || list[1].FirstSecret() != "sk-two" || list[0].FirstSecret() != "sk-good" {
		t.Fatalf("providers %+v %v", list, err)
	}
	if c := list[0].Credentials[0]; c.Secret != "" || !strings.Contains(c.Problem, "does not decrypt") {
		t.Errorf("unreadable credential %+v", c)
	}
	if pg, err := st.ProvidersPage(ctx, page.Query{}); err != nil || len(pg.Items) != 2 {
		t.Errorf("page %+v %v", pg, err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := got.Credentials[0]
	c.Weight = 7
	if err := st.UpdateCredential(ctx, &c); err != nil {
		t.Fatal(err)
	}
	stored(broken)
	next := make([]byte, 32)
	next[0] = 1
	ring, _ := safe.NewKeyring(safe.Key{ID: "2", Secret: next}, safe.Key{ID: "1", Secret: make([]byte, 32)})
	st = persistence.New(db, ring.WithScheme("wenc1"))
	if n, err := st.ResealCredentials(ctx); err != nil || n != 2 {
		t.Fatalf("resealed %d %v", n, err)
	}
	stored(broken)
	// With the wrong key none decrypts, which stays an error.
	next[0] = 9
	wrong, _ := safe.NewKeyring(safe.Key{ID: "2", Secret: next})
	if _, err := persistence.New(db, wrong.WithScheme("wenc1")).Providers(ctx); err == nil || !strings.Contains(err.Error(), "none of the 3") {
		t.Errorf("wrong key: %v", err)
	}
	c.Secret, c.Problem = "sk-new", ""
	if err := st.UpdateCredential(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Provider(ctx, p.ID); got.Credentials[0].Secret != "sk-new" || got.Credentials[0].Problem != "" || got.Credentials[0].Weight != 7 {
		t.Errorf("entered again %+v", got.Credentials[0])
	}
}

// A release keeps its connections through edits of the pool proxy, a
// rotation of the sealing key and a rollback. One made before connections
// were kept still needs its providers where they were.
func TestReleaseConnections(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	px := upstream.Proxy{Name: "tokyo", URL: "http://10.0.0.1:1080", Username: "u", Password: "proxy-secret"}
	if err := st.CreateProxy(ctx, &px); err != nil {
		t.Fatal(err)
	}
	p := upstream.Provider{Name: "one", Preset: "openai", ProxyID: &px.ID, Credential: "sk-1"}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	release := func(revision, source int64, draft string) error {
		return st.Tx(ctx, func(ctx context.Context) error { return st.ReleaseGateway(ctx, revision, source, draft) })
	}
	publish := func(revision int64) {
		t.Helper()
		state, err := st.Gateways(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := release(revision, 0, state.Draft); err != nil {
			t.Fatal(err)
		}
	}
	serves := func(proxy, secret string) {
		t.Helper()
		_, _, got, err := st.PublishedGateway(ctx)
		if err != nil || len(got) != 1 || got[0].UpstreamProxy() != proxy || got[0].FirstSecret() != secret {
			t.Fatalf("published %+v %v", got, err)
		}
	}
	publish(0)
	const published = "http://u:proxy-secret@10.0.0.1:1080"
	serves(published, "sk-1")
	raw, err := db.Get[string](ctx, "SELECT convert_from(snapshot,'UTF8')||connections FROM gateway_releases")
	if err != nil || strings.Contains(raw, "proxy-secret") || strings.Contains(raw, "10.0.0.1") || !strings.Contains(raw, "wenc1:1:") {
		t.Fatalf("stored release %q %v", raw, err)
	}

	// A credential rotated before the edit moves along to the release.
	cred := p.Credentials[0]
	cred.Secret = "sk-2"
	if err := st.UpdateCredential(ctx, &cred); err != nil {
		t.Fatal(err)
	}
	px.URL = "http://10.0.0.2:1080"
	if err := st.UpdateProxy(ctx, &px); err != nil {
		t.Fatal(err)
	}
	serves(published, "sk-2")
	next := make([]byte, 32)
	next[0] = 1
	ring, _ := safe.NewKeyring(safe.Key{ID: "2", Secret: next}, safe.Key{ID: "1", Secret: make([]byte, 32)})
	st = persistence.New(db, ring.WithScheme("wenc1"))
	if n, err := st.ResealCredentials(ctx); err != nil || n != 3 {
		t.Fatalf("resealed %d %v", n, err)
	}
	ring, _ = safe.NewKeyring(safe.Key{ID: "2", Secret: next})
	st = persistence.New(db, ring.WithScheme("wenc1"))
	serves(published, "sk-2")

	publish(1)
	serves("http://u:proxy-secret@10.0.0.2:1080", "sk-2")
	if err := release(2, 1, ""); err != nil {
		t.Fatal(err)
	}
	serves(published, "sk-2")
	// A secret that an older weir wrote, which notes no addresses.
	if _, err := db.Exec(ctx, "UPDATE credential_addresses SET secret='of another'"); err != nil {
		t.Fatal(err)
	}
	serves(published, "")
	if err := release(3, 1, ""); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("rollback without a usable credential: %v", err)
	}

	if _, err := db.Exec(ctx, `UPDATE gateway_releases SET connections='',snapshot=convert_to(replace(convert_from(snapshot,'UTF8'),'"schema":2,',''),'UTF8')`); err != nil {
		t.Fatal(err)
	}
	if err := release(3, 1, ""); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("rollback of an old release to another proxy: %v", err)
	}
	if _, _, got, err := st.PublishedGateway(ctx); err != nil || len(got) != 0 {
		t.Errorf("old release of a redirected provider %+v %v", got, err)
	}
	if err := release(3, 2, ""); err != nil {
		t.Fatal(err)
	}
	serves("http://u:proxy-secret@10.0.0.2:1080", "sk-2")
	if state, err := st.Gateways(ctx); err != nil || !slices.Equal(state.Changes.Providers, []string{}) {
		t.Errorf("status %+v %v", state, err)
	}
}
