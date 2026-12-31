// Package ward connects weir to ward, the identity provider that signs its
// members in when configured: it verifies ward access tokens, checks the
// ward apps that applications link to, and receives the events that keep
// members current, by webhook or over NATS.
package ward

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/luminyra/seal"
	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// ErrUnavailable reports that ward could not be asked: its keys could not
// be fetched, or it did not answer.
var ErrUnavailable = errors.New("ward unavailable")

// ErrUnauthenticated reports a token ward did not issue, or one that is
// expired or meant for another app.
var ErrUnauthenticated = seal.ErrUnauthenticated

// Verifier checks the access tokens of the ward apps that weir accepts,
// with ward's public keys and without calling ward.
type Verifier struct {
	issuer string
	v      *wardsdk.Verifier
}

// NewVerifier returns a verifier of the access tokens that cfg's issuer
// gives to cfg's apps.
func NewVerifier(cfg wardsdk.VerifierConfig) (*Verifier, error) {
	v, err := wardsdk.NewVerifier(cfg)
	if err != nil {
		return nil, err
	}
	return &Verifier{issuer: strings.TrimSuffix(cfg.Issuer, "/"), v: v}, nil
}

// Issuer is the ward that the verifier trusts.
func (v *Verifier) Issuer() string { return v.issuer }

// Verify returns who a token is of. Its errors match ErrUnauthenticated,
// or ErrUnavailable when ward's keys could not be had.
func (v *Verifier) Verify(ctx context.Context, token string) (access.Identity, error) {
	id, err := v.v.Verify(ctx, token)
	switch {
	case errors.Is(err, seal.ErrKeysUnavailable):
		return access.Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	case errors.Is(err, ErrUnauthenticated):
		return access.Identity{}, err
	case err != nil:
		return access.Identity{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	return identityOf(v.issuer, id), nil
}

func identityOf(issuer string, id wardsdk.Identity) access.Identity {
	name := id.Username
	if name == "" {
		name = id.Email
	}
	if name == "" {
		name = id.UserID
	}
	return access.Identity{
		Issuer: issuer, AppID: id.AppID, UserID: id.UserID, Email: id.Email, Name: name,
		Roles: slices.Clone(id.Roles), OrganizationID: id.OrganizationID, OrganizationRoles: slices.Clone(id.OrganizationRoles),
		OwnerID: id.OwnerID,
	}
}

// Directory asks ward about its apps with their secret keys.
type Directory struct {
	issuer string
	client *wardsdk.Client
	keys   map[string]string // by app
	apps   *apps.Directory
}

// Connect returns a directory of the ward at issuer, reached at cfg.Address
// over a connection with opts. http is where the same ward serves HTTP, and
// says what the keys of cfg are.
func Connect(issuer string, cfg wardsdk.ClientConfig, opts rpc.ClientOptions, http *apps.Directory) (*Directory, error) {
	c, err := wardsdk.Connect(cfg, opts)
	if err != nil {
		return nil, err
	}
	return &Directory{issuer: strings.TrimSuffix(issuer, "/"), client: c, keys: cfg.SecretKeys, apps: http}, nil
}

// Close closes the connection to ward.
func (d *Directory) Close() error { return d.client.Close() }

// ErrUnknownApp reports a ward app that weir cannot vouch for: one of
// another ward, one whose secret key weir lacks, or one ward refuses.
// It matches domain.ErrInvalid.
var ErrUnknownApp = fmt.Errorf("%w: unknown ward app", domain.ErrInvalid)

// VerifyApp checks that appID is an app of the ward at issuer and that the key
// weir has for it is, by ward's own word, that app's, and only reads. With the
// key of another app weir would look its users up in the wrong place.
func (d *Directory) VerifyApp(ctx context.Context, issuer, appID string) error {
	if strings.TrimSuffix(issuer, "/") != d.issuer {
		return fmt.Errorf("%w: weir trusts the ward at %s, not %s", ErrUnknownApp, d.issuer, issuer)
	}
	key := d.keys[appID]
	if key == "" {
		return fmt.Errorf("%w: add the app's secret key to ward.secret_keys", ErrUnknownApp)
	}
	switch ok, err := d.apps.CheckReader(ctx, appID, key); {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	case !ok:
		return fmt.Errorf("%w: ward does not take the key in ward.secret_keys as one of this app's that only read", ErrUnknownApp)
	}
	return nil
}

// ConfirmKey is VerifyApp for an app of the ward that weir trusts.
func (d *Directory) ConfirmKey(ctx context.Context, appID string) error {
	return d.VerifyApp(ctx, d.issuer, appID)
}

// UserState returns what ward says of a user or a machine of the app appID. A
// machine is no better than its owner, without whom ward gives it no token. Only
// ward's own answer counts: any other is an error matching ErrUnavailable, or
// ErrUnknownApp when weir has no key of the app that ward takes.
func (d *Directory) UserState(ctx context.Context, appID, userID string) (access.WardState, error) {
	st, err := d.standing(ctx, appID, userID, false)
	return st.State, err
}

// Standing is UserState with the roles that they have in the app.
func (d *Directory) Standing(ctx context.Context, appID, userID string) (access.WardStanding, error) {
	return d.standing(ctx, appID, userID, true)
}

func (d *Directory) standing(ctx context.Context, appID, userID string, roles bool) (access.WardStanding, error) {
	app, err := d.client.App(appID)
	if err != nil {
		return access.WardStanding{}, fmt.Errorf("%w: add the app's secret key to ward.secret_keys", ErrUnknownApp)
	}
	var m *machinev1.Machine
	if event.IsMachine(userID) {
		m, err = app.Machines.GetMachine(ctx, &machinev1.GetMachineRequest{MachineId: userID})
		if err != nil || m.GetDisabled() || m.GetOwnerUserId() == "" {
			state, err := stateOf(m.GetDisabled(), err)
			return access.WardStanding{State: state, Roles: m.GetRoles()}, err
		}
		userID = m.GetOwnerUserId()
	}
	u, err := app.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: userID})
	state, err := stateOf(u.GetDisabled(), err)
	switch {
	case err != nil || state != access.WardActive:
		return access.WardStanding{State: state}, err
	case m != nil:
		return access.WardStanding{State: state, Roles: m.GetRoles(), OwnerID: userID}, nil
	case !roles:
		return access.WardStanding{State: state}, nil
	}
	a, err := app.Access.GetAccess(ctx, &accessv1.GetAccessRequest{UserId: userID})
	state, err = stateOf(false, err)
	return access.WardStanding{State: state, Roles: a.GetRoles()}, err
}

// stateOf reads ward's answer about a user or a machine.
func stateOf(disabled bool, err error) (access.WardState, error) {
	switch code := status.Code(err); {
	case code == codes.OK && disabled:
		return access.WardDisabled, nil
	case code == codes.OK:
		return access.WardActive, nil
	case code == codes.NotFound:
		return access.WardGone, nil
	case code == codes.Unauthenticated, code == codes.PermissionDenied:
		return access.WardGone, fmt.Errorf("%w: ward refused the app's secret key: %s", ErrUnknownApp, status.Convert(err).Message())
	}
	return access.WardGone, fmt.Errorf("%w: %w", ErrUnavailable, err)
}
