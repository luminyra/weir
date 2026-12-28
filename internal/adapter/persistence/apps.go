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
	"github.com/luminyra/weir/internal/domain/spend"
)

type applicationPO struct {
	ID               uuid.UUID           `db:"id,pk"`
	Name             string              `db:"name"`
	Disabled         bool                `db:"disabled"`
	Allowed          cask.JSON[[]string] `db:"allowed"`
	AllowedProviders cask.JSON[[]string] `db:"allowed_providers"`
	MaxConcurrency   int                 `db:"max_concurrency"`
	DurableUsage     bool                `db:"durable_usage"`
	WardIssuer       string              `db:"ward_issuer"`
	WardAppID        string              `db:"ward_app_id"`
	SafetyPolicy     *uuid.UUID          `db:"safety_policy"`
	Revision         int64               `db:"revision"`
	CreatedAt        time.Time           `db:"created_at"`
	UpdatedAt        time.Time           `db:"updated_at"`
}

func (p applicationPO) domain() app.Application {
	return app.Application{ID: p.ID, Name: p.Name, Disabled: p.Disabled, Allowed: p.Allowed.V, AllowedProviders: p.AllowedProviders.V, MaxConcurrency: p.MaxConcurrency, SafetyPolicy: p.SafetyPolicy, DurableUsage: p.DurableUsage, WardIssuer: p.WardIssuer, WardAppID: p.WardAppID, Revision: p.Revision, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

func (s *Store) Application(ctx context.Context, ref string) (app.Application, error) {
	if id, err := uuid.Parse(ref); err == nil {
		row, err := s.applications.Get(ctx, id)
		return row.domain(), mapErr(err)
	}
	row, err := s.db.Get[applicationPO](ctx, "SELECT * FROM applications WHERE lower(name)=lower(@ref)", cask.Args{"ref": ref})
	return row.domain(), mapErr(err)
}

// LinkedApplication returns the one application linked to a ward app,
// whose issuer it may write with or without a slash at the end.
func (s *Store) LinkedApplication(ctx context.Context, issuer, appID string) (app.Application, error) {
	rows, err := s.db.List[applicationPO](ctx, "SELECT * FROM applications WHERE ward_issuer <> '' AND ward_app_id = @app AND rtrim(ward_issuer, '/') = rtrim(@issuer, '/') LIMIT 2",
		cask.Args{"issuer": issuer, "app": appID})
	if err != nil {
		return app.Application{}, err
	}
	if len(rows) == 0 || appID == "" {
		return app.Application{}, domain.ErrNotFound
	}
	// The unique index covers stored issuers. Older rows may differ only by
	// a trailing slash and refer to the same Ward registration.
	if len(rows) > 1 {
		return app.Application{}, domain.ErrConflict
	}
	return rows[0].domain(), nil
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

// WriteApplication writes a create, update or delete of a with a new
// workspace revision, which it sets on a, refusing a change of a revision
// other than the one stored. The command around it audits the change.
func (s *Store) WriteApplication(ctx context.Context, action string, a *app.Application) error {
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
		po := applicationPO{ID: a.ID, Name: a.Name, Disabled: a.Disabled, Allowed: cask.JSON[[]string]{V: a.Allowed}, AllowedProviders: cask.JSON[[]string]{V: a.AllowedProviders}, MaxConcurrency: a.MaxConcurrency, DurableUsage: a.DurableUsage, WardIssuer: a.WardIssuer, WardAppID: a.WardAppID, SafetyPolicy: a.SafetyPolicy, Revision: rev, UpdatedAt: a.UpdatedAt}
		switch action {
		case "create":
			a.CreatedAt = a.UpdatedAt
			po.CreatedAt = a.CreatedAt
			err = policyErr(s.applications.Insert(ctx, &po))
		case "update":
			err = s.applications.Update(ctx, &po, &po.Name, &po.Disabled, &po.Allowed, &po.AllowedProviders, &po.MaxConcurrency, &po.DurableUsage, &po.WardIssuer, &po.WardAppID, &po.SafetyPolicy, &po.Revision, &po.UpdatedAt)
			err = policyErr(err)
		case "delete":
			for _, kind := range []string{spend.SubjectApplication, spend.SubjectResources} {
				if _, e := s.Budget(ctx, spend.Subject(kind, a.ID.String())); !errors.Is(e, domain.ErrNotFound) {
					if e != nil {
						return e
					}
					return domain.Invalid("application", "remove the application budget first")
				}
			}
			err = s.applications.Delete(ctx, a.ID)
			if isForeignKey(err) {
				return domain.Invalid("application", "remove its keys first")
			}
		default:
			return domain.Invalid("action", "unknown application command")
		}
		return mapErr(err)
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
		SafetyPolicy      *uuid.UUID                          `db:"safety_policy"`
		DurableUsage      bool                                `db:"durable_usage"`
		Revision          int64                               `db:"revision"`
	}
	r, err := s.db.Get[row](ctx, `SELECT k.*, m.name AS member_name, m.email AS member_email, m.role,
    m.created_at AS joined, m.updated_at AS modified, a.name AS app_name,
    a.allowed AS grants, a.allowed_providers, a.safety_policy, a.durable_usage, a.revision, m.max_concurrency AS member_concurrency, a.max_concurrency AS app_concurrency,
    COALESCE((SELECT jsonb_object_agg(subject, limits) FROM budgets
        WHERE subject IN ('key:' || k.id, 'member:' || k.member_id::text,
            'project:' || k.project_id::text, 'application:' || a.id::text, 'resources:' || a.id::text)), '{}'::jsonb) AS limits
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
		Application: app.Application{ID: k.ApplicationID, Name: r.AppName, Allowed: r.Grants.V, AllowedProviders: r.AllowedProviders.V, MaxConcurrency: r.AppConcurrency, SafetyPolicy: r.SafetyPolicy, DurableUsage: r.DurableUsage, Revision: r.Revision},
	}, nil
}

// WriteKey writes a create, update or delete of the key id with a new
// workspace revision, which it returns. An update or delete locks the
// stored key and applies apply to it, so that a partial update, a
// revocation included, applies to the latest committed key. The command
// around it audits the change.
func (s *Store) WriteKey(ctx context.Context, action, id string, apply func(context.Context, *access.Key) error) (access.Key, int64, error) {
	var key access.Key
	var revision int64
	err := s.Tx(ctx, func(ctx context.Context) error {
		key = access.Key{} // a retried transaction starts over
		var err error
		if revision, err = s.revise(ctx); err != nil {
			return err
		}
		if action != "create" {
			row, err := s.db.Get[keyPO](ctx, "SELECT * FROM keys WHERE id=@id FOR UPDATE", cask.Args{"id": id})
			if err != nil {
				return mapErr(err)
			}
			key = row.domain()
		}
		before := key
		if apply != nil {
			if err := apply(ctx, &key); err != nil {
				return err
			}
		}
		if action == "update" && (key.MemberID != before.MemberID || before.RevokedAt != nil && key.RevokedAt == nil) {
			// It would give a member who is turned off a key that works once
			// they are turned on.
			if err := s.memberOn(ctx, key.MemberID); err != nil {
				return err
			}
		}
		switch action {
		case "create":
			return s.CreateKey(ctx, &key)
		case "update":
			return s.UpdateKey(ctx, &key)
		case "delete":
			return s.DeleteKey(ctx, id)
		}
		return domain.Invalid("action", "unknown key command")
	})
	return key, revision, err
}
