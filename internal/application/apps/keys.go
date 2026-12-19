package apps

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// Keys runs the API key use cases of applications.
type Keys struct {
	DefaultRPM int
	// DefaultTPM caps the tokens per minute of a key a member makes for
	// themselves; zero caps none.
	DefaultTPM int
	Repository KeyRepository
	// Directory resolves the members and projects a request names.
	Directory Directory
	// Cache is the key cache to clear after a change; nil when there is
	// none.
	Cache KeyCache
	// Prefix is the prefix of the keys Issue makes.
	Prefix string
	// Ward is set when ward signs members in: keys go only to the members
	// of ward users.
	Ward bool
}

// Issue asks for a new key.
type Issue struct {
	// Application is the ID or name of the key's application; empty is
	// the default application.
	Application string
	// Member and Project are the IDs or names of the key's member and
	// project; Project may be empty.
	Member         string
	Project        string
	Name           string
	Admin          bool
	Allowed        []string
	RPM            int
	TPM            int
	MaxConcurrency int
	ExpiresAt      *time.Time
	// Disabled makes the key turned off until it is enabled.
	Disabled bool
}

// Patch changes the fields of a key that are set.
type Patch struct {
	// Member and Application, the ID or name of each, move the key to
	// another member or application; its secret stays the same.
	Member      *string
	Application *string
	Name        *string
	Inherit     bool
	// Project is the ID or name of the key's project; "" clears it.
	Project        *string
	Admin          *bool
	Allowed        *[]string
	RPM            *int
	TPM            *int
	MaxConcurrency *int
	// ExpiresAt replaces the expiry when SetExpiry is true; nil clears it.
	ExpiresAt *time.Time
	SetExpiry bool
	Revoked   *bool
	// Disabled turns the key off or on again; its other settings stay.
	Disabled *bool
}

// List lists keys newest first, those of the member and application refs
// name when they are not empty.
func (c Keys) List(ctx context.Context, memberRef, applicationRef string, q page.Query) (page.Page[access.Key], error) {
	var member, application *uuid.UUID
	if memberRef != "" {
		m, err := c.Directory.Member(ctx, memberRef)
		if err != nil {
			return page.Page[access.Key]{}, err
		}
		member = &m.ID
	}
	if applicationRef != "" {
		a, err := c.Repository.Application(ctx, applicationRef)
		if err != nil {
			return page.Page[access.Key]{}, err
		}
		application = &a.ID
	}
	return c.Repository.ApplicationKeys(ctx, member, application, q)
}

// Own lists a member's keys of one application, newest first.
func (c Keys) Own(ctx context.Context, member, application uuid.UUID, q page.Query) (page.Page[access.Key], error) {
	return c.Repository.ApplicationKeys(ctx, &member, &application, q)
}

// Get returns a key by ID.
func (c Keys) Get(ctx context.Context, id string) (access.Key, error) {
	return c.Repository.Key(ctx, id)
}

// Issue makes a key and returns it, which is shown once, with its record.
func (c Keys) Issue(ctx context.Context, actor access.Actor, in Issue) (string, access.Key, error) {
	if in.Member == "" {
		return "", access.Key{}, domain.Violation("member is required")
	}
	m, err := c.Directory.Member(ctx, in.Member)
	if err != nil {
		return "", access.Key{}, domain.Invalid("member", "names no member")
	}
	if c.Ward && !m.Linked() {
		return "", access.Key{}, domain.Invalid("member", "ward signs members in: keys go to members of ward users")
	}
	project, err := c.project(ctx, in.Project)
	if err != nil {
		return "", access.Key{}, err
	}
	raw, record, err := seal.GenerateAPIKey(c.Prefix)
	if err != nil {
		return "", access.Key{}, err
	}
	key, err := c.Repository.WriteKey(ctx, actor, "create", record.ID, func(ctx context.Context, k *access.Key) error {
		id, err := c.application(ctx, in.Application)
		if err != nil {
			return err
		}
		*k = access.Key{ID: record.ID, Hash: record.Hash, ApplicationID: id, Name: in.Name, MemberID: m.ID, ProjectID: project,
			Admin: in.Admin, Allowed: in.Allowed, DenyAll: in.Allowed != nil && len(in.Allowed) == 0, RPM: in.RPM, TPM: in.TPM, MaxConcurrency: in.MaxConcurrency, ExpiresAt: in.ExpiresAt,
			Disabled: in.Disabled}
		return c.validate(ctx, k)
	})
	if err != nil {
		return "", access.Key{}, err
	}
	c.forget(key.ID)
	return raw, key, nil
}

