package apps

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

// IssueKey makes a key for the member Issue names, which only an admin
// may do. Its secret is in the result, to be shown once.
type IssueKey struct {
	changes.Actor
	Issue
}

// Validate checks that the issue names a member.
func (c IssueKey) Validate() error {
	if c.Member == "" {
		return domain.Violation("member is required")
	}
	return nil
}

type issueKey struct{ c *Keys }

func (h issueKey) Handle(ctx context.Context, in IssueKey) (Issued, error) {
	return h.c.issue(ctx, in.By, in.Issue)
}
