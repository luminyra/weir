// Package access holds who may use weir: members with their roles,
// projects that group spending, and the API keys members call with.
package access

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/spend"
)

// ErrDeleted reports a user or machine that ward deleted.
var ErrDeleted = errors.New("ward deleted the user")

// Role is a member's role.
type Role string

// The roles.
const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Member is a person or service that uses the gateway.
type Member struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email,omitempty"`
	// Avatar is the member's picture as a data: URL, or empty.
	Avatar         string `json:"avatar,omitempty"`
	Role           Role   `json:"role"`
	Disabled       bool   `json:"disabled,omitempty"`
	MaxConcurrency int    `json:"max_concurrency,omitempty"`
	// WardAppID and WardUserID name the ward user the member stands for,
	// empty for a member weir keeps alone.
	WardAppID  string `json:"ward_app_id,omitempty"`
	WardUserID string `json:"ward_user_id,omitempty"`
	// WardOwnerID is the ward user who owns the machine that the member stands
	// for; empty for a user, and for a machine of the app's backend.
	WardOwnerID string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// WardState is what ward says of a user or a machine.
type WardState int

const (
	// WardGone is one that ward does not have.
	WardGone WardState = iota
	// WardDisabled is one that ward has and has disabled, or a machine whose
	// owner it has.
	WardDisabled
	// WardActive is one that ward has and lets in.
	WardActive
)

// WardStanding is what ward says of a user or a machine, and of their roles in
// the app.
type WardStanding struct {
	State WardState
	// Roles and OwnerID, of a machine, are known of one that is active.
	Roles   []string
	OwnerID string
}

// MachinePrefix starts the ward ID of every machine, and of no user.
const MachinePrefix = "machine_"

// Linked reports whether the member stands for a ward user.
func (m *Member) Linked() bool { return m.WardUserID != "" }

// Validate checks the member's fields.
func (m *Member) Validate() error {
	if err := domain.ValidateName("name", m.Name); err != nil {
		return err
	}
	if err := domain.ValidateConcurrency(m.MaxConcurrency); err != nil {
		return err
	}
	if err := ValidateAvatar(m.Avatar); err != nil {
		return err
	}
	if m.Role != RoleAdmin && m.Role != RoleMember {
		return domain.Invalid("role", `must be "admin" or "member"`)
	}
	if (m.WardAppID == "") != (m.WardUserID == "") {
		return domain.Invalid("ward_user_id", "set or clear both ward fields")
	}
	return nil
}

// MaxAvatar is the longest avatar, in bytes of its data: URL.
const MaxAvatar = 96 << 10

// ValidateAvatar checks a member's picture: empty, or a PNG, JPEG or WebP
// image as a base64 data: URL of at most [MaxAvatar] bytes. Pictures are
// shown in <img> elements, so no other kind (such as SVG) is taken.
func ValidateAvatar(s string) error {
	if s == "" {
		return nil
	}
	if len(s) > MaxAvatar {
		return domain.Invalid("avatar", "must be at most 96 KiB")
	}
	for _, kind := range []string{"png", "jpeg", "webp"} {
		if data, ok := strings.CutPrefix(s, "data:image/"+kind+";base64,"); ok {
			if _, err := base64.StdEncoding.DecodeString(data); err != nil {
				return domain.Invalid("avatar", "is not valid base64")
			}
			return nil
		}
	}
	return domain.Invalid("avatar", "must be a PNG, JPEG or WebP data: URL")
}

// Project groups spending, such as a team or a product.
type Project struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	// WardOrganizationID is the ward organization the project stands for:
	// the keys its members make for themselves while acting for the
	// organization go to the project.
	WardOrganizationID string    `json:"ward_organization_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Validate checks the project's fields.
func (p *Project) Validate() error { return domain.ValidateName("name", p.Name) }

// Key is an API key of a member. Only its hash is stored.
type Key struct {
	ApplicationID uuid.UUID `json:"application_id"`
	DenyAll       bool      `json:"deny_all,omitempty"`
	// Disabled turns the key off until it is enabled again: it is refused
	// like a revoked key, but keeps its settings.
	Disabled bool `json:"disabled,omitempty"`
	// ID is the key's public identifier, the part of the key between its
	// prefix and its secret.
	ID        string     `json:"id"`
	Hash      [32]byte   `json:"-"`
	Name      string     `json:"name,omitempty"`
	MemberID  uuid.UUID  `json:"member_id"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	// Admin lets the key use the admin API.
	Admin bool `json:"admin,omitempty"`
	// EndUsers makes the key the application's own: it may name the end
	// user each request is for, and read what the application's end users
	// used. Other keys are a member's, who speaks for nobody else.
	EndUsers bool `json:"end_users,omitempty"`
	// Allowed lists the routes the key may use, as names or patterns with
	// *; empty inherits the application unless DenyAll is set.
	Allowed []string `json:"allowed,omitempty"`
	// RPM caps the requests per minute; zero uses the gateway's default.
	RPM int `json:"rpm,omitempty"`
	// TPM caps the tokens per minute: uncached input, cache writes and
	// output; zero uses the gateway's default.
	TPM            int        `json:"tpm,omitempty"`
	MaxConcurrency int        `json:"max_concurrency,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Validate checks the key's fields.
func (k *Key) Validate() error {
	for _, p := range k.Allowed {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return domain.Invalid("allowed", fmt.Sprintf("%q is not a valid pattern", p))
		}
	}
	if err := domain.ValidateConcurrency(k.MaxConcurrency); err != nil {
		return err
	}
	if k.RPM < 0 {
		return domain.Invalid("rpm", "must not be negative")
	}
	if k.TPM < 0 {
		return domain.Invalid("tpm", "must not be negative")
	}
	return nil
}

// Allows reports whether the key may use the route or model name.
func (k *Key) Allows(name string) bool {
	if k.DenyAll {
		return false
	}
	if len(k.Allowed) == 0 {
		return true
	}
	name = strings.ToLower(name)
	for _, p := range k.Allowed {
		if ok, _ := path.Match(strings.ToLower(p), name); ok {
			return true
		}
	}
	return false
}

// Usable reports whether the key works at t: it is neither disabled,
// revoked nor expired.
func (k *Key) Usable(t time.Time) bool {
	return !k.Disabled && k.RevokedAt == nil && (k.ExpiresAt == nil || t.Before(*k.ExpiresAt))
}

// Subjects returns each spending scope of a key once.
func (k *Key) Subjects() []string {
	subjects := []string{spend.Subject(spend.SubjectKey, k.ID), spend.Subject(spend.SubjectMember, k.MemberID.String())}
	if k.ApplicationID != (uuid.UUID{}) {
		subjects = append(subjects, spend.Subject(spend.SubjectApplication, k.ApplicationID.String()))
	}
	if k.ProjectID != nil {
		subjects = append(subjects, spend.Subject(spend.SubjectProject, k.ProjectID.String()))
	}

	return subjects
}

// Actor is who performs a change: a member, through a key when there is
// one, within an application.
type Actor struct {
	// Member is the member's ID and Name their name, which messages such
	// as "disabled by" show.
	Member uuid.UUID
	Name   string
	// Key is the ID of the key the member called with; empty when the
	// change comes from elsewhere.
	Key string
	// Application is the application of the key.
	Application uuid.UUID
	// Admin is true when the actor acts as an admin.
	Admin bool
}
