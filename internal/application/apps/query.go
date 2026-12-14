// Package apps implements application management independently of transport.
package apps

import (
	"context"

	"github.com/luminyra/weir/internal/domain/app"
)

type Reader interface {
	Application(context.Context, string) (app.Application, error)
	Applications(context.Context, int, string) ([]app.Application, string, error)
}

type Queries struct{ Reader Reader }

func (q Queries) Get(ctx context.Context, ref string) (app.Application, error) {
	return q.Reader.Application(ctx, ref)
}
func (q Queries) List(ctx context.Context, limit int, after string) ([]app.Application, string, error) {
	return q.Reader.Applications(ctx, limit, after)
}
