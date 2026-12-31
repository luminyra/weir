// Package providers manages the upstreams weir forwards to: providers
// and their credentials, their tests and quotas, and turning them off and
// on again, by an admin or when the upstream refuses them.
//
// An admin's changes of providers, credentials and pool proxies are writ
// commands in files of their own (create_provider.go, ...), built once in
// the layers that package changes describes, so that a change and its
// audit entry commit in one transaction; alerts about what changed go out
// after the commit. What weir does by itself, turning off what the
// upstream refuses, bringing back what recovers and the proxy checks,
// changes the repository directly and spreads the change unaudited.
package providers

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Service runs the provider use cases.
type Service struct {
	Repo      Repository
	Endpoints Endpoints
	// Runtime is the serving gateway; it may be set after the gateway is
	// built, before the first request.
	Runtime Runtime
	// Quota reads quotas at once; nil cannot.
	Quota   QuotaReader
	Alerts  Alerts
	Changes Changes
	// Client sends provider tests; nil uses Clients.
	Client *http.Client
	// Clients returns the HTTP client for a proxy URL, so that a test
	// goes through the proxy the provider has now, even before this
	// instance's runtime reloads; nil uses each provider's running client.
	Clients func(proxy string) (*http.Client, error)
	// ProxyTrace is the page proxy tests fetch; empty uses [ProxyTrace].
	ProxyTrace string
	// Now is the clock that stamps credential balances; nil is
	// time.Now.
	Now func() time.Time
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type commands struct {
	createProvider   writ.Command[CreateProvider, upstream.Provider]
	updateProvider   writ.Command[UpdateProvider, updated[upstream.Provider]]
	deleteProvider   writ.Command[DeleteProvider, struct{}]
	createCredential writ.Command[CreateCredential, upstream.Credential]
	updateCredential writ.Command[UpdateCredential, updated[upstream.Credential]]
	deleteCredential writ.Command[DeleteCredential, struct{}]
	linkOAuth        writ.Command[LinkOAuth, upstream.Credential]
	linkShared       writ.Command[LinkShared, upstream.Credential]
	createProxy      writ.Command[CreateProxy, upstream.Proxy]
	updateProxy      writ.Command[UpdateProxy, upstream.Proxy]
	deleteProxy      writ.Command[DeleteProxy, struct{}]
}

// updated is what a command changed, with the provider it belongs to
// and whether it was off before, for the alerts after the commit.
type updated[T any] struct {
	Value       T
	Provider    string
	WasDisabled bool
}

func (s *Service) commands() *commands {
	s.once.Do(func() {
		layers := changes.Layers(s.Layers, s.Changes.Commit(), true)
		s.cmd = commands{
			createProvider:   writ.NewCommand("providers.CreateProvider", createProvider{s}, layers...),
			updateProvider:   writ.NewCommand("providers.UpdateProvider", updateProvider{s}, layers...),
			deleteProvider:   writ.NewCommand("providers.DeleteProvider", deleteProvider{s}, layers...),
			createCredential: writ.NewCommand("providers.CreateCredential", createCredential{s}, layers...),
			updateCredential: writ.NewCommand("providers.UpdateCredential", updateCredential{s}, layers...),
			deleteCredential: writ.NewCommand("providers.DeleteCredential", deleteCredential{s}, layers...),
			linkOAuth:        writ.NewCommand("providers.LinkOAuth", linkOAuth{s}, layers...),
			linkShared:       writ.NewCommand("providers.LinkShared", linkShared{s}, layers...),
			createProxy:      writ.NewCommand("providers.CreateProxy", createProxy{s}, layers...),
			updateProxy:      writ.NewCommand("providers.UpdateProxy", updateProxy{s}, layers...),
			deleteProxy:      writ.NewCommand("providers.DeleteProxy", deleteProxy{s}, layers...),
		}
	})
	return &s.cmd
}

// View is a provider as the API shows it: without its secrets.
type View struct {
	upstream.Provider
	HasCredential     bool              `json:"has_credential"`
	ResolvedEndpoints map[string]string `json:"resolved_endpoints,omitempty"`
}

func (s *Service) view(p upstream.Provider) View {
	v := View{Provider: p, HasCredential: len(p.Pool()) > 0}
	v.Credential = ""
	v.Proxy = upstream.MaskProxy(p.Proxy)
	v.Credentials = s.shownAll(p.Credentials)
	if eps, err := s.Endpoints.Endpoints(&p); err == nil {
		v.ResolvedEndpoints = eps
	}
	return v
}

// Presets lists the built-in provider templates.
func (s *Service) Presets() []upstream.Preset { return s.Endpoints.Presets() }

// List lists providers by name.
func (s *Service) List(ctx context.Context, q page.Query) (page.Page[View], error) {
	list, err := s.Repo.ProvidersPage(ctx, q)
	if err != nil {
		return page.Page[View]{}, err
	}
	return page.Map(list, s.view), nil
}

// provider returns a provider by ID or name, with its secrets.
func (s *Service) provider(ctx context.Context, ref string) (upstream.Provider, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.Provider(ctx, id)
	}
	list, err := s.Repo.Providers(ctx)
	if err != nil {
		return upstream.Provider{}, err
	}
	for _, p := range list {
		if strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return upstream.Provider{}, domain.ErrNotFound
}

// Get returns a provider by ID or name.
func (s *Service) Get(ctx context.Context, ref string) (View, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return View{}, err
	}
	return s.view(p), nil
}

// check validates a provider and its endpoints, and tidies its model
// list.
func (s *Service) check(p *upstream.Provider) error {
	p.Models = upstream.NormalizeModels(p.Models)
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := s.Endpoints.Endpoints(p)
	return err
}

