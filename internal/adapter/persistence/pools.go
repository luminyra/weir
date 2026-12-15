package persistence

import (
	"context"
	"crypto/subtle"
	"errors"
	"maps"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"

	"github.com/luminyra/cask"
	"github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/pool"
)

var errOwner = errors.New("personal workspace belongs to another key or is unavailable")

func (s *Store) PrivatePools(ctx context.Context, key access.Key) (pools.State, error) {
	var state pools.State
	err := s.Tx(ctx, func(ctx context.Context) error {
		type settings struct {
			ID       uuid.UUID           `db:"owner_id"`
			Key      string              `db:"key_id"`
			Hash     []byte              `db:"hash"`
			Revision int64               `db:"revision"`
			Models   cask.JSON[[]string] `db:"models"`
		}
		row, err := s.db.Get[settings](ctx, `SELECT s.owner_id,s.key_id,k.hash,s.revision,s.models FROM personal_settings s JOIN keys k ON k.id=s.key_id AND k.member_id=s.owner_id FOR SHARE OF s`)
		if errors.Is(err, cask.ErrNotFound) {
			_, err = s.db.Get[struct {
				ID uuid.UUID `db:"id"`
			}](ctx, "SELECT id FROM workspace WHERE kind IS NULL")
			if errors.Is(err, cask.ErrNotFound) {
				return errOwner
			}
			return err
		}
		if err != nil {
			return err
		}
		if row.Key != key.ID || subtle.ConstantTimeCompare(row.Hash, key.Hash[:]) != 1 {
			return errOwner
		}
		state.Owner, err = s.Member(ctx, row.ID)
		if err != nil {
			return err
		}
		state.Models, state.Revision, state.Members = row.Models.V, row.Revision, pool.Selection{}
		type item struct {
			Provider string  `db:"provider"`
			Profile  *string `db:"profile"`
		}
		items, err := s.db.List[item](ctx, `SELECT p.provider,a.profile FROM account_pools p
    LEFT JOIN pool_members m ON p.id=m.pool_id LEFT JOIN subscription_accounts a ON a.id=m.account_id
    WHERE p.owner_id=@owner AND p.name='default' ORDER BY p.provider,m.position`, cask.Args{"owner": row.ID})
		if err != nil {
			return err
		}
		for _, it := range items {
			if it.Profile == nil {
				state.Members[it.Provider] = []string{}
				continue
			}
			state.Members[it.Provider] = append(state.Members[it.Provider], *it.Profile)
		}
		return nil
	})
	return state, err
}

func (s *Store) BootstrapPrivate(ctx context.Context, key access.Key, plan pools.State) (pools.State, error) {
	err := s.Tx(ctx, func(ctx context.Context) error {
		if err := s.ClaimWorkspace(ctx, "personal"); err != nil {
			return err
		}
		plan.Owner = access.Member{Name: "local", Role: access.RoleMember}
		if err := s.CreateMember(ctx, &plan.Owner); err != nil {
			return err
		}
		key.MemberID = plan.Owner.ID
		if err := s.CreateKey(ctx, &key); err != nil {
			return err
		}
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		plan.Revision = rev
		_, err = s.db.Exec(ctx, `INSERT INTO personal_settings(singleton,owner_id,key_id,models,revision)
    VALUES(true,@owner,@key,@models,@revision)`, cask.Args{"owner": plan.Owner.ID, "key": key.ID, "models": cask.JSON[[]string]{V: plan.Models}, "revision": rev})
		if err != nil {
			return err
		}
		for id := range plan.Members {
			if err := s.writePool(ctx, plan, id); err != nil {
				return err
			}
		}
		return s.Audit(ctx, audit.Entry{ActorMemberID: &plan.Owner.ID, Action: "bootstrap", Resource: "personal", ResourceID: plan.Owner.ID.String(), Detail: map[string]any{"revision": rev, "models": plan.Models}})
	})
	return plan, err
}

func (s *Store) ReplaceMembership(ctx context.Context, st pools.State, provider string) (int64, error) {
	return s.updatePrivate(ctx, st, func(ctx context.Context, rev int64) error {
		if err := s.writePool(ctx, st, provider); err != nil {
			return err
		}
		return s.Audit(ctx, audit.Entry{ActorMemberID: &st.Owner.ID, Action: "update", Resource: "pool", ResourceID: provider, Detail: map[string]any{"revision": rev, "profiles": st.Members[provider]}})
	})
}