// Mine lists every key of a member, newest first.
func (c Keys) Mine(ctx context.Context, member uuid.UUID, q page.Query) (page.Page[access.Key], error) {
	return c.Repository.ApplicationKeys(ctx, &member, nil, q)
}

// IssueOwn makes a key for a member themselves, acting for the ward
// organization organization when it is not empty. The key is never an
// admin key. Its project is by default the one that stands for the
// organization; a member who is not an admin may name no other.
func (c Keys) IssueOwn(ctx context.Context, actor access.Actor, m access.Member, organization string, in Issue) (string, access.Key, error) {
	in.Member, in.Admin = m.ID.String(), false
	if m.Role != access.RoleAdmin {
		if in.RPM < 0 || in.RPM > c.DefaultRPM {
			return "", access.Key{}, domain.Invalid("rpm", "must not exceed the configured default")
		}
		if in.TPM < 0 || (c.DefaultTPM > 0 && in.TPM > c.DefaultTPM) {
			return "", access.Key{}, domain.Invalid("tpm", "must not exceed the configured default")
		}
		if in.Application != "" {
			a, err := c.Repository.Application(ctx, in.Application)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return "", access.Key{}, err
			}
			if err != nil || a.ID != app.DefaultID {
				return "", access.Key{}, domain.Invalid("application", "only the default application is available for self-service")
			}
			in.Application = "" // use the immutable ID even if the name was reassigned
		}
	}
	var linked *access.Project
	if organization != "" {
		p, err := c.Directory.ProjectByWard(ctx, organization)
		switch {
		case err == nil:
			linked = &p
		case !errors.Is(err, domain.ErrNotFound):
			return "", access.Key{}, err
		}
	}
	switch {
	case in.Project == "" && linked != nil:
		in.Project = linked.ID.String()
	case in.Project != "" && m.Role != access.RoleAdmin:
		p, err := c.Directory.Project(ctx, in.Project)
		if err != nil || linked == nil || p.ID != linked.ID {
			return "", access.Key{}, domain.Invalid("project", "you may use only the project of the ward organization you act for")
		}
	}
	return c.Issue(ctx, actor, in)
}

// RevokeOwn revokes a key of member's as of now.
func (c Keys) RevokeOwn(ctx context.Context, actor access.Actor, member uuid.UUID, id string, now time.Time) (access.Key, error) {
	k, err := c.Repository.Key(ctx, id)
	if err != nil {
		return access.Key{}, err
	}
	if k.MemberID != member {
		return access.Key{}, domain.ErrNotFound
	}
	revoked := true
	return c.Update(ctx, actor, id, Patch{Revoked: &revoked}, now)
}

// project resolves the project ref names, nil for none.
func (c Keys) project(ctx context.Context, ref string) (*uuid.UUID, error) {
	if ref == "" {
		return nil, nil
	}
	p, err := c.Directory.Project(ctx, ref)
	if err != nil {
		return nil, domain.Invalid("project", "names no project")
	}
	return &p.ID, nil
}

// application resolves the application ref names, the default one when
// it is empty. A ref that names no application is invalid input, not a
// missing key.
func (c Keys) application(ctx context.Context, ref string) (uuid.UUID, error) {
	if ref == "" {
		return app.DefaultID, nil
	}
	a, err := c.Repository.Application(ctx, ref)
	if errors.Is(err, domain.ErrNotFound) {
		return uuid.UUID{}, domain.Invalid("application", "names no application")
	}
	return a.ID, err
}

