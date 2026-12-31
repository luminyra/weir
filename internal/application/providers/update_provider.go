package providers

import (
	"context"
	"strings"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// UpdateProvider applies Patch to the provider Ref names, by ID or name.
// Maps the patch sets are replaced, not merged; its credential, when
// set, replaces the secret of the provider's only credential. A proxy
// whose password is masked, as the API shows it, keeps the password. A rename
// moves the route targets that name the provider along. The patch may be
// applied more than once.
type UpdateProvider struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch that leaves credentials alone,
// reading its fields before the transaction.
func (c UpdateProvider) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updateProvider struct{ s *Service }

func (h updateProvider) Handle(ctx context.Context, in UpdateProvider) (updated[upstream.Provider], error) {
	var none updated[upstream.Provider]
	s := h.s
	p, err := s.provider(ctx, in.Ref)
	if err != nil {
		return none, err
	}
	present, err := in.Patch.Fields()
	if err != nil {
		return none, err
	}
	if present["credentials"] {
		return none, domain.Violation("change credentials with /weir/v1/admin/providers/{id}/credentials")
	}
	if present["endpoints"] {
		p.Endpoints = nil
	}
	if present["headers"] {
		p.Headers = nil
	}
	if present["options"] {
		p.Options = nil
	}
	if present["quota"] {
		p.Quota = nil
	}
	if present["rewrite"] {
		p.Rewrite = nil
	}
	if present["web_search"] {
		p.WebSearch = nil
	}
	if present["models"] {
		p.Models = nil
	}
	id, created, wasDisabled, disabledBy, oldName := p.ID, p.CreatedAt, p.Disabled, p.DisabledBy, p.Name
	oldPreset, oldProxy := p.Preset, p.Proxy
	if err := in.Patch.Apply(&p); err != nil {
		return none, err
	}
	if p.Preset != oldPreset && (upstream.BrowserLinked(p.Preset) || upstream.BrowserLinked(oldPreset)) {
		return none, domain.Invalid("preset", "create a separate provider when changing browser authentication")
	}
	if upstream.BrowserLinked(p.Preset) && present["credential"] {
		return none, domain.Invalid("credential", "use browser authorization to link this account")
	}
	p.ID, p.CreatedAt = id, created
	switch {
	case wasDisabled && !p.Disabled:
		p.DisabledReason, p.DisabledBy = "", ""
	case !wasDisabled && p.Disabled:
		// The prober leaves a provider an admin turned off alone.
		p.DisabledBy = upstream.DisabledAdmin
	default:
		p.DisabledBy = disabledBy
	}
	if present["proxy_id"] && !present["proxy"] && p.ProxyID != nil {
		p.Proxy = "" // choosing a pool proxy replaces the provider's own
	}
	if present["proxy"] && !present["proxy_id"] && p.Proxy != "" {
		p.ProxyID = nil
	}
	if present["proxy"] {
		if p.Proxy, err = upstream.UnmaskProxy(p.Proxy, oldProxy); err != nil {
			return none, err
		}
	}
	if err := s.check(&p); err != nil {
		return none, err
	}
	if err := s.checkProxy(ctx, &p); err != nil {
		return none, err
	}
	if err := s.Repo.UpdateProvider(ctx, &p); err != nil {
		return none, err
	}
	// Routes name their targets' providers: a rename moves them along,
	// in the same transaction, so no route is left pointing at nothing.
	if !strings.EqualFold(oldName, p.Name) {
		if _, err := s.Repo.RenameTargets(ctx, oldName, p.Name); err != nil {
			return none, err
		}
	}
	if present["credential"] {
		if err := s.replaceCredential(ctx, &p); err != nil {
			return none, err
		}
	}
	detail := map[string]any{"name": p.Name}
	if oldName != p.Name {
		detail["previous_name"] = oldName
	}
	for k := range present {
		if k != "credential" {
			detail["set_"+k] = true
		} else {
			detail["credential_changed"] = true
		}
	}
	changes.Raise(ctx, in.By, "update", "provider", p.ID.String(), detail)
	return updated[upstream.Provider]{Value: p, Provider: p.Name, WasDisabled: wasDisabled}, nil
}
