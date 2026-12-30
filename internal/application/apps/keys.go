package apps

import (
	"context"
	"errors"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// Keys runs the API key use cases of applications. Each change is a writ
// command in a file of its own (issue_key.go, update_key.go, ...): admins
// issue, change and delete any key, every member revokes their own, and those
// of SelfServiceApps issue their own. A key, its workspace revision and its
// audit entry commit in one transaction.
type Keys struct {
	DefaultRPM int
	// DefaultTPM caps the tokens per minute of a key a member makes for
	// themselves; zero caps none.
	DefaultTPM int
	// SelfServiceApps are the ward apps whose members make keys for
	// themselves; admins do so from any app.
	SelfServiceApps []string
	Repository      KeyRepository
	// Directory resolves the members and projects a request names.
	Directory Directory
	// Cache is the key cache to clear after a change; nil when there is
	// none.
	Cache KeyCache
	// Prefix is the prefix of the keys Issue makes.
	Prefix string
	// Ward is set when ward signs members in: keys go only to the members
	// of ward users.
	Ward    bool
	Changes Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		issue     writ.Command[IssueKey, Issued]
		issueOwn  writ.Command[IssueOwnKey, Issued]
		update    writ.Command[UpdateKey, access.Key]
		revokeOwn writ.Command[RevokeOwnKey, access.Key]
		delete    writ.Command[DeleteKey, struct{}]
	}
}

func (c *Keys) commands() *Keys {
	c.once.Do(func() {
		admin := changes.Layers(c.Layers, c.Changes.Commit(), true)
		// Every member may revoke their own keys, and those of SelfServiceApps
		// issue them, which IssueOwnKey checks.
		own := changes.Layers(c.Layers, c.Changes.Commit(), false)
		c.cmd.issue = writ.NewCommand("apps.IssueKey", issueKey{c}, admin...)
		c.cmd.issueOwn = writ.NewCommand("apps.IssueOwnKey", issueOwnKey{c}, own...)
		c.cmd.update = writ.NewCommand("apps.UpdateKey", updateKey{c}, admin...)
		c.cmd.revokeOwn = writ.NewCommand("apps.RevokeOwnKey", revokeOwnKey{c}, own...)
		c.cmd.delete = writ.NewCommand("apps.DeleteKey", deleteKey{c}, admin...)
	})
	return c
}

// Issue asks for a new key.
type Issue struct {
	// Application is the ID or name of the key's application; empty is
	// the default application.
	Application string
	// Member and Project are the IDs or names of the key's member and
	// project; Project may be empty.
	Member  string
	Project string
	Name    string
	Admin   bool
	// EndUsers makes the application's own key; see [access.Key].
	EndUsers       bool
	Allowed        []string
	RPM            int
	TPM            int
	MaxConcurrency int
	ExpiresAt      *time.Time
	// Disabled makes the key turned off until it is enabled.
	Disabled bool
}

