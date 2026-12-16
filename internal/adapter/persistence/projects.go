package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain/access"
)

type projectPO struct {
	ID                 uuid.UUID `db:"id,pk"`
	Name               string    `db:"name"`
	Description        string    `db:"description"`
	WardOrganizationID string    `db:"ward_organization_id"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

func (po projectPO) domain() access.Project {
	return access.Project{ID: po.ID, Name: po.Name, Description: po.Description, WardOrganizationID: po.WardOrganizationID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

// ProjectByWard returns the project of a ward organization.
func (s *Store) ProjectByWard(ctx context.Context, organizationID string) (access.Project, error) {
	po, err := s.db.Get[projectPO](ctx, "SELECT * FROM projects WHERE ward_organization_id = @org AND ward_organization_id <> ''", cask.Args{"org": organizationID})
	return po.domain(), mapErr(err)
}

// Projects lists the projects by name.
func (s *Store) Projects(ctx context.Context) ([]access.Project, error) {
	rows, err := s.db.List[projectPO](ctx, "SELECT * FROM projects ORDER BY lower(name)")
	return mapRows(rows, projectPO.domain), err
}

// Project returns a project by ID.
func (s *Store) Project(ctx context.Context, id uuid.UUID) (access.Project, error) {
	po, err := s.projects.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateProject inserts p, setting its ID and times.
func (s *Store) CreateProject(ctx context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	po := projectPO{ID: p.ID, Name: p.Name, Description: p.Description, WardOrganizationID: p.WardOrganizationID, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
	return mapErr(s.projects.Insert(ctx, &po))
}

// UpdateProject writes p.
func (s *Store) UpdateProject(ctx context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = s.stamp()
	po := projectPO{ID: p.ID, Name: p.Name, Description: p.Description, WardOrganizationID: p.WardOrganizationID, UpdatedAt: p.UpdatedAt}
	return mapErr(s.projects.Update(ctx, &po, &po.Name, &po.Description, &po.WardOrganizationID, &po.UpdatedAt))
}

// DeleteProject deletes a project; its keys lose their project.
func (s *Store) DeleteProject(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.projects.Delete(ctx, id))
}
