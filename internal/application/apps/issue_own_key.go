package apps

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// IssueOwnKey makes a key for Member themselves, acting for the ward
// organization Organization when it is not empty. The key is never an
// admin key nor an application's own. A member who is not an admin gets at most the configured
// rates, only the default application and, by default and at most, the
// project that stands for the organization.
type IssueOwnKey struct {
	changes.Actor
	Member       access.Member
	Organization string
	Issue
}

// ErrNoSelfService reports a member who may not make keys for themselves.
var ErrNoSelfService = fmt.Errorf("%w: the member's ward app is not one of ward.self_service_apps", domain.ErrInvalid)

// MayIssueOwn reports whether m makes keys for themselves: an admin, or a member
// from one of SelfServiceApps. weir pays for what the keys use.
func (c *Keys) MayIssueOwn(m access.Member) bool {
	return m.Role == access.RoleAdmin || m.WardAppID != "" && slices.Contains(c.SelfServiceApps, m.WardAppID)
}

type issueOwnKey struct{ c *Keys }

func (h issueOwnKey) Handle(ctx context.Context, in IssueOwnKey) (Issued, error) {
	c, m, issue := h.c, in.Member, in.Issue
	issue.Member, issue.Admin, issue.EndUsers = m.ID.String(), false, false
	if !c.MayIssueOwn(m) {
		return Issued{}, ErrNoSelfService
	}
	if m.Role != access.RoleAdmin {
		if issue.RPM < 0 || issue.RPM > c.DefaultRPM {
			return Issued{}, domain.Invalid("rpm", "must not exceed the configured default")
		}
		if issue.TPM < 0 || (c.DefaultTPM > 0 && issue.TPM > c.DefaultTPM) {
			return Issued{}, domain.Invalid("tpm", "must not exceed the configured default")
		}
		if issue.Application != "" {
			a, err := c.Repository.Application(ctx, issue.Application)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return Issued{}, err
			}
			if err != nil || a.ID != app.DefaultID {
				return Issued{}, domain.Invalid("application", "only the default application is available for self-service")
			}
			issue.Application = "" // use the immutable ID even if the name was reassigned
		}
	}
	var linked *access.Project
	if in.Organization != "" {
		p, err := c.Directory.ProjectByWard(ctx, in.Organization)
		switch {
		case err == nil:
			linked = &p
		case !errors.Is(err, domain.ErrNotFound):
			return Issued{}, err
		}
	}
	switch {
	case issue.Project == "" && linked != nil:
		issue.Project = linked.ID.String()
	case issue.Project != "" && m.Role != access.RoleAdmin:
		p, err := c.Directory.Project(ctx, issue.Project)
		if err != nil || linked == nil || p.ID != linked.ID {
			return Issued{}, domain.Invalid("project", "you may use only the project of the ward organization you act for")
		}
	}
	return c.issue(ctx, in.By, issue)
}
