package members

import (
	"context"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
)

// Repository keeps members and projects. *persistence.Store implements it.
type Repository interface {
	Member(ctx context.Context, id uuid.UUID) (access.Member, error)
	MemberByName(ctx context.Context, name string) (access.Member, error)
	MembersPage(ctx context.Context, q page.Query) (page.Page[access.Member], error)
	CreateMember(ctx context.Context, m *access.Member) error
	UpdateMember(ctx context.Context, m *access.Member) error
	DeleteMember(ctx context.Context, id uuid.UUID) error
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

// Changes records and spreads a change. *changes.Service implements it.
type Changes interface {
	Record(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any)
	Spread(ctx context.Context) error
}
