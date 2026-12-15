package weir

import (
	"context"
	"time"

	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// quotaLease is the lease of the instance that reads quotas.
const quotaLease = "quota"

// quotaRead alerts when a read finds a window used past
// alerts.quota_threshold, once per window and renewal, or a balance below
// the source's low_balance, at most once a day.
func (a *app) quotaRead(ctx context.Context, src upstream.QuotaSource, _, cur upstream.Quota) {
	if a.alerts == nil || !cur.Known() {
		return
	}
	if pct := a.cfg.Alerts.QuotaThreshold; pct > 0 {
		for _, w := range cur.Windows {
			if w.Limit > 0 && w.Share()*100 >= float64(pct) {
				a.emit(ctx, alert.QuotaLowEvent(cur.Provider, cur.Credential, w.Name, int(w.Share()*100), w.Used, w.Limit, w.Unit, w.ResetsAt))
			}
		}
	}
	if src.LowBalance > 0 && cur.Balance != nil && *cur.Balance < src.LowBalance {
		a.emit(ctx, alert.BalanceLowEvent(cur.Provider, cur.Credential, *cur.Balance, src.LowBalance, cur.Currency,
			cur.ReadAt.UTC().Format(time.DateOnly)))
	}
}
