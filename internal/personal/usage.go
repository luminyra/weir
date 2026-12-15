package personal

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/conc"
	"github.com/luminyra/weir/internal/application/inference"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/pool"
	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/port/gateway"
)

type window = pool.Window
type allowance pool.Reading

const quotaReadTimeout = 25 * time.Second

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

func usage(ctx context.Context, refs []string, env cli.Env) error {
	if len(refs) == 0 {
		refs = []string{"codex", "claude"}
	}
	var failures []error
	for _, ref := range refs {
		p, err := account(env.Home, ref)
		if err != nil {
			return err
		}
		if err := p.checkProfile(); err != nil {
			return err
		}
		a, err := p.read(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		if a.Unsupported {
			fmt.Fprintln(env.Stdout, ref, "does not provide auth.usage")
			continue
		}
		fmt.Fprintln(env.Stdout, strings.TrimSpace(ref+" "+a.Plan))
		for _, w := range a.Windows {
			fmt.Fprintf(env.Stdout, "  %-16s %g%% used, %g%% left", strings.TrimSpace(w.Name+" "+w.Model), w.Used, w.Remaining)
			if w.ResetsAt != nil {
				fmt.Fprint(env.Stdout, ", resets ", w.ResetsAt.Local().Format(time.RFC3339))
			}
			fmt.Fprintln(env.Stdout)
		}
	}
	return errors.Join(failures...)
}

// One report per account feeds each of its models. A model-specific
// allowance must not turn off the other models in the subscription.
type subscription struct {
	worker  *plugin
	targets map[uuid.UUID]string
	report  allowance
}

func (a *allowance) quota(id uuid.UUID, model string) upstream.Quota {
	q := upstream.Quota{CredentialID: id, ReadAt: a.ReadAt, Error: a.Error}
	for _, w := range a.Windows {
		if w.Model == "" || strings.Contains(strings.ToLower(model), strings.ToLower(w.Model)) {
			q.Windows = append(q.Windows, w.QuotaWindow)
		}
	}
	return q
}

type server struct {
	bootstrapID string
	quotas      poolapp.Quotas
	reports     sync.Map
	*gateway.Gateway
	member     access.Member
	accounts   []*subscription
	refreshing sync.Mutex
	mu         sync.RWMutex
}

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

func (s *server) saveReading(ctx context.Context, a allowance) {
	s.reports.Store(a.Account, a)
	if s.quotas != nil {
		if err := s.quotas.SaveReading(ctx, s.member, pool.Reading(a)); err != nil {
			slog.WarnContext(ctx, "cannot persist quota reading")
		}
	}
}

func (s *server) refresh(ctx context.Context) bool {
	if !s.refreshing.TryLock() {
		return false
	}
	defer s.refreshing.Unlock()
	s.mu.RLock()
	accounts := s.accounts
	s.mu.RUnlock()
	// Each read can start Node and a vendor CLI. Bound the number of
	// simultaneous processes and keep an individual failure local to its account.
	_ = (conc.Parallel{Limit: 4}).ForEach(ctx, accounts, func(ctx context.Context, sub *subscription) error {
		a, err := sub.worker.read(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.mu.Lock()
		if slices.Contains(s.accounts, sub) {
			s.applyReport(sub, a, err)
			a = sub.report
		} else {
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		if err == nil {
			s.saveReading(ctx, a)
		}
		return nil
	})
	return true
}

// applyReport runs under mu before the corresponding state is published.
func (s *server) applyReport(sub *subscription, a allowance, err error) {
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
		s.ApplyQuotas(q)
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/quotas" {
		s.Gateway.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if p, err := s.Authenticate(r); err != nil || (s.bootstrapID != "" && p.Key.ID != s.bootstrapID) {
		http.Error(w, "invalid API key", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !s.refresh(r.Context()) {
			http.Error(w, "refresh already running", http.StatusConflict)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	data := make([]allowance, 0, len(s.accounts))
	for _, sub := range s.accounts {
		data = append(data, sub.report)
	}
	s.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, map[string]any{"data": data})
}
