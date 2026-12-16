package personal

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/conc"

	"github.com/luminyra/weir/internal/application/inference"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/pool"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// allowance is an account's quota reading, as its worker reports it.
type allowance pool.Reading

const quotaReadTimeout = 25 * time.Second

// read asks the worker for the account's quota windows. It waits for the
// account's semaphore, so it never runs beside a generation.
func (p *plugin) read(ctx context.Context) (allowance, error) {
	ctx, cancel := context.WithTimeout(ctx, quotaReadTimeout)
	defer cancel()
	select {
	case p.slot <- struct{}{}:
		defer func() { <-p.slot }()
	case <-ctx.Done():
		return allowance{}, ctx.Err()
	}
	cmd := worker(ctx, "usage", p.file, "")
	cmd.Env = p.env()
	data, err := cmd.Output()
	var a allowance
	if err != nil || json.Unmarshal(data, &a) != nil || (!a.Unsupported && len(a.Windows) == 0) {
		return allowance{}, errors.New("quota unavailable, check login and CLI or plugin support")
	}
	for i, w := range a.Windows {
		a.Windows[i].Remaining = max(0, 100-w.Used)
	}
	now := time.Now().UTC()
	a.ReadAt = &now
	return a, nil
}

// quota is the part of a that limits model on the provider id.
func (a *allowance) quota(id uuid.UUID, model string) upstream.Quota {
	q := upstream.Quota{CredentialID: id, ReadAt: a.ReadAt, Error: a.Error}
	for _, w := range a.Windows {
		if w.Model == "" || strings.Contains(strings.ToLower(model), strings.ToLower(w.Model)) {
			q.Windows = append(q.Windows, w.QuotaWindow)
		}
	}
	return q
}

// One report per account feeds each of its models. A model-specific
// allowance must not turn off the other models in the subscription.
type subscription struct {
	worker  *plugin
	targets map[uuid.UUID]string
	report  allowance
}

// subscriptions groups the targets of st by the account that serves them.
func subscriptions(st *inference.State, active transport) []*subscription {
	var accounts []*subscription
	byWorker := map[*plugin]*subscription{}
	for _, rt := range st.Routes() {
		for _, target := range rt.Targets {
			p := active[target.Provider]
			sub := byWorker[p]
			if sub == nil {
				id, _, _ := strings.Cut(target.Provider, ".")
				sub = &subscription{worker: p, targets: map[uuid.UUID]string{}, report: allowance{Account: id + ":" + p.profile}}
				byWorker[p] = sub
				accounts = append(accounts, sub)
			}
			up, _ := st.Upstream(target.Provider)
			sub.targets[up.ID] = target.Model
		}
	}
	slices.SortFunc(accounts, func(a, b *subscription) int { return strings.Compare(a.report.Account, b.report.Account) })
	return accounts
}

// readings remembers each account's last quota reading: in memory, also
// while the account is unmounted, and in the workspace across restarts.
type readings struct {
	last  sync.Map       // provider:profile → allowance
	store poolapp.Quotas // nil keeps the readings in memory only
	owner access.Member
}

// save remembers a.
func (r *readings) save(ctx context.Context, a allowance) {
	r.last.Store(a.Account, a)
	if r.store == nil {
		return
	}
	if err := r.store.SaveReading(ctx, r.owner, pool.Reading(a)); err != nil {
		slog.WarnContext(ctx, "cannot persist quota reading")
	}
}

// cached returns the last reading of the account ref.
func (r *readings) cached(ref string) (allowance, bool) {
	a, ok := r.last.Load(ref)
	if !ok {
		return allowance{}, false
	}
	return a.(allowance), true
}

// restoreReadings applies the readings saved before the last restart, before
// the server is shared.
func (s *Server) restoreReadings(ctx context.Context) error {
	saved, err := s.readings.store.LastReadings(ctx, s.readings.owner)
	if err != nil {
		return err
	}
	for _, reading := range saved {
		a := allowance(reading)
		s.readings.last.Store(a.Account, a)
		for _, sub := range s.pool.accounts {
			if sub.report.Account == a.Account {
				s.applyReport(sub, a, nil)
			}
		}
	}
	return nil
}

// Refresh reads the quota of every mounted account. It reports false,
// reading nothing, while another refresh runs.
func (s *Server) Refresh(ctx context.Context) bool {
	if !s.refreshing.TryLock() {
		return false
	}
	defer s.refreshing.Unlock()
	s.mu.RLock()
	accounts := s.pool.accounts
	s.mu.RUnlock()
	// Each read can start Node and a vendor CLI. Bound the number of
	// simultaneous processes and keep an individual failure local to its account.
	_ = (conc.Parallel{Limit: 4}).ForEach(ctx, accounts, func(ctx context.Context, sub *subscription) error {
		a, err := sub.worker.read(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.mu.Lock()
		mounted := slices.Contains(s.pool.accounts, sub)
		if mounted {
			s.applyReport(sub, a, err)
			a = sub.report
		}
		s.mu.Unlock()
		if mounted && err == nil {
			s.readings.save(ctx, a)
		}
		return nil
	})
	return true
}

// applyReport records a reading of sub's account, or the error that
// stopped it, and applies it to the routes the account serves. It runs
// under mu.
func (s *Server) applyReport(sub *subscription, a allowance, err error) {
	if err != nil {
		a = sub.report
		a.Error = err.Error()
	}
	a.Account = sub.report.Account
	sub.report = a
	for id, model := range sub.targets {
		q := a.quota(id, model)
		// An unavailable reader should never put a known depleted window
		// back in rotation before its advertised reset.
		if a.Error != "" {
			q.Error = ""
			if spent, until := q.Exhausted(time.Now()); !spent || until.IsZero() {
				q.Error = a.Error
			}
		}
		s.gw.ApplyQuotas(q)
	}
}
