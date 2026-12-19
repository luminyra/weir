package persistence

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/spend"
)

type applicationPO struct {
	ID               uuid.UUID           `db:"id,pk"`
	Name             string              `db:"name"`
	Disabled         bool                `db:"disabled"`
	Allowed          cask.JSON[[]string] `db:"allowed"`
	AllowedProviders cask.JSON[[]string] `db:"allowed_providers"`
	MaxConcurrency   int                 `db:"max_concurrency"`
	WardIssuer       string              `db:"ward_issuer"`
	WardAppID        string              `db:"ward_app_id"`
	Revision         int64               `db:"revision"`
	CreatedAt        time.Time           `db:"created_at"`
	UpdatedAt        time.Time           `db:"updated_at"`
}

func (p applicationPO) domain() app.Application {
	return app.Application{ID: p.ID, Name: p.Name, Disabled: p.Disabled, Allowed: p.Allowed.V, AllowedProviders: p.AllowedProviders.V, MaxConcurrency: p.MaxConcurrency, WardIssuer: p.WardIssuer, WardAppID: p.WardAppID, Revision: p.Revision, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

func (s *Store) Application(ctx context.Context, ref string) (app.Application, error) {
	if id, err := uuid.Parse(ref); err == nil {
		row, err := s.applications.Get(ctx, id)
		return row.domain(), mapErr(err)
	}
	row, err := s.db.Get[applicationPO](ctx, "SELECT * FROM applications WHERE lower(name)=lower(@ref)", cask.Args{"ref": ref})
	return row.domain(), mapErr(err)
}

func (s *Store) Applications(ctx context.Context, limit int, after string) ([]app.Application, string, error) {
	p, err := findPage(ctx, s.applications, nil, "name", page.Query{Limit: limit, After: after}, plain(applicationPO.domain))
	return p.Items, p.Next, err
}

// revise must run inside the change transaction.
func (s *Store) revise(ctx context.Context) (int64, error) {
	row, err := s.db.Get[struct {
		Revision int64 `db:"revision"`
	}](ctx, "UPDATE workspace SET revision=revision+1 RETURNING revision")
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(ctx, "SELECT pg_notify('"+Channel+"', json_build_object('workspace',id,'revision',revision)::text) FROM workspace")
	return row.Revision, err
}

func (s *Store) Commit(ctx context.Context, actor access.Actor, action string, a *app.Application) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		var previous []string
		if action != "create" {
			old, err := s.db.Get[applicationPO](ctx, "SELECT * FROM applications WHERE id=@id FOR UPDATE", cask.Args{"id": a.ID})
			if err != nil {
				return mapErr(err)
			}
			if old.Revision != a.Revision {
				return domain.ErrConflict
			}
			previous = old.AllowedProviders.V
		}
		if action != "delete" && a.LimitsProviders() {
			for _, ref := range a.AllowedProviders {
				if slices.Contains(previous, ref) {
					continue
				}
				id, err := uuid.Parse(ref)
				if err != nil {
					return domain.Invalid("allowed_providers", "use provider UUIDs")
				}
				n, err := s.providers.Count(ctx, cask.Args{"id": id})
				if err != nil {
					return err
				}
				if n == 0 {
					return domain.Invalid("allowed_providers", "unknown provider "+ref)
				}
			}
		}
		a.Revision = rev
		a.UpdatedAt = s.stamp()
		if a.AllowedProviders == nil {
			a.AllowedProviders = []string{"*"}
		}
		po := applicationPO{ID: a.ID, Name: a.Name, Disabled: a.Disabled, Allowed: cask.JSON[[]string]{V: a.Allowed}, AllowedProviders: cask.JSON[[]string]{V: a.AllowedProviders}, MaxConcurrency: a.MaxConcurrency, WardIssuer: a.WardIssuer, WardAppID: a.WardAppID, Revision: rev, UpdatedAt: a.UpdatedAt}
		switch action {
		case "create":
			a.CreatedAt = a.UpdatedAt
			po.CreatedAt = a.CreatedAt
			err = s.applications.Insert(ctx, &po)
		case "update":
			err = s.applications.Update(ctx, &po, &po.Name, &po.Disabled, &po.Allowed, &po.AllowedProviders, &po.MaxConcurrency, &po.WardIssuer, &po.WardAppID, &po.Revision, &po.UpdatedAt)
		case "delete":
			if _, e := s.Budget(ctx, spend.Subject(spend.SubjectApplication, a.ID.String())); !errors.Is(e, domain.ErrNotFound) {
				if e != nil {
					return e
				}
				return domain.Invalid("application", "remove the application budget first")
			}
			err = s.applications.Delete(ctx, a.ID)
			if isForeignKey(err) {
				return domain.Invalid("application", "remove its keys first")
			}
		default:
			return domain.Invalid("action", "unknown application command")
		}
		if err != nil {
			return mapErr(err)
		}
		return s.Audit(ctx, audit.Entry{ActorKeyID: actor.Key, ActorMemberID: &actor.Member, Action: action, Resource: "application", ResourceID: a.ID.String(), Detail: map[string]any{"name": a.Name, "disabled": a.Disabled, "allowed": a.Allowed, "allowed_providers": a.AllowedProviders, "max_concurrency": a.MaxConcurrency, "ward_issuer": a.WardIssuer, "ward_app_id": a.WardAppID, "revision": rev}})
	})
}