// Create adds a provider with its credentials. What is disabled is
// noted as disabled by an admin.
func (s *Service) Create(ctx context.Context, actor access.Actor, p upstream.Provider) (View, error) {
	p, err := s.commands().createProvider.Handle(ctx, CreateProvider{By: actor, Provider: p})
	if err != nil {
		return View{}, err
	}
	return s.view(p), nil
}

// Update changes the provider ref names. Maps the patch sets are
// replaced, not merged; its credential, when set, replaces the secret of
// the provider's only credential. Turning the provider off or on alerts.
func (s *Service) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (View, error) {
	out, err := s.commands().updateProvider.Handle(ctx, UpdateProvider{By: actor, Ref: ref, Patch: patch})
	if err != nil {
		return View{}, err
	}
	p := out.Value
	switch {
	case out.WasDisabled && !p.Disabled:
		s.emit(ctx, alert.ProviderRecoveredEvent(p.Name))
	case !out.WasDisabled && p.Disabled:
		s.emit(ctx, alert.ProviderDisabledEvent(p.Name, cmp.Or(p.DisabledReason, "disabled by "+actor.Name)))
	}
	return s.view(p), nil
}

// replaceCredential applies a provider update's credential: the secret
// of its only credential, or its first one when it has none; an empty
// secret removes the only credential.
func (s *Service) replaceCredential(ctx context.Context, p *upstream.Provider) error {
	secret := p.Credential
	p.Credential = ""
	switch {
	case len(p.Credentials) > 1:
		return domain.Invalid("credential", fmt.Sprintf("the provider has %d credentials; change one with weir admin providers credentials", len(p.Credentials)))
	case len(p.Credentials) == 0 && secret != "":
		c := upstream.Credential{ProviderID: p.ID, Label: upstream.DefaultCredential, Secret: secret}
		if err := s.Repo.CreateCredential(ctx, &c); err != nil {
			return err
		}
		p.Credentials = []upstream.Credential{c}
	case len(p.Credentials) == 1 && secret == "":
		if err := s.Repo.DeleteCredential(ctx, p.Credentials[0].ID); err != nil {
			return err
		}
		p.Credentials = nil
	case len(p.Credentials) == 1:
		c := &p.Credentials[0]
		c.Secret, c.Problem = secret, ""
		if c.Disabled && c.DisabledBy == upstream.DisabledAuto {
			// A new secret is worth trying.
			c.Disabled, c.DisabledReason, c.DisabledBy = false, "", ""
		}
		return s.Repo.UpdateCredential(ctx, c)
	}
	return nil
}

// Delete deletes the provider ref names.
func (s *Service) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().deleteProvider.Handle(ctx, DeleteProvider{By: actor, Ref: ref})
	return err
}

// Test asks for a test of a provider.
type Test struct {
	Model      string `json:"model"`
	Dialect    string `json:"dialect"`
	Credential string `json:"credential"`
}

// Test sends a test request to the provider ref names, with the
// credential and dialect of t when they are set.
func (s *Service) Test(ctx context.Context, ref string, t Test) ([]ProbeResult, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return nil, err
	}
	if t.Model == "" {
		return nil, domain.Violation("model is required")
	}
	client := s.Client
	if client == nil && s.Clients != nil {
		if client, err = s.Clients(p.UpstreamProxy()); err != nil {
			return nil, domain.Invalid("proxy", err.Error())
		}
	}
	return s.Runtime.Probe(ctx, p, t.Credential, t.Dialect, t.Model, client)
}

// UpstreamError is an upstream's failure to list its models: the status
// it answered, zero when it could not be reached, and why.
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string { return e.Message }

// UpstreamModel is a model an upstream lists.
type UpstreamModel struct {
	ID string `json:"id"`
}

// UpstreamModels asks the upstream of the provider ref names for its
// models, with the named credential or the first enabled one, through
// the proxy the provider has now. It saves nothing.
func (s *Service) UpstreamModels(ctx context.Context, ref, credential string) ([]UpstreamModel, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return nil, err
	}
	client := s.Client
	if client == nil && s.Clients != nil {
		if client, err = s.Clients(p.UpstreamProxy()); err != nil {
			return nil, domain.Invalid("proxy", err.Error())
		}
	}
	ids, err := s.Runtime.ListModels(ctx, p, credential, client)
	if err != nil {
		return nil, err
	}
	ids = upstream.NormalizeModels(ids)
	slices.Sort(ids)
	out := make([]UpstreamModel, len(ids))
	for i, id := range ids {
		out[i] = UpstreamModel{ID: id}
	}
	return out, nil
}

// Quotas lists the quotas of every provider that has a quota source.
func (s *Service) Quotas() []QuotaStatus { return s.Runtime.Quotas("") }

// ProviderQuotas lists the quotas of the credentials of the provider ref
// names.
func (s *Service) ProviderQuotas(ctx context.Context, ref string) ([]QuotaStatus, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.Runtime.Quotas(p.Name), nil
}

// RefreshQuotas reads the quotas of the provider ref names now.
func (s *Service) RefreshQuotas(ctx context.Context, ref string) ([]QuotaStatus, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return nil, err
	}
	if s.Quota == nil {
		return nil, domain.Violation("quotas cannot be read here")
	}
	if len(s.Quota.ReadProvider(ctx, p.Name)) == 0 {
		return nil, domain.Violation("provider " + p.Name + " has no quota source")
	}
	return s.Runtime.Quotas(p.Name), nil
}