// Issued is a key just made: its secret, which is shown once, and its
// record.
type Issued struct {
	Secret string
	Key    access.Key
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
	EndUsers       *bool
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

// Validate refuses a patch that both inherits and sets the allowed list.
func (p Patch) Validate() error {
	if p.Inherit && p.Allowed != nil {
		return domain.Invalid("allowed", "set either inherit or allowed")
	}
	return nil
}

// List lists keys newest first, those of the member and application refs
// name when they are not empty.
func (c *Keys) List(ctx context.Context, memberRef, applicationRef string, q page.Query) (page.Page[access.Key], error) {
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
func (c *Keys) Own(ctx context.Context, member, application uuid.UUID, q page.Query) (page.Page[access.Key], error) {
	return c.Repository.ApplicationKeys(ctx, &member, &application, q)
}

// Get returns a key by ID.
func (c *Keys) Get(ctx context.Context, id string) (access.Key, error) {
	return c.Repository.Key(ctx, id)
}

// Mine lists every key of a member, newest first.
func (c *Keys) Mine(ctx context.Context, member uuid.UUID, q page.Query) (page.Page[access.Key], error) {
	return c.Repository.ApplicationKeys(ctx, &member, nil, q)
}

// Issue makes a key and returns it, which is shown once, with its record.
func (c *Keys) Issue(ctx context.Context, actor access.Actor, in Issue) (string, access.Key, error) {
	return c.issued(c.commands().cmd.issue.Handle(ctx, IssueKey{By: actor, Issue: in}))
}

// IssueOwn makes a key for a member themselves, acting for the ward
// organization organization when it is not empty. The key is never an
// admin key. Its project is by default the one that stands for the
// organization; a member who is not an admin may name no other.
func (c *Keys) IssueOwn(ctx context.Context, actor access.Actor, m access.Member, organization string, in Issue) (string, access.Key, error) {
	return c.issued(c.commands().cmd.issueOwn.Handle(ctx, IssueOwnKey{By: actor, Member: m, Organization: organization, Issue: in}))
}

func (c *Keys) issued(out Issued, err error) (string, access.Key, error) {
	if err != nil {
		return "", access.Key{}, err
	}
	c.forget(out.Key.ID)
	return out.Secret, out.Key, nil
}

// Update changes a key as of now. A caller cannot revoke, expire,
// disable or demote their own key, nor move it to another member.
func (c *Keys) Update(ctx context.Context, actor access.Actor, id string, p Patch, now time.Time) (access.Key, error) {
	k, err := c.commands().cmd.update.Handle(ctx, UpdateKey{By: actor, ID: id, Patch: p, Now: now})
	if err == nil {
		c.forget(k.ID)
	}
	return k, err
}

// RevokeOwn revokes a key of member's as of now.
func (c *Keys) RevokeOwn(ctx context.Context, actor access.Actor, member uuid.UUID, id string, now time.Time) (access.Key, error) {
	k, err := c.commands().cmd.revokeOwn.Handle(ctx, RevokeOwnKey{By: actor, Member: member, ID: id, Now: now})
	if err == nil {
		c.forget(k.ID)
	}
	return k, err
}

// Delete deletes a key other than the caller's.
func (c *Keys) Delete(ctx context.Context, actor access.Actor, id string) error {
	if _, err := c.commands().cmd.delete.Handle(ctx, DeleteKey{By: actor, ID: id}); err != nil {
		return err
	}
	c.forget(id)
	return nil
}

// issue makes a key for in, which names its member.
func (c *Keys) issue(ctx context.Context, actor access.Actor, in Issue) (Issued, error) {
	m, err := c.Directory.Member(ctx, in.Member)
	if err != nil {
		return Issued{}, memberErr(err)
	}
	if c.Ward && !m.Linked() {
		return Issued{}, domain.Invalid("member", "ward signs members in: keys go to members of ward users")
	}
	project, err := c.project(ctx, in.Project)
	if err != nil {
		return Issued{}, err
	}
	raw, record, err := seal.GenerateAPIKey(c.Prefix)
	if err != nil {
		return Issued{}, err
	}
	key, err := c.write(ctx, actor, "create", record.ID, func(ctx context.Context, k *access.Key) error {
		id, err := c.application(ctx, in.Application)
		if err != nil {
			return err
		}
		*k = access.Key{ID: record.ID, Hash: record.Hash, ApplicationID: id, Name: in.Name, MemberID: m.ID, ProjectID: project,
			Admin: in.Admin, EndUsers: in.EndUsers, Allowed: in.Allowed, DenyAll: in.Allowed != nil && len(in.Allowed) == 0, RPM: in.RPM, TPM: in.TPM, MaxConcurrency: in.MaxConcurrency, ExpiresAt: in.ExpiresAt,
			Disabled: in.Disabled}
		return c.validate(ctx, k)
	})
	if err != nil {
		return Issued{}, err
	}
	return Issued{Secret: raw, Key: key}, nil
}

// update applies p to the key id as of now.
func (c *Keys) update(ctx context.Context, actor access.Actor, id string, p Patch, now time.Time) (access.Key, error) {
	var project *uuid.UUID
	if p.Project != nil {
		var err error
		if project, err = c.project(ctx, *p.Project); err != nil {
			return access.Key{}, err
		}
	}
	var member *access.Member
	if p.Member != nil {
		m, err := c.Directory.Member(ctx, *p.Member)
		if err != nil {
			return access.Key{}, memberErr(err)
		}
		if c.Ward && !m.Linked() {
			return access.Key{}, domain.Invalid("member", "ward signs members in: keys go to members of ward users")
		}
		member = &m
	}
	return c.write(ctx, actor, "update", id, func(ctx context.Context, k *access.Key) error {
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
		if p.EndUsers != nil {
			k.EndUsers = *p.EndUsers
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
}

// write writes a change of the key id through the repository and raises
// it, with where the key was before an update that moved it.
func (c *Keys) write(ctx context.Context, actor access.Actor, action, id string, apply func(context.Context, *access.Key) error) (access.Key, error) {
	var previous access.Key
	recorded := apply
	if apply != nil {
		recorded = func(ctx context.Context, k *access.Key) error {
			previous = *k
			return apply(ctx, k)
		}
	}
	key, revision, err := c.Repository.WriteKey(ctx, action, id, recorded)
	if err != nil {
		return access.Key{}, err
	}
	if apply == nil {
		previous = key
	}
	changes.Raise(ctx, actor, action, "key", id, keyDetail(revision, action, previous, key))
	return key, nil
}

// keyDetail is the audit detail of a key change: the key as written and,
// for an update that moved it, the member, application or project it
// had, so that a move can be traced.
func keyDetail(revision int64, action string, previous, key access.Key) map[string]any {
	d := map[string]any{"revision": revision, "member_id": key.MemberID, "application_id": key.ApplicationID, "project_id": key.ProjectID,
		"name": key.Name, "admin": key.Admin, "end_users": key.EndUsers, "revoked": key.RevokedAt != nil, "disabled": key.Disabled,
		"allowed": key.Allowed, "deny_all": key.DenyAll, "max_concurrency": key.MaxConcurrency}
	if action != "update" {
		return d
	}
	if previous.MemberID != key.MemberID {
		d["previous_member_id"] = previous.MemberID
	}
	if previous.ApplicationID != key.ApplicationID {
		d["previous_application_id"] = previous.ApplicationID
	}
	if !sameProject(previous.ProjectID, key.ProjectID) {
		d["previous_project_id"] = previous.ProjectID
	}
	return d
}

func sameProject(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// project resolves the project ref names, nil for none.
func (c *Keys) project(ctx context.Context, ref string) (*uuid.UUID, error) {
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
func (c *Keys) application(ctx context.Context, ref string) (uuid.UUID, error) {
	if ref == "" {
		return app.DefaultID, nil
	}
	a, err := c.Repository.Application(ctx, ref)
	if errors.Is(err, domain.ErrNotFound) {
		return uuid.UUID{}, domain.Invalid("application", "names no application")
	}
	return a.ID, err
}

func (c *Keys) forget(id string) {
	if c.Cache != nil {
		c.Cache.ForgetKey(id)
	}
}

func (c *Keys) validate(ctx context.Context, k *access.Key) error {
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

// memberErr is the error of a key's member that cannot be looked up: an
// invalid input when the member does not exist, the lookup's own error,
// such as a database failure, otherwise.
func memberErr(err error) error {
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalid) {
		return domain.Invalid("member", "names no member")
	}
	return err
}
