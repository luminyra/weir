package providers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// world fakes every port of the service in memory.
type world struct {
	providers map[uuid.UUID]upstream.Provider
	changes   []string
	events    []string
	spread    int
	read      []upstream.Quota
	probed    string
	fail      error
}

func newWorld() *world { return &world{providers: map[uuid.UUID]upstream.Provider{}} }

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

func (w *world) Quotas(name string) []QuotaStatus {
	return []QuotaStatus{{Quota: upstream.Quota{Provider: name}}}
}

func (w *world) ReadProvider(context.Context, string) []upstream.Quota { return w.read }

func (w *world) Emit(_ context.Context, e alert.Event) { w.events = append(w.events, e.Type) }

func (w *world) Record(_ context.Context, _ access.Actor, action, resource, _ string, _ map[string]any) {
	w.changes = append(w.changes, action+" "+resource)
}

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
	if len(w.changes) != 8 {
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
