package access

import (
	"slices"
)

// Identity is who an identity provider says a caller is: a user of one of
// the ward apps weir accepts access tokens of. It is not stored; the member
// it maps to is.
type Identity struct {
	// Issuer is the identity provider's URL, AppID the app the token was
	// given to, and UserID the user's ID there.
	Issuer string `json:"issuer"`
	AppID  string `json:"app_id"`
	UserID string `json:"user_id"`
	// Email and Name describe the user, empty when unknown.
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	// Roles are the user's roles in the app.
	Roles []string `json:"roles,omitempty"`
	// OrganizationID names the organization the session speaks for, and
	// OrganizationRoles the user's roles in it; both empty outside one.
	OrganizationID    string   `json:"organization_id,omitempty"`
	OrganizationRoles []string `json:"organization_roles,omitempty"`
	// OwnerID is the user who owns a machine; empty for a user, and for a
	// machine of the app's backend.
	OwnerID string `json:"-"`
}

// HasRole reports whether the identity holds one of roles in its app.
func (id Identity) HasRole(roles ...string) bool {
	return slices.ContainsFunc(id.Roles, func(r string) bool { return slices.Contains(roles, r) })
}

// ExternalUser is what an identity provider tells of a user that changed
// or was deleted, so that the member it maps to follows.
type ExternalUser struct {
	AppID, UserID string
	Email, Name   string
	// Disabled is set when the user may no longer sign in.
	Disabled bool
	// Deleted is set when the user is gone for good.
	Deleted bool
}
