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
	// WardMember returns the member of a ward user, or an error matching
	// domain.ErrNotFound, or access.ErrDeleted for a user ward deleted.
	WardMember(ctx context.Context, appID, userID string) (access.Member, error)
	// CreateWardMember adds the member of a ward user, or returns the one
	// that another call made meanwhile, with false. A name in use is
	// domain.ErrConflict, and a user ward deleted access.ErrDeleted.
	CreateWardMember(ctx context.Context, m access.Member) (access.Member, bool, error)
	// SetSignIn, SetWardEmail and DemoteWardUser write what they name and
	// nothing else, so that they undo no change made meanwhile. SetSignIn is
	// domain.ErrNotFound for a member that is disabled or gone.
	SetSignIn(ctx context.Context, id uuid.UUID, role access.Role, email string) error
	SetWardEmail(ctx context.Context, appID, userID, email string) error
	DemoteWardUser(ctx context.Context, appID, userID string) error
	// EndWardUser turns the member of a ward user off and revokes all their
	// keys, in one transaction with the audit entry, and with deleted
	// remembers that ward deleted the user. It returns the member, without
	// an ID when there was nothing to end, and the keys it revoked.
	EndWardUser(ctx context.Context, appID, userID string, deleted bool, entry func(access.Member) audit.Entry) (access.Member, []string, error)
	// EndWardApp turns off the applications linked to a ward app, but for the
	// default one, each with the audit entry that entry makes of its ID and
	// name, and with deleted remembers that ward deleted the app: none of its
	// users gets a member any more. It returns the names of the applications.
	EndWardApp(ctx context.Context, appID string, deleted bool, entry func(id uuid.UUID, name string) audit.Entry) ([]string, error)
	// WardUsers returns the ward users and machines of an app who have a member
	// that is not turned off, or that has keys which are not revoked.
	WardUsers(ctx context.Context, appID string) ([]string, error)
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
	// Apps are the ward apps whose users weir lets in. Of those that ward
	// deletes from others nothing is kept. Empty means every app.
	Apps []string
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
	m, err := s.Repository.WardMember(ctx, id.AppID, id.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
	case errors.Is(err, access.ErrDeleted):
		return nil, errDeleted
	case err != nil:
		return nil, fmt.Errorf("%w: %w", inference.ErrUnavailable, err)
	case m.Disabled:
		return nil, errDisabled
	}
	return &inference.Principal{Key: &access.Key{DenyAll: true}, Ward: &id, ReadsUsage: true}, nil
}

// SignIn returns the member of a verified identity: the one weir keeps for
// the user, created on first use, with its name, email and role as the
// identity says. A disabled member is ErrForbidden, and so is a user that ward
// deleted, whose token may outlive them.
func (s *Service) SignIn(ctx context.Context, id access.Identity) (access.Member, error) {
	role, err := s.Role(id)
	if err != nil {
		if s.adminOnly(id) {
			err = cmp.Or(s.demote(ctx, id), err)
		}
		return access.Member{}, err
	}
	m, err := s.Repository.WardMember(ctx, id.AppID, id.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		if m, err = s.create(ctx, id, role); err != nil {
			return access.Member{}, err
		}
	case errors.Is(err, access.ErrDeleted):
		return access.Member{}, errDeleted
	case err != nil:
		return access.Member{}, err
	}
	if m.Disabled {
		return access.Member{}, errDisabled
	}
	if m.Role == role && m.Email == id.Email {
		return m, nil
	}
	if err := s.Repository.SetSignIn(ctx, m.ID, role, id.Email); !errors.Is(err, domain.ErrNotFound) {
		m.Role, m.Email = role, id.Email
		return m, err
	}
	// It was turned off or deleted since it was read.
	switch _, err := s.Repository.WardMember(ctx, id.AppID, id.UserID); {
	case errors.Is(err, access.ErrDeleted):
		return access.Member{}, errDeleted
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return access.Member{}, err
	}
	return access.Member{}, errDisabled
}

var (
	errDisabled = fmt.Errorf("%w: the member is disabled", ErrForbidden)
	errDeleted  = fmt.Errorf("%w: ward deleted the user", ErrForbidden)
)

