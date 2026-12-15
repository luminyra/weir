// Package alerting runs weir's alerts: the alert endpoints, their tests,
// and the jobs that alert on budget thresholds, expiring keys and quotas.
// Other services queue their own alerts through a [Sender].
package alerting

import (
	"context"
	"log/slog"

	"github.com/luminyra/weir/internal/domain/alert"
)

// Sender queues alerts when alerts are on, and logs those it cannot
// queue. A nil Sender, or one without a notifier, sends nothing.
type Sender struct {
	Notifier Notifier
	Logger   *slog.Logger
}

// Emit queues an alert.
func (s *Sender) Emit(ctx context.Context, e alert.Event) {
	if !s.On() {
		return
	}
	if err := s.Notifier.Emit(ctx, e); err != nil {
		logger := s.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.WarnContext(ctx, "cannot queue an alert", slog.String("type", e.Type), slog.Any("error", err))
	}
}

// On reports whether alerts are on.
func (s *Sender) On() bool { return s != nil && s.Notifier != nil }
