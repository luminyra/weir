// Package identity signs ward's users in as weir members and keeps the
// members current with what ward tells of its users. weir stores a member
// per ward user, created on the user's first call, so that keys, budgets
// and usage have someone to belong to; ward stays the source of who the
// user is and what they may do.
package identity

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

// ErrForbidden reports a user that weir does not let in: one without a
// member role, or whose member is disabled.
var ErrForbidden = errors.New("not allowed to use weir")

// Repository keeps the members of ward's users.
type Repository interface {
	// MemberByWard returns the member of a ward user, or an error matching
	// domain.ErrNotFound.
	MemberByWard(ctx context.Context, appID, userID string) (access.Member, error)
	// CreateMember adds a member; a name in use is domain.ErrConflict.
	CreateMember(ctx context.Context, m *access.Member) error
	UpdateMember(ctx context.Context, m *access.Member) error
	// DisableMember turns a member off and revokes their keys at t, in one
	// transaction with the audit entry, and returns the keys it revoked.
	DisableMember(ctx context.Context, id uuid.UUID, t time.Time, e audit.Entry) ([]string, error)
}

// Tokens verifies ward access tokens. The ward adapter's *Verifier
// implements it.
type Tokens interface {
	// Verify returns who a token is of. Its errors match
	// seal.ErrUnauthenticated for a token ward did not issue, or one
	// expired or for another app.
	Verify(ctx context.Context, token string) (access.Identity, error)
}

// Service signs users in and follows ward's user events.
type Service struct {
	Repository Repository
	Tokens     Tokens
	// AdminRoles are the ward roles of weir's admins. MemberRoles, when
	// set, are those a user needs at all.
	AdminRoles, MemberRoles []string
	// AdminOnlyApps are the ward apps from which only admins are let in,
	// whatever the other roles say.
	AdminOnlyApps []string
	// UsageRoles are those that read the usage of their own application.
	// Alone they make no member.
	UsageRoles []string
	// KeysRevoked is told of the keys a disabled member lost, so that
	// caches drop them at once; nil skips it.
	KeysRevoked func(ctx context.Context, ids []string)
	Logger      *slog.Logger
	Now         func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// Role is the weir role of an identity: admin with one of AdminRoles,
// member with one of MemberRoles or when none are required, else
// ErrForbidden. An app of AdminOnlyApps has no members but admins.
func (s *Service) Role(id access.Identity) (access.Role, error) {
	switch {
	case id.HasRole(s.AdminRoles...):
		return access.RoleAdmin, nil
	case s.adminOnly(id):
		return "", fmt.Errorf("%w: the user has none of the roles %v", ErrForbidden, s.AdminRoles)
	case len(s.MemberRoles) == 0 || id.HasRole(s.MemberRoles...):
		return access.RoleMember, nil
	}
	return "", fmt.Errorf("%w: the user has none of the roles %v", ErrForbidden, s.MemberRoles)
}

func (s *Service) adminOnly(id access.Identity) bool {
	return slices.Contains(s.AdminOnlyApps, id.AppID)
}

// ErrUnauthenticated reports a token that is not a valid ward access
// token.
var ErrUnauthenticated = seal.ErrUnauthenticated

// Authenticate signs in the user of a ward access token, and returns them
// as a principal whose key stands in for the token: it has the member's
// admin right, no application and no model. One that only reads usage is
// no member. Its errors match ErrUnauthenticated,
// ErrForbidden or inference.ErrUnavailable.
func (s *Service) Authenticate(ctx context.Context, token string) (*inference.Principal, error) {
	id, err := s.Tokens.Verify(ctx, token)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("%w: %w", inference.ErrUnavailable, err)
	}
	reads := id.HasRole(s.UsageRoles...)
	if reads && !id.HasRole(s.AdminRoles...) && !id.HasRole(s.MemberRoles...) && !s.adminOnly(id) {
		return s.usageReader(ctx, id)
	}
	m, err := s.SignIn(ctx, id)
	switch {
	case errors.Is(err, ErrForbidden):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("%w: %w", inference.ErrUnavailable, err)
	}
	key := &access.Key{MemberID: m.ID, Admin: m.Role == access.RoleAdmin, DenyAll: true}
	return &inference.Principal{Member: m, Key: key, Ward: &id, ReadsUsage: reads}, nil
}

