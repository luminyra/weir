package weir

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// proxyLease is the lease of the instance that checks the pool proxies.
const proxyLease = "proxy-check"

// lease is a lease one instance at a time holds.
type lease interface {
	claim(ctx context.Context, ttl time.Duration) (bool, error)
	release(ctx context.Context) error
}

// checkProxies tests the pool proxies each interval while this instance
// holds the proxy lease, renewed for three intervals, until ctx ends,
// then lets the lease go. A proxy that fails twice in a row is down, and
// its providers take no requests in any instance until a test succeeds.
func (a *runtime) checkProxies(ctx context.Context, interval time.Duration, l lease) error {
	held := false
	defer func() {
		if held {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := l.release(ctx); err != nil {
				a.logger.WarnContext(ctx, "cannot release the proxy check lease", slog.Any("error", err))
			}
		}
	}()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			held = a.checkProxiesOnce(ctx, interval, l, held)
		}
	}
}

// checkProxiesOnce claims the lease and, holding it, tests every pool
// proxy, in a trace of its own.
func (a *runtime) checkProxiesOnce(ctx context.Context, interval time.Duration, l lease, held bool) bool {
	ctx, span := a.tracer.Start(ctx, "proxy.check", trace.WithNewRoot())
	defer span.End()
	ok, err := l.claim(ctx, 3*interval)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot claim the proxy check lease", slog.Any("error", err))
		ok = false
	}
	if ok != held {
		a.logger.InfoContext(ctx, "proxy check lease changed", slog.Bool("held", ok))
	}
	span.SetAttributes(attribute.Bool("weir.lease_held", ok))
	if !ok {
		return false
	}
	moved, err := a.services.Providers.CheckProxies(ctx)
	span.SetAttributes(attribute.Int("weir.proxies_moved", moved))
	if moved > 0 {
		a.logger.InfoContext(ctx, "pool proxies went down or came back", slog.Int("proxies", moved))
	}
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		a.logger.WarnContext(ctx, "proxy check incomplete", slog.Any("error", err))
	}
	return true
}
