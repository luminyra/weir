package weir

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/domain/alert"
)

// emit sends an alert, if alerts are on, and logs a failure.
func (a *app) emit(ctx context.Context, e alert.Event) {
	if a.alerts == nil {
		return
	}
	if err := a.alerts.Emit(ctx, e); err != nil {
		a.logger.WarnContext(ctx, "cannot queue an alert", slog.String("type", e.Type), slog.Any("error", err))
	}
}

// spendCheckInterval is how often one subject's thresholds are checked.
const spendCheckInterval = 10 * time.Second

// spent checks the thresholds of the budgets a request was charged to.
func (a *app) spent(ctx context.Context, budgets []budget.Budget) {
	now := time.Now()
	levels := a.cfg.Alerts.Levels()
	for _, b := range budgets {
		if len(b.Limits) == 0 || !a.due(b.Subject, now) {
			continue
		}
		for _, l := range b.Limits {
			if l.Max <= 0 {
				continue
			}
			s, err := a.tracker.Spent(ctx, b.Subject, l.Window)
			if err != nil {
				a.logger.WarnContext(ctx, "cannot read spending", slog.String("subject", b.Subject), slog.Any("error", err))
				continue
			}
			pct := int(int64(s.Spent) * 100 / int64(l.Max))
			for _, level := range levels {
				if pct >= level {
					a.emit(ctx, alert.BudgetThresholdEvent(b.Subject, a.subjectName(ctx, b.Subject), l.Window.String(),
						period(l.Window, now, a.loc), level, s.Spent, l.Max))
					break
				}
			}
		}
	}
}

// due reports whether a subject's thresholds were not checked lately, and
// notes that they are now.
func (a *app) due(subject string, now time.Time) bool {
	a.spendMu.Lock()
	defer a.spendMu.Unlock()
	if a.checked == nil {
		a.checked = map[string]time.Time{}
	}
	if last, ok := a.checked[subject]; ok && now.Sub(last) < spendCheckInterval {
		return false
	}
	if len(a.checked) > 10000 {
		clear(a.checked)
	}
	a.checked[subject] = now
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

// subjectName names a budget subject's member or project, if it is one.
func (a *app) subjectName(_ context.Context, subject string) string {
	return a.gw.State().SubjectName(subject)
}

// keysExpiring alerts for the keys that expire within the warning.
func (a *app) keysExpiring(ctx context.Context) {
	warn := a.cfg.Alerts.KeyExpiryWarning
	if a.alerts == nil || warn <= 0 {
		return
	}
	now := time.Now()
	keys, err := a.store.KeysExpiring(ctx, now, now.Add(warn))
	if err != nil {
		a.logger.WarnContext(ctx, "cannot list expiring keys", slog.Any("error", err))
		return
	}
	st := a.gw.State()
	for _, k := range keys {
		a.emit(ctx, alert.KeyExpiringEvent(k.ID, k.Name, st.MemberName(k.MemberID), *k.ExpiresAt))
	}
}
