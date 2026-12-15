// Package audit holds the audit log: a record of each administrative
// change, who made it and what it touched.
package audit

import (
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
)

// Entry is one administrative change.
type Entry struct {
	ID            uuid.UUID      `json:"id"`
	CreatedAt     time.Time      `json:"created_at"`
	ActorKeyID    string         `json:"actor_key_id,omitempty"`
	ActorMemberID *uuid.UUID     `json:"actor_member_id,omitempty"`
	Action        string         `json:"action"`
	Resource      string         `json:"resource"`
	ResourceID    string         `json:"resource_id,omitempty"`
	Detail        map[string]any `json:"detail,omitempty"`
}

// By returns the entry of a change an actor made to a resource.
func By(actor access.Actor, action, resource, id string, detail map[string]any) Entry {
	member := actor.Member
	return Entry{ActorKeyID: actor.Key, ActorMemberID: &member, Action: action, Resource: resource, ResourceID: id, Detail: detail}
}
