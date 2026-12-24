package gateway

import (
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// throttle lets a message about the same thing through once a minute.
type throttle struct {
	mu   sync.Mutex
	told map[string]time.Time
}

func (l *throttle) due(about string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if last, ok := l.told[about]; ok && now.Sub(last) < time.Minute {
		return false
	}
	if l.told == nil || len(l.told) >= 1000 { // clients may name targets directly
		l.told = map[string]time.Time{}
	}
	l.told[about] = now
	return true
}

// priced keeps the targets with a full price, when the application charges
// for its usage: what has none would be free to its users. It answers the
// client when none is left.
func (x *exchange) priced() bool {
	if !x.call.Durable(x.g.o.Ledger) {
		return true
	}
	var needs string
	x.cands = slices.DeleteFunc(x.cands, func(c inference.Candidate) bool {
		price, found, _ := x.g.router.Price(c.Target.Model, c.Up.Preset, x.start)
		ways := inference.WaysOf(x.route.Kind)
		if x.narrow != nil && x.narrow(c) {
			_, ways = inference.NarrowWays(x.route.Kind)
		}
		if ways.Covered(price, found) {
			return false
		}
		needs = ways.String()
		if x.g.refused.due(c.TargetID(), time.Now()) {
			x.g.o.Logger.WarnContext(x.r.Context(), "a charging application cannot use a model without a full price; set its price first",
				slog.String("application", x.call.Caller.Application.Name), slog.String("model", x.model),
				slog.String("provider", c.Up.Name), slog.String("upstream_model", c.Target.Model), slog.String("needs", needs))
		}
		return true
	})
	if len(x.cands) > 0 {
		return true
	}
	rec := x.call.Record
	rec.ErrorKind = "unpriced"
	rec.Status = x.g.fail(x.w, x.dialect, translate.KindPermission, http.StatusForbidden,
		"this application charges for its usage, and model "+strconvQuote(x.model)+" has no full price for this request, which takes a price for "+
			needs+"; an admin must price the model first", 0)
	return false
}