// demote takes the admin right from the member of a user who is no longer
// let in, if weir keeps one: their admin keys would keep it otherwise.
func (s *Service) demote(ctx context.Context, id access.Identity) error {
	return s.Repository.DemoteWardUser(ctx, id.AppID, id.UserID)
}

// create adds the member of a user's first call. Member names are unique,
// so a name in use gets the start of the user's ID.
func (s *Service) create(ctx context.Context, id access.Identity, role access.Role) (access.Member, error) {
	m := access.Member{Name: id.Name, Email: id.Email, Role: role, WardAppID: id.AppID, WardUserID: id.UserID}
	if err := m.Validate(); err != nil {
		m.Name = "ward-" + id.UserID
	}
	made, created, err := s.Repository.CreateWardMember(ctx, m)
	if errors.Is(err, domain.ErrConflict) { // another member has the name
		m.Name = fmt.Sprintf("%s-%.8s", m.Name, id.UserID)
		made, created, err = s.Repository.CreateWardMember(ctx, m)
	}
	switch {
	case errors.Is(err, access.ErrDeleted):
		return access.Member{}, errDeleted
	case err != nil:
		return access.Member{}, err
	case created:
		s.logger().InfoContext(ctx, "ward user signed in for the first time", slog.String("member", made.Name), slog.String("ward_user", id.UserID), slog.String("role", string(role)))
	}
	return made, nil
}

// UserChanged follows an event of ward's: a user that ward disabled or
// deleted has their member disabled and keys revoked. An admin turns the
// member back on; no later event does, whatever order they come in, and a
// deleted user signs in no more all the same. Otherwise the member's email
// follows. A deleted user without a member is remembered too, since their
// token would make one.
func (s *Service) UserChanged(ctx context.Context, u access.ExternalUser) error {
	if !u.Disabled && !u.Deleted {
		if u.Email == "" {
			return nil
		}
		return s.Repository.SetWardEmail(ctx, u.AppID, u.UserID, u.Email)
	}
	why := "disabled"
	if u.Deleted {
		why = "deleted"
	}
	remember := u.Deleted && (len(s.Apps) == 0 || slices.Contains(s.Apps, u.AppID))
	m, revoked, err := s.Repository.EndWardUser(ctx, u.AppID, u.UserID, remember, func(m access.Member) audit.Entry {
		return audit.Entry{Action: "disable", Resource: "member", ResourceID: m.ID.String(), Detail: map[string]any{"name": m.Name, "reason": "ward user " + why, "ward_user_id": u.UserID}}
	})
	if err != nil || m.ID == (uuid.UUID{}) {
		return err
	}
	if s.KeysRevoked != nil && len(revoked) > 0 {
		s.KeysRevoked(ctx, revoked)
	}
	s.logger().InfoContext(ctx, "member disabled: ward user "+why, slog.String("member", m.Name), slog.Int("keys_revoked", len(revoked)))
	return nil
}

// AppDeleted follows ward's deletion of an app: the applications linked to it are
// turned off, so that no key of theirs works, and so are the members of all of its
// users, with their keys, as UserChanged does one by one. What they used stays.
func (s *Service) AppDeleted(ctx context.Context, appID string) error {
	remember := len(s.Apps) == 0 || slices.Contains(s.Apps, appID)
	names, err := s.Repository.EndWardApp(ctx, appID, remember, func(id uuid.UUID, name string) audit.Entry {
		return audit.Entry{Action: "disable", Resource: "application", ResourceID: id.String(), Detail: map[string]any{"name": name, "reason": "ward app deleted", "ward_app_id": appID}}
	})
	if err != nil {
		return err
	}
	if len(names) > 0 {
		s.logger().InfoContext(ctx, "applications disabled: ward app deleted", slog.String("app", appID), slog.Any("applications", names))
	}
	users, err := s.Repository.WardUsers(ctx, appID)
	if err != nil {
		return err
	}
	for _, id := range users {
		if err := s.UserChanged(ctx, access.ExternalUser{AppID: appID, UserID: id, Deleted: true}); err != nil {
			return err
		}
	}
	return nil
}
