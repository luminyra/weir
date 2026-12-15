package apps

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/seal"
	"github.com/luminyra/weir/internal/domain/app"
)

type KeyRepository interface {
	Application(context.Context, string) (app.Application, error)
	Member(context.Context, uuid.UUID) (access.Member, error)
	// WriteKey locks the current record before applying a partial update.
	WriteKey(context.Context, access.Actor, string, string, func(context.Context, *access.Key) error) (access.Key, error)
}

type Keys struct {
	Repository KeyRepository
	Prefix     string
}

type Issue struct {
	Application string
	Member      uuid.UUID
	Name        string
	Admin       bool
	Allowed     []string
	Project     *uuid.UUID
	RPM         int
	ExpiresAt   *time.Time
}

type Patch struct {
	Name       *string
	Inherit    bool
	Project    *uuid.UUID
	SetProject bool
	Admin      *bool
	Allowed    *[]string
	RPM        *int
	ExpiresAt  *time.Time
	SetExpiry  bool
	Revoked    *bool
}

func (c Keys) Issue(ctx context.Context, actor access.Actor, in Issue) (string, access.Key, error) {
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
		*k = access.Key{ID: record.ID, Hash: record.Hash, ApplicationID: id, Name: in.Name, MemberID: in.Member, ProjectID: in.Project,
			Admin: in.Admin, Allowed: in.Allowed, DenyAll: in.Allowed != nil && len(in.Allowed) == 0, RPM: in.RPM, ExpiresAt: in.ExpiresAt}
		return c.validate(ctx, k)
	})
	if err != nil {
		return "", access.Key{}, err
	}
	return raw, key, nil
}

func (c Keys) Update(ctx context.Context, actor access.Actor, id string, p Patch, now time.Time) (access.Key, error) {
	if p.Inherit && p.Allowed != nil {
		return access.Key{}, domain.Invalid("allowed", "set either inherit or allowed")
	}
	return c.Repository.WriteKey(ctx, actor, "update", id, func(ctx context.Context, k *access.Key) error {
		if p.Name != nil {
			k.Name = *p.Name
		}
		if p.SetProject {
			k.ProjectID = p.Project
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

func (c Keys) Delete(ctx context.Context, actor access.Actor, id string) error {
	if id == actor.Key {
		return domain.Invalid("key", "cannot delete the current key")
	}
	_, err := c.Repository.WriteKey(ctx, actor, "delete", id, nil)
	return err
}