// Access reads the key, member and grants at one PostgreSQL snapshot.
func (s *Store) Access(ctx context.Context, id string) (inference.Principal, error) {
	type row struct {
		keyPO
		Limits            cask.JSON[map[string][]spend.Limit] `db:"limits"`
		MemberName        string                              `db:"member_name"`
		MemberEmail       string                              `db:"member_email"`
		Role              string                              `db:"role"`
		Joined            time.Time                           `db:"joined"`
		Modified          time.Time                           `db:"modified"`
		AppName           string                              `db:"app_name"`
		Grants            cask.JSON[[]string]                 `db:"grants"`
		AllowedProviders  cask.JSON[[]string]                 `db:"allowed_providers"`
		MemberConcurrency int                                 `db:"member_concurrency"`
		AppConcurrency    int                                 `db:"app_concurrency"`
		Revision          int64                               `db:"revision"`
	}
	r, err := s.db.Get[row](ctx, `SELECT k.*, m.name AS member_name, m.email AS member_email, m.role,
    m.created_at AS joined, m.updated_at AS modified, a.name AS app_name,
    a.allowed AS grants, a.allowed_providers, a.revision, m.max_concurrency AS member_concurrency, a.max_concurrency AS app_concurrency,
    COALESCE((SELECT jsonb_object_agg(subject, limits) FROM budgets
        WHERE subject IN ('key:' || k.id, 'member:' || k.member_id::text,
            'project:' || k.project_id::text, 'application:' || a.id::text)), '{}'::jsonb) AS limits
 FROM keys k JOIN members m ON m.id=k.member_id
 JOIN applications a ON a.id=k.application_id
 WHERE k.id=@id AND NOT m.disabled AND NOT a.disabled`, cask.Args{"id": id})
	if err != nil {
		return inference.Principal{}, mapErr(err)
	}
	k := r.domain()
	limits := make(map[string][]budget.Limit, len(r.Limits.V))
	for subject, items := range r.Limits.V {
		b := spend.Budget{Subject: subject, Limits: items}
		if err := b.Validate(); err != nil {
			return inference.Principal{}, err
		}
		limits[subject] = b.BudgetLimits()
	}
	return inference.Principal{
		Key: &k, Limits: limits,
		Member:      access.Member{ID: k.MemberID, Name: r.MemberName, Role: access.Role(r.Role), Email: r.MemberEmail, MaxConcurrency: r.MemberConcurrency, CreatedAt: r.Joined, UpdatedAt: r.Modified},
		Application: app.Application{ID: k.ApplicationID, Name: r.AppName, Allowed: r.Grants.V, AllowedProviders: r.AllowedProviders.V, MaxConcurrency: r.AppConcurrency, Revision: r.Revision},
	}, nil
}

// WriteKey serializes policy changes with their audit and revision. A partial
// update always applies to the latest committed key, including revocation.
func (s *Store) WriteKey(ctx context.Context, actor access.Actor, action, id string, apply func(context.Context, *access.Key) error) (access.Key, error) {
	var key access.Key
	err := s.Tx(ctx, func(ctx context.Context) error {
		key = access.Key{} // a retried transaction starts over
		revision, err := s.revise(ctx)
		if err != nil {
			return err
		}
		if action != "create" {
			row, err := s.db.Get[keyPO](ctx, "SELECT * FROM keys WHERE id=@id FOR UPDATE", cask.Args{"id": id})
			if err != nil {
				return mapErr(err)
			}
			key = row.domain()
		}
		previous := key
		if apply != nil {
			if err := apply(ctx, &key); err != nil {
				return err
			}
		}
		switch action {
		case "create":
			err = s.CreateKey(ctx, &key)
		case "update":
			err = s.UpdateKey(ctx, &key)
		case "delete":
			err = s.DeleteKey(ctx, id)
		default:
			return domain.Invalid("action", "unknown key command")
		}
		if err != nil {
			return err
		}
		return s.Audit(ctx, audit.Entry{ActorKeyID: actor.Key, ActorMemberID: &actor.Member, Action: action, Resource: "key", ResourceID: id,
			Detail: keyDetail(revision, action, previous, key)})
	})
	return key, err
}

// keyDetail is the audit detail of a key change: the key as written and,
// for an update that moved it, the member, application or project it
// had, so that a move can be traced.
func keyDetail(revision int64, action string, previous, key access.Key) map[string]any {
	d := map[string]any{"revision": revision, "member_id": key.MemberID, "application_id": key.ApplicationID, "project_id": key.ProjectID,
		"name": key.Name, "admin": key.Admin, "revoked": key.RevokedAt != nil, "disabled": key.Disabled,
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
