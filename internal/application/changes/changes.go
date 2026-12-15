// Package changes records administrative changes and spreads them: each
// one is written to the audit log, the other instances are told to reload
// and this one reloads at once.
package changes

import (
	"context"
	"log/slog"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

// Store writes the audit log and notifies the other instances.
// *persistence.Store implements it.
type Store interface {
	Audit(ctx context.Context, e audit.Entry) error
	Notify(ctx context.Context) error
}

// Service records and spreads changes.
type Service struct {
	Store Store
	// Reload applies the database configuration in this process; nil
	// leaves it to the notification.
	Reload func(context.Context) error
	Logger *slog.Logger
}

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// Record audits a change an actor made and spreads it. A failure is
// logged, not returned: the change itself is done.
func (s *Service) Record(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any) {
	if err := s.Store.Audit(ctx, audit.By(actor, action, resource, id, detail)); err != nil {
		s.logger().ErrorContext(ctx, "cannot write the audit log", slog.Any("error", err))
	}
	if err := s.Spread(ctx); err != nil {
		s.logger().ErrorContext(ctx, "reload after a change failed", slog.Any("error", err))
	}
}

// Spread tells the other instances to reload and reloads this one,
// returning the reload's error. A failed notification is only logged:
// the others catch up on their next refresh.
func (s *Service) Spread(ctx context.Context) error {
	if err := s.Store.Notify(ctx); err != nil {
		s.logger().WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	if s.Reload == nil {
		return nil
	}
	return s.Reload(ctx)
}