func (c Keys) forget(id string) {
	if c.Cache != nil {
		c.Cache.ForgetKey(id)
	}
}

// Update changes a key as of now. A caller cannot revoke, expire,
// disable or demote their own key, nor move it to another member.
func (c Keys) Update(ctx context.Context, actor access.Actor, id string, p Patch, now time.Time) (access.Key, error) {
	var project *uuid.UUID
	if p.Project != nil {
		var err error
		if project, err = c.project(ctx, *p.Project); err != nil {
			return access.Key{}, err
		}
	}
	if p.Inherit && p.Allowed != nil {
		return access.Key{}, domain.Invalid("allowed", "set either inherit or allowed")
	}
	var member *access.Member
	if p.Member != nil {
		m, err := c.Directory.Member(ctx, *p.Member)
		if err != nil {
			return access.Key{}, domain.Invalid("member", "names no member")
		}
		if c.Ward && !m.Linked() {
			return access.Key{}, domain.Invalid("member", "ward signs members in: keys go to members of ward users")
		}
		member = &m
	}
	k, err := c.Repository.WriteKey(ctx, actor, "update", id, func(ctx context.Context, k *access.Key) error {
		owner := k.MemberID
		if member != nil {
			k.MemberID = member.ID
		}
		if p.Application != nil {
			id, err := c.application(ctx, *p.Application)
			if err != nil {
				return err
			}
			k.ApplicationID = id
		}
		if p.Name != nil {
			k.Name = *p.Name
		}
		if p.Project != nil {
			k.ProjectID = project
		}
		if p.Admin != nil {
			k.Admin = *p.Admin
		}
		if p.Inherit {
			k.Allowed = nil
			k.DenyAll = false
		}
		if p.Allowed != nil {
			k.Allowed = *p.Allowed
			k.DenyAll = len(k.Allowed) == 0
		}
		if p.RPM != nil {
			k.RPM = *p.RPM
		}
		if p.TPM != nil {
			k.TPM = *p.TPM
		}
		if p.MaxConcurrency != nil {
			k.MaxConcurrency = *p.MaxConcurrency
		}
		if p.SetExpiry {
			k.ExpiresAt = p.ExpiresAt
		}
		if p.Revoked != nil {
			if !*p.Revoked {
				k.RevokedAt = nil
			} else if k.RevokedAt == nil {
				t := now.UTC()
				k.RevokedAt = &t
			}
		}
		if p.Disabled != nil {
			k.Disabled = *p.Disabled
		}
		if k.ID == actor.Key {
			switch {
			case k.Disabled:
				return domain.Invalid("key", "cannot disable the current key")
			case !k.Usable(now) || !k.Admin:
				return domain.Invalid("key", "cannot revoke or demote the current key")
			case k.MemberID != owner:
				return domain.Invalid("key", "cannot move the current key to another member")
			}
		}
		return c.validate(ctx, k)
	})
	if err != nil {
		return access.Key{}, err
	}
	c.forget(k.ID)
	return k, nil
}

func (c Keys) validate(ctx context.Context, k *access.Key) error {
	if k.Admin {
		member, err := c.Repository.Member(ctx, k.MemberID)
		if err != nil {
			return err
		}
		if member.Role != access.RoleAdmin {
			return domain.Invalid("admin", "only an admin member can have an admin key")
		}
	}
	return k.Validate()
}

// Delete deletes a key other than the caller's.
func (c Keys) Delete(ctx context.Context, actor access.Actor, id string) error {
	if id == actor.Key {
		return domain.Invalid("key", "cannot delete the current key")
	}
	if _, err := c.Repository.WriteKey(ctx, actor, "delete", id, nil); err != nil {
		return err
	}
	c.forget(id)
	return nil
}
