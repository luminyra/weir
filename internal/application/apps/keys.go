package apps

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/seal"
	"github.com/luminyra/weir/internal/domain/app"
)

// Keys runs the API key use cases of applications.
type Keys struct {
	Repository KeyRepository
	// Directory resolves the members and projects a request names.
	Directory Directory
	// Cache is the key cache to clear after a change; nil when there is
	// none.
	Cache KeyCache
	// Prefix is the prefix of the keys Issue makes.
	Prefix string
}

// Issue asks for a new key.
type Issue struct {
	// Application is the ID or name of the key's application; empty is
	// the default application.
	Application string
	// Member and Project are the IDs or names of the key's member and
	// project; Project may be empty.
	Member    string
	Project   string
	Name      string
	Admin     bool
	Allowed   []string
	RPM       int
	ExpiresAt *time.Time
}

// Patch changes the fields of a key that are set.
type Patch struct {
	Name    *string
	Inherit bool
	// Project is the ID or name of the key's project; "" clears it.
	Project *string
	Admin   *bool
	Allowed *[]string
	RPM     *int
	// ExpiresAt replaces the expiry when SetExpiry is true; nil clears it.
	ExpiresAt *time.Time
	SetExpiry bool
	Revoked   *bool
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
	project, err := c.project(ctx, in.Project)
	if err != nil {
		return "", access.Key{}, err
	}
	raw, record, err := seal.GenerateAPIKey(c.Prefix)
	if err != nil {
		return "", access.Key{}, err
	}
	key, err := c.Repository.WriteKey(ctx, actor, "create", record.ID, func(ctx context.Context, k *access.Key) error {
		id := app.DefaultID
		if in.Application != "" {
			a, err := c.Repository.Application(ctx, in.Application)
			if err != nil {
				return err
			}
			id = a.ID
		}
		*k = access.Key{ID: record.ID, Hash: record.Hash, ApplicationID: id, Name: in.Name, MemberID: m.ID, ProjectID: project,
			Admin: in.Admin, Allowed: in.Allowed, DenyAll: in.Allowed != nil && len(in.Allowed) == 0, RPM: in.RPM, ExpiresAt: in.ExpiresAt}
		return c.validate(ctx, k)
	})
	if err != nil {
		return "", access.Key{}, err
	}
	c.forget(key.ID)
	return raw, key, nil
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

func (c Keys) forget(id string) {
	if c.Cache != nil {
		c.Cache.ForgetKey(id)
	}
}

// Update changes a key as of now. A caller cannot revoke, expire or
// demote their own key.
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
	k, err := c.Repository.WriteKey(ctx, actor, "update", id, func(ctx context.Context, k *access.Key) error {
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
		if k.ID == actor.Key && (!k.Usable(now) || !k.Admin) {
			return domain.Invalid("key", "cannot revoke or demote the current key")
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
