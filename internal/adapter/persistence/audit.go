package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain/audit"
)

type auditPO struct {
	ID            uuid.UUID                 `db:"id,pk"`
	CreatedAt     time.Time                 `db:"created_at"`
	ActorKeyID    string                    `db:"actor_key_id"`
	ActorMemberID *uuid.UUID                `db:"actor_member_id"`
	Action        string                    `db:"action"`
	Resource      string                    `db:"resource"`
	ResourceID    string                    `db:"resource_id"`
	Detail        cask.JSON[map[string]any] `db:"detail"`
}

// Audit records an entry.
func (s *Store) Audit(ctx context.Context, e audit.Entry) error {
	detail := e.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	po := auditPO{ID: uuid.NewV7(), CreatedAt: s.stamp(), ActorKeyID: e.ActorKeyID, ActorMemberID: e.ActorMemberID,
		Action: e.Action, Resource: e.Resource, ResourceID: e.ResourceID, Detail: cask.JSON[map[string]any]{V: detail}}
	return s.audit.Insert(ctx, &po)
}

func (po auditPO) domain() audit.Entry {
	return audit.Entry{ID: po.ID, CreatedAt: po.CreatedAt, ActorKeyID: po.ActorKeyID, ActorMemberID: po.ActorMemberID,
		Action: po.Action, Resource: po.Resource, ResourceID: po.ResourceID, Detail: po.Detail.V}
}
