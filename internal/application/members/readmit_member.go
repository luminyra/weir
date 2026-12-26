package members

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// Wards asks ward about a user or a machine. The ward adapter's *Directory
// implements it.
type Wards interface {
	// UserState fails when ward did not say: a state is ward's own word.
	UserState(ctx context.Context, appID, userID string) (access.WardState, error)
}

// ErrWardSilent reports that ward did not say whether it has a user and lets
// them in. Nothing was changed.
var ErrWardSilent = errors.New("ward did not say whether it has this account and lets it in; nothing was changed")

// errWardSpoke reports that ward told of a deletion or of a disabled user since
// it was asked.
var errWardSpoke = domain.Violation("ward told of a change of this account meanwhile; nothing was changed; try again")

// ReadmitMember forgets that ward deleted the user of a member, and turns the
// member on. Their keys stay revoked.
type ReadmitMember struct {
	changes.Actor
	ID uuid.UUID
	// Deleted is the record of the deletion that is forgotten, as it was before
	// ward was asked. When ward told since that it deleted or disabled the user,
	// the record is another one, and stands.
	Deleted time.Time
}

// Validate has nothing to check: Service.ReadmitMember fills the command.
func (ReadmitMember) Validate() error { return nil }

type readmitMember struct{ repo Repository }

func (h readmitMember) Handle(ctx context.Context, c ReadmitMember) (access.Member, error) {
	m, err := h.repo.Member(ctx, c.ID)
	if err != nil {
		return m, err
	}
	// Before the member, as whatever else ward's word changes.
	if err := h.repo.ForgetWardDeletion(ctx, m.WardAppID, m.WardUserID, c.Deleted); errors.Is(err, domain.ErrNotFound) {
		return m, errWardSpoke
	} else if err != nil {
		return m, err
	}
	if m, err = h.repo.LockMember(ctx, c.ID); err != nil {
		return m, err
	}
	m.Disabled = false
	if err := h.repo.UpdateMember(ctx, &m); err != nil {
		return m, err
	}
	changes.Raise(ctx, c.By, "readmit", "member", m.ID.String(), map[string]any{"name": m.Name, "ward_user_id": m.WardUserID, "deleted_at": c.Deleted.UTC().Format(time.RFC3339)})
	return m, nil
}

// ReadmitMember lets the user of the member ref names sign in again whom weir
// takes for deleted at ward, and turns the member on, once ward says that it has
// the user and has not disabled them. It is for a deletion that was none, such as
// one that weir user delete found while ward ran on old data. Turning a member on
// alone does not forget the deletion. It fails with ErrWardSilent when ward does
// not say.
//
// ward may disable or delete the user while it answers, or just after. It tells of
// that by an event, which comes to one of two moments: before the deletion is
// forgotten, and then it changed the record, so that this one is not found; or
// after, and then it turns the member off as it does any other. Asking ward once
// more after the write would leave the member on in between, and for good if weir
// ended there.
func (s *Service) ReadmitMember(ctx context.Context, actor access.Actor, ref string) (access.Member, error) {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		m, err := s.readmit(ctx, actor, ref)
		// ward is asked again, to say which it is.
		if attempt == attempts || !errors.Is(err, errWardSpoke) {
			return m, err
		}
	}
}

func (s *Service) readmit(ctx context.Context, actor access.Actor, ref string) (access.Member, error) {
	m, err := s.Member(ctx, ref)
	if err != nil {
		return m, err
	}
	// Before ward is asked: what it tells from here on is not overlooked.
	at, err := s.Repo.WardDeletion(ctx, m.WardAppID, m.WardUserID)
	if errors.Is(err, domain.ErrNotFound) {
		return m, domain.Violation("weir does not take this member's user for deleted at ward; to turn the member on, set disabled to false")
	}
	if err != nil {
		return m, err
	}
	if s.Wards == nil {
		return m, domain.Violation("weir cannot ask ward about this account: set ward.address and ward.secret_keys")
	}
	// Outside the transaction, which would hold its locks for as long.
	asking, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch state, err := s.Wards.UserState(asking, m.WardAppID, m.WardUserID); {
	case errors.Is(err, domain.ErrInvalid):
		return m, err
	case err != nil:
		return m, fmt.Errorf("%w: %w", ErrWardSilent, err)
	case state == access.WardDisabled:
		return m, domain.Violation("ward has disabled this account: enable it there first; nothing was changed")
	case state != access.WardActive:
		return m, domain.Violation("ward does not have this account: it was deleted, and stays out; nothing was changed")
	}
	return s.commands().readmitMember.Handle(ctx, ReadmitMember{By: actor, ID: m.ID, Deleted: at})
}

// WardDeleted returns those of ids whose users weir takes for deleted at ward.
func (s *Service) WardDeleted(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := s.Repo.WardDeleted(ctx, ids)
	out := make(map[uuid.UUID]bool, len(list))
	for _, id := range list {
		out[id] = true
	}
	return out, err
}
