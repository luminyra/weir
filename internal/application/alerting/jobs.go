package alerting

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Watch raises the alerts nobody asks for: budgets past a threshold, keys
// about to expire, and quotas running low.
type Watch struct {
	Repo   Repository
	Sender *Sender
	// Tracker reads spending; nil when budgets are off.
	Tracker Tracker
	Names   Names
	// Levels are the budget thresholds in percent, highest first.
	Levels []int
	// Location is the budget time zone; nil is UTC.
	Location *time.Location
	// KeyExpiryWarning is how long before a key expires it alerts; zero
	// never.
	KeyExpiryWarning time.Duration
	// QuotaThreshold is the percentage of a quota window that alerts;
	// zero never.
	QuotaThreshold int
	Logger         *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu      sync.Mutex
	checked map[string]time.Time // budget subjects by when their thresholds were last checked
}

func (w *Watch) now() time.Time {
	if w.Now == nil {
		return time.Now()
	}
	return w.Now()
}

func (w *Watch) logger() *slog.Logger {
	if w.Logger == nil {
		return slog.Default()
	}
	return w.Logger
}

// spendCheckInterval is how often one subject's thresholds are checked.
const spendCheckInterval = 10 * time.Second

// Spent checks the thresholds of the budgets a request was charged to,
// and alerts for the highest level each limit reached, once per period.
func (w *Watch) Spent(ctx context.Context, budgets []budget.Budget) {
	if !w.Sender.On() || w.Tracker == nil {
		return
	}
	now := w.now()
	for _, b := range budgets {
		// Team alerts never name or track individual end-user resources.
		if len(b.Limits) == 0 || spend.IsResource(b.Subject) || !w.due(b.Subject, now) {
			continue
		}
		for _, l := range b.Limits {
			if l.Max <= 0 {
				continue
			}
			s, err := w.Tracker.Spent(ctx, b.Subject, l.Window)
			if err != nil {
				w.logger().WarnContext(ctx, "cannot read spending", slog.String("subject", b.Subject), slog.Any("error", err))
				continue
			}
			pct := int(int64(s.Spent) * 100 / int64(l.Max))
			for _, level := range w.Levels {
				if pct >= level {
					w.Sender.Emit(ctx, alert.BudgetThresholdEvent(b.Subject, w.Names.SubjectName(b.Subject), l.Window.String(),
						period(l.Window, now, w.Location), level, s.Spent, l.Max))
					break
				}
			}
		}
	}
}

// due reports whether a subject's thresholds were not checked lately, and
// notes that they are now.
func (w *Watch) due(subject string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.checked == nil {
		w.checked = map[string]time.Time{}
	}
	if last, ok := w.checked[subject]; ok && now.Sub(last) < spendCheckInterval {
		return false
	}
	if len(w.checked) > 10000 {
		clear(w.checked)
	}
	w.checked[subject] = now
	return true
}

// period names the window period now falls in: the day, week or month in
// the budget time zone, or for a rolling window the stretch of its length,
// so that a threshold alerts once per period.
func period(w budget.Window, now time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	switch w {
	case budget.Day:
		return t.Format("2006-01-02")
	case budget.Week:
		y, wk := t.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, wk)
	case budget.Month:
		return t.Format("2006-01")
	}
	if d := w.Duration(); d > 0 {
		return now.Truncate(d).UTC().Format(time.RFC3339)
	}
	return ""
}

// KeysExpiring alerts for the keys that expire within the warning.
func (w *Watch) KeysExpiring(ctx context.Context) {
	if !w.Sender.On() || w.KeyExpiryWarning <= 0 {
		return
	}
	now := w.now()
	keys, err := w.Repo.KeysExpiring(ctx, now, now.Add(w.KeyExpiryWarning))
	if err != nil {
		w.logger().WarnContext(ctx, "cannot list expiring keys", slog.Any("error", err))
		return
	}
	for _, k := range keys {
		w.Sender.Emit(ctx, alert.KeyExpiringEvent(k.ID, k.Name, w.Names.MemberName(k.MemberID), *k.ExpiresAt))
	}
}

// QuotaRead alerts when a read finds a window used past the quota
// threshold, once per window and renewal, or a balance below the
// source's or the admin's low balance, at most once a day.
func (w *Watch) QuotaRead(ctx context.Context, src upstream.QuotaSource, _, cur upstream.Quota) {
	if !w.Sender.On() || !cur.Known() {
		return
	}
	if pct := w.QuotaThreshold; pct > 0 {
		for _, win := range cur.Windows {
			if win.Limit > 0 && win.Share()*100 >= float64(pct) {
				w.Sender.Emit(ctx, alert.QuotaLowEvent(cur.Provider, cur.Credential, win.Name, int(win.Share()*100), win.Used, win.Limit, win.Unit, win.ResetsAt))
			}
		}
	}
	low := src.LowBalance
	if cur.LowBalance != nil {
		low = *cur.LowBalance
	}
	if low > 0 && cur.Balance != nil && *cur.Balance < low {
		w.Sender.Emit(ctx, alert.BalanceLowEvent(cur.Provider, cur.Credential, *cur.Balance, low, cur.Currency, cur.Estimated,
			cur.ReadAt.UTC().Format(time.DateOnly)))
	}
}

// OutOfCredit alerts that a vendor wants a credential's account paid for
// before it serves a model, at most once a day.
func (w *Watch) OutOfCredit(ctx context.Context, provider, credential, model, reason string) {
	if !w.Sender.On() {
		return
	}
	w.Sender.Emit(ctx, alert.CredentialOutOfCreditEvent(provider, credential, model, reason, w.now().UTC().Format(time.DateOnly)))
}

// SpendCapped alerts that a credential reached its spend cap, once per
// renewal of its window.
func (w *Watch) SpendCapped(ctx context.Context, provider, credential string, spent, limit toll.Amount, window string, until time.Time) {
	if !w.Sender.On() {
		return
	}
	w.Sender.Emit(ctx, alert.CredentialSpendCappedEvent(provider, credential, window, spent, limit, until))
}
