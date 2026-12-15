package alerting

import (
	"context"

	"github.com/luminyra/weir/internal/domain/alert"
)

// Notifier queues alerts and tests alert endpoints. *alerts.Notifier
// implements it.
type Notifier interface {
	Emit(ctx context.Context, e alert.Event) error
	SendTest(ctx context.Context, ep alert.Endpoint) error
}