func (s *Store) ReplaceModels(ctx context.Context, st pools.State) (int64, error) {
	return s.updatePrivate(ctx, st, func(ctx context.Context, rev int64) error {
		_, err := s.db.Exec(ctx, "UPDATE personal_settings SET models=@models WHERE owner_id=@owner", cask.Args{"models": cask.JSON[[]string]{V: st.Models}, "owner": st.Owner.ID})
		if err != nil {
			return err
		}
		for id := range st.Members {
			_, err = s.db.Exec(ctx, "INSERT INTO account_pools(owner_id,provider) VALUES(@owner,@provider) ON CONFLICT DO NOTHING", cask.Args{"owner": st.Owner.ID, "provider": id})
			if err != nil {
				return err
			}
		}
		_, err = s.db.Exec(ctx, `DELETE FROM account_pools p WHERE p.owner_id=@owner AND p.name='default'
 AND NOT EXISTS(SELECT FROM pool_members m WHERE m.pool_id=p.id)
 AND NOT jsonb_exists(@providers::jsonb, p.provider)`, cask.Args{"owner": st.Owner.ID, "providers": cask.JSON[[]string]{V: slices.Sorted(maps.Keys(st.Members))}})
		if err != nil {
			return err
		}
		return s.Audit(ctx, audit.Entry{ActorMemberID: &st.Owner.ID, Action: "update", Resource: "models", ResourceID: st.Owner.ID.String(), Detail: map[string]any{"revision": rev, "models": st.Models}})
	})
}

func (s *Store) updatePrivate(ctx context.Context, st pools.State, write func(context.Context, int64) error) (int64, error) {
	var revision int64
	err := s.Tx(ctx, func(ctx context.Context) error {
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		revision = rev
		res, err := s.db.Exec(ctx, "UPDATE personal_settings SET revision=@next WHERE owner_id=@owner AND revision=@current", cask.Args{"next": rev, "owner": st.Owner.ID, "current": st.Revision})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return domain.ErrConflict
		}
		return write(ctx, rev)
	})
	return revision, err
}

func (s *Store) writePool(ctx context.Context, st pools.State, provider string) error {
	args := cask.Args{"owner": st.Owner.ID, "provider": provider}
	_, err := s.db.Exec(ctx, "INSERT INTO account_pools(owner_id,provider) VALUES(@owner,@provider) ON CONFLICT DO NOTHING", args)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `DELETE FROM pool_members m USING account_pools p WHERE p.id=m.pool_id AND p.owner_id=@owner AND p.provider=@provider AND p.name='default'`, args)
	if err != nil {
		return err
	}
	for pos, name := range st.Members[provider] {
		args["profile"] = name
		_, err = s.db.Exec(ctx, "INSERT INTO subscription_accounts(owner_id,provider,profile) VALUES(@owner,@provider,@profile) ON CONFLICT DO NOTHING", args)
		if err != nil {
			return err
		}
		args["pos"] = pos
		_, err = s.db.Exec(ctx, `INSERT INTO pool_members(owner_id,provider,pool_id,account_id,position)
   SELECT @owner,@provider,p.id,a.id,@pos FROM account_pools p
   JOIN subscription_accounts a USING(owner_id,provider)
   WHERE p.owner_id=@owner AND p.provider=@provider AND p.name='default' AND a.profile=@profile`, args)
		if err != nil {
			return err
		}
		delete(args, "pos")
	}
	return nil
}

func (s *Store) SaveReading(ctx context.Context, owner access.Member, r pool.Reading) error {
	id, profile, _ := strings.Cut(r.Account, ":")
	_, err := s.db.Exec(ctx, `UPDATE subscription_accounts SET last_reading=@reading WHERE owner_id=@owner AND provider=@provider AND profile=@profile`,
		cask.Args{"reading": cask.JSON[pool.Reading]{V: r}, "owner": owner.ID, "provider": id, "profile": profile})
	return err
}
func (s *Store) LastReadings(ctx context.Context, owner access.Member) ([]pool.Reading, error) {
	type row struct {
		Reading cask.JSON[pool.Reading] `db:"last_reading"`
	}
	rows, err := s.db.List[row](ctx, "SELECT last_reading FROM subscription_accounts WHERE owner_id=@owner AND last_reading IS NOT NULL", cask.Args{"owner": owner.ID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, func(r row) pool.Reading { return r.Reading.V }), nil
}
