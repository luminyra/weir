package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// CallerSlots enforces the same admission limits across gateway replicas.
type CallerSlots interface {
	HoldCaller(context.Context, *inference.Principal) (context.Context, func(), string, error)
}

func (x *exchange) admitCaller() (func(), bool) {
	p, rec, g := x.call.Caller, x.call.Record, x.g
	if p.Application.MaxConcurrency == 0 && p.Member.MaxConcurrency == 0 && p.Key.MaxConcurrency == 0 {
		return func() {}, true
	}
	if slots := g.o.CallerSlots; slots != nil {
		ctx, release, full, err := slots.HoldCaller(x.r.Context(), p)
		switch {
		case err != nil:
			g.o.Logger.WarnContext(ctx, "cannot check caller concurrency", slog.Any("error", err))
		case release != nil:
			x.r = x.r.WithContext(ctx)
			return release, true
		default:
			rec.ErrorKind = full + "_concurrency"
			rec.Status = g.fail(x.w, x.dialect, translate.KindRateLimit, http.StatusTooManyRequests,
				"the "+full+" is at its concurrency limit", time.Second)
			return nil, false
		}
	}
	rec.ErrorKind = "caller_concurrency_unavailable"
	rec.Status = g.fail(x.w, x.dialect, translate.KindOverloaded, http.StatusServiceUnavailable,
		"caller capacity cannot be checked right now", time.Second)
	return nil, false
}
