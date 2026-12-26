package members

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
)

// Repository keeps members and projects. *persistence.Store implements it.
// Its writes join the transaction that ctx carries.
type Repository interface {
	Member(ctx context.Context, id uuid.UUID) (access.Member, error)
	MemberByName(ctx context.Context, name string) (access.Member, error)
	MembersPage(ctx context.Context, q page.Query) (page.Page[access.Member], error)
	CreateMember(ctx context.Context, m *access.Member) error
	// LockMember returns a member as it is now and holds off every other
	// change of it until the transaction ends. UpdateMember writes all of m,
	// which must come from it.
	LockMember(ctx context.Context, id uuid.UUID) (access.Member, error)
	UpdateMember(ctx context.Context, m *access.Member) error
	// UpdateProfile writes a member's name, email and picture without
	// ending their console sessions.
	UpdateProfile(ctx context.Context, m *access.Member) error
	DeleteMember(ctx context.Context, id uuid.UUID) error
	// WardDeletion returns when ward deleted a user, and domain.ErrNotFound for
	// one it did not. The time is another one each time that ward tells of the
	// user's deletion, or that it disabled them. ForgetWardDeletion forgets the
	// deletion of that time, and is domain.ErrNotFound when it is another by now
	// or there is none. WardDeleted
	// returns those members whose users ward deleted.
	WardDeletion(ctx context.Context, appID, userID string) (time.Time, error)
	ForgetWardDeletion(ctx context.Context, appID, userID string, at time.Time) error
	WardDeleted(ctx context.Context, members []uuid.UUID) ([]uuid.UUID, error)
	CountAdmins(ctx context.Context) (int64, error)

	Project(ctx context.Context, id uuid.UUID) (access.Project, error)
	ProjectByWard(ctx context.Context, organizationID string) (access.Project, error)
	Projects(ctx context.Context) ([]access.Project, error)
	ProjectsPage(ctx context.Context, q page.Query) (page.Page[access.Project], error)
	CreateProject(ctx context.Context, p *access.Project) error
	UpdateProject(ctx context.Context, p *access.Project) error
	DeleteProject(ctx context.Context, id uuid.UUID) error

	// CreateKey stores the first admin's key; Tx runs both writes in one
	// transaction.
	CreateKey(ctx context.Context, k *access.Key) error
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// KeyCache forgets the keys it holds, so that the next request reads them
// again. *gateway.Gateway implements it.
type KeyCache interface {
	ForgetKey(id string)
	ForgetKeys()
}

// Changes commits and spreads changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
	// Spread tells every instance to reload.
	Spread(ctx context.Context) error
}
