package weir

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// checkProxies returns the job that, holding the proxy lease, renewed for
// three intervals, tests every pool proxy. A proxy that fails twice in a row
// is down, and its providers take no requests in any instance until a test
// succeeds.
func (a *runtime) checkProxies(interval time.Duration, claim func(context.Context, time.Duration) (bool, error)) func(context.Context) error {
	held := false // the scheduler runs a job once at a time
	return func(ctx context.Context) error {
		span := trace.SpanFromContext(ctx)
		ok, err := claim(ctx, 3*interval)
		if err != nil {
			a.logger.WarnContext(ctx, "cannot claim the proxy check lease", slog.Any("error", err))
			ok = false
		}
		if ok != held {
			a.logger.InfoContext(ctx, "proxy check lease changed", slog.Bool("held", ok))
		}
		held = ok
		span.SetAttributes(attribute.Bool("weir.lease_held", ok))
		if !ok {
			return nil
		}
		moved, err := a.services.Providers.CheckProxies(ctx)
		span.SetAttributes(attribute.Int("weir.proxies_moved", moved))
		if moved > 0 {
			a.logger.InfoContext(ctx, "pool proxies went down or came back", slog.Int("proxies", moved))
		}
		return err
	}
}
