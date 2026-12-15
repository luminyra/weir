// Package apps implements application management independently of transport.
package apps

import (
	"context"

	"github.com/luminyra/weir/internal/domain/app"
)

// Queries reads applications.
type Queries struct{ Reader Reader }

// Get returns an application by ID or name.
func (q Queries) Get(ctx context.Context, ref string) (app.Application, error) {
	return q.Reader.Application(ctx, ref)
}

// List lists applications by name.
func (q Queries) List(ctx context.Context, limit int, after string) ([]app.Application, string, error) {
	return q.Reader.Applications(ctx, limit, after)
}