// usageReader is the principal of an identity that only reads usage. A
// member of its user that is disabled refuses it all the same.
func (s *Service) usageReader(ctx context.Context, id access.Identity) (*inference.Principal, error) {
	m, err := s.Repository.MemberByWard(ctx, id.AppID, id.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("%w: %w", inference.ErrUnavailable, err)
	case m.Disabled:
		return nil, fmt.Errorf("%w: the member is disabled", ErrForbidden)
	}
	return &inference.Principal{Key: &access.Key{DenyAll: true}, Ward: &id, ReadsUsage: true}, nil
}

// SignIn returns the member of a verified identity: the one weir keeps for
// the user, created on first use, with its name, email and role as the
// identity says. A disabled member is ErrForbidden.
func (s *Service) SignIn(ctx context.Context, id access.Identity) (access.Member, error) {
	role, err := s.Role(id)
	if err != nil {
		if s.adminOnly(id) {
			err = cmp.Or(s.demote(ctx, id), err)
		}
		return access.Member{}, err
	}
	m, err := s.Repository.MemberByWard(ctx, id.AppID, id.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return s.create(ctx, id, role)
	case err != nil:
		return access.Member{}, err
	case m.Disabled:
		return access.Member{}, fmt.Errorf("%w: the member is disabled", ErrForbidden)
	}
	if m.Role == role && m.Email == id.Email {
		return m, nil
	}
	m.Role, m.Email, m.UpdatedAt = role, id.Email, s.now()
	if err := s.Repository.UpdateMember(ctx, &m); err != nil {
		return access.Member{}, err
	}
	return m, nil
}

// demote takes the admin right from the member of a user who is no longer
// let in, if weir keeps one: their admin keys would keep it otherwise.
func (s *Service) demote(ctx context.Context, id access.Identity) error {
	m, err := s.Repository.MemberByWard(ctx, id.AppID, id.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil
	case err != nil:
		return err
	case m.Role != access.RoleAdmin:
		return nil
	}
	m.Role, m.UpdatedAt = access.RoleMember, s.now()
	return s.Repository.UpdateMember(ctx, &m)
}

// create adds the member of a user's first call. Member names are unique,
// so a name in use gets the start of the user's ID.
func (s *Service) create(ctx context.Context, id access.Identity, role access.Role) (access.Member, error) {
	now := s.now()
	m := access.Member{ID: uuid.NewV7(), Name: id.Name, Email: id.Email, Role: role, WardAppID: id.AppID, WardUserID: id.UserID, CreatedAt: now, UpdatedAt: now}
	if err := m.Validate(); err != nil {
		m.Name = "ward-" + id.UserID
	}
	err := s.Repository.CreateMember(ctx, &m)
	if errors.Is(err, domain.ErrConflict) {
		// Another member has the name, or another replica created this
		// one just now.
		if existing, err := s.Repository.MemberByWard(ctx, id.AppID, id.UserID); err == nil {
			return existing, nil
		}
		m.Name = fmt.Sprintf("%s-%.8s", m.Name, id.UserID)
		err = s.Repository.CreateMember(ctx, &m)
	}
	if err != nil {
		return access.Member{}, err
	}
	s.logger().InfoContext(ctx, "ward user signed in for the first time", slog.String("member", m.Name), slog.String("ward_user", id.UserID), slog.String("role", string(role)))
	return m, nil
}

// UserChanged follows an event of ward's: a user that ward disabled or
// deleted has their member disabled and keys revoked; an admin turns the
// member back on. Otherwise the member's email follows. Users weir has no
// member of are ignored.
func (s *Service) UserChanged(ctx context.Context, u access.ExternalUser) error {
	m, err := s.Repository.MemberByWard(ctx, u.AppID, u.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !u.Disabled && !u.Deleted {
		if u.Email == "" || u.Email == m.Email {
			return nil
		}
		m.Email, m.UpdatedAt = u.Email, s.now()
		return s.Repository.UpdateMember(ctx, &m)
	}
	if m.Disabled {
		return nil
	}
	why := "disabled"
	if u.Deleted {
		why = "deleted"
	}
	entry := audit.Entry{Action: "disable", Resource: "member", ResourceID: m.ID.String(), Detail: map[string]any{"name": m.Name, "reason": "ward user " + why, "ward_user_id": u.UserID}}
	revoked, err := s.Repository.DisableMember(ctx, m.ID, s.now(), entry)
	if err != nil {
		return err
	}
	if s.KeysRevoked != nil && len(revoked) > 0 {
		s.KeysRevoked(ctx, revoked)
	}
	s.logger().InfoContext(ctx, "member disabled: ward user "+why, slog.String("member", m.Name), slog.Int("keys_revoked", len(revoked)))
	return nil
}
