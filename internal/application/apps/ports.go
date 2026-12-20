package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// Reader reads applications. *persistence.Store implements it.
type Reader interface {
	// Application returns an application by ID or name.
	Application(ctx context.Context, ref string) (app.Application, error)
	Applications(ctx context.Context, limit int, after string) ([]app.Application, string, error)
}

// Repository keeps applications. *persistence.Store implements it.
type Repository interface {
	Reader
	// WriteApplication writes a "create", "update" or "delete" of a,
	// refusing an update or delete of a revision other than the one
	// stored, with a new workspace revision, which it sets on a, and a
	// notification. It joins the transaction ctx carries.
	WriteApplication(ctx context.Context, action string, a *app.Application) error
}

// KeyRepository keeps keys. *persistence.Store implements it.
type KeyRepository interface {
	Application(ctx context.Context, ref string) (app.Application, error)
	Member(ctx context.Context, id uuid.UUID) (access.Member, error)
	Key(ctx context.Context, id string) (access.Key, error)
	// ApplicationKeys lists keys newest first, of a member and an
	// application when they are not nil.
	ApplicationKeys(ctx context.Context, member, application *uuid.UUID, q page.Query) (page.Page[access.Key], error)
	// WriteKey writes a "create", "update" or "delete" of the key id,
	// locking the stored key and applying apply to it first, when apply
	// is not nil, with a new workspace revision, which it returns. It
	// joins the transaction ctx carries.
	WriteKey(ctx context.Context, action, id string, apply func(context.Context, *access.Key) error) (access.Key, int64, error)
}

// Directory resolves members and projects by ID or name.
// *members.Service implements it.
type Directory interface {
	Member(ctx context.Context, ref string) (access.Member, error)
	Project(ctx context.Context, ref string) (access.Project, error)
	// ProjectByWard returns the project of a ward organization, or an
	// error matching domain.ErrNotFound.
	ProjectByWard(ctx context.Context, organizationID string) (access.Project, error)
}

// Changes commits changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
}

// KeyCache forgets a key, so that the next request reads it again.
// *gateway.Gateway implements it.
type KeyCache interface {
	ForgetKey(id string)
}
