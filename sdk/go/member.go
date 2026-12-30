package weir

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/toll"
)

const mePath = "/weir/v1/me"

// MemberClient handles one member's self-service operations.
type MemberClient struct{ c *Client }

// NewMember takes a user's ward access token or personal weir key.
// Creating personal keys requires a ward session.
func NewMember(cfg ClientConfig) (*MemberClient, error) {
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	return &MemberClient{c}, nil
}

// Member is the caller's profile in weir.
type Member struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Email          string    `json:"email"`
	Avatar         string    `json:"avatar"`
	Role           string    `json:"role"`
	Disabled       bool      `json:"disabled"`
	MaxConcurrency int       `json:"max_concurrency"`
	WardAppID      string    `json:"ward_app_id"`
	WardUserID     string    `json:"ward_user_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// WardIdentity describes the user's ward session.
type WardIdentity struct {
	Issuer            string   `json:"issuer"`
	AppID             string   `json:"app_id"`
	UserID            string   `json:"user_id"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
	Roles             []string `json:"roles"`
	OrganizationID    string   `json:"organization_id"`
	OrganizationRoles []string `json:"organization_roles"`
}

// Application is the application of a key-authenticated request.
type Application struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Identity contains either Ward or both Key and Application.
type Identity struct {
	Member      Member        `json:"member"`
	Ward        *WardIdentity `json:"ward"`
	Key         *Key          `json:"key"`
	Application *Application  `json:"application"`
}

// Me returns the profile and the identity that authenticated the request.
func (m *MemberClient) Me(ctx context.Context) (Identity, error) {
	var out Identity
	if err := m.c.json(ctx, http.MethodGet, mePath, nil, &out); err != nil {
		return Identity{}, err
	}
	if out.Member.ID == "" || (out.Ward == nil && (out.Key == nil || out.Application == nil)) {
		return Identity{}, fmt.Errorf("%w: incomplete identity", ErrUnexpected)
	}
	return out, nil
}

// ProfilePatch changes only the fields with non-nil pointers. An empty
// email or avatar clears it. Ward may manage the name and email.
type ProfilePatch struct {
	Name   *string `json:"name,omitzero"`
	Email  *string `json:"email,omitzero"`
	Avatar *string `json:"avatar,omitzero"`
}

// UpdateMe applies a profile patch once.
func (m *MemberClient) UpdateMe(ctx context.Context, patch ProfilePatch) (Member, error) {
	var out Member
	if err := m.c.json(ctx, http.MethodPatch, mePath, patch, &out); err != nil {
		return Member{}, err
	}
	if out.ID == "" {
		return Member{}, fmt.Errorf("%w: missing member ID", ErrUnexpected)
	}
	return out, nil
}

// Key holds public metadata. ID is the public identifier used for revocation.
type Key struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ApplicationID  string     `json:"application_id"`
	MemberID       string     `json:"member_id"`
	ProjectID      string     `json:"project_id"`
	Admin          bool       `json:"admin"`
	EndUsers       bool       `json:"end_users"`
	DenyAll        bool       `json:"deny_all"`
	Disabled       bool       `json:"disabled"`
	Allowed        []string   `json:"allowed"`
	RPM            int        `json:"rpm"`
	TPM            int        `json:"tpm"`
	MaxConcurrency int        `json:"max_concurrency"`
	ExpiresAt      *time.Time `json:"expires_at"`
	RevokedAt      *time.Time `json:"revoked_at"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

// KeyPage contains key records and the cursor for the next page, if any.
type KeyPage struct {
	Keys []Key  `json:"keys"`
	Next string `json:"next"`
}

// ListKeys returns one page. Use zero and an empty cursor for defaults.
func (m *MemberClient) ListKeys(ctx context.Context, limit int, after string) (KeyPage, error) {
	v := url.Values{}
	if err := page(v, limit, after); err != nil {
		return KeyPage{}, err
	}
	var out KeyPage
	if err := m.c.json(ctx, http.MethodGet, withQuery(mePath+"/keys", v), nil, &out); err != nil {
		return KeyPage{}, err
	}
	if out.Keys == nil {
		return KeyPage{}, fmt.Errorf("%w: missing keys", ErrUnexpected)
	}
	return out, nil
}

// KeyOptions describes the models and rate defaults offered for a new key.
type KeyOptions struct {
	Models     []string `json:"models"`
	DefaultRPM int      `json:"default_rpm"`
	DefaultTPM int      `json:"default_tpm"`
}

// KeyOptions returns the options of the default application.
func (m *MemberClient) KeyOptions(ctx context.Context) (KeyOptions, error) {
	var out KeyOptions
	if err := m.c.json(ctx, http.MethodGet, mePath+"/key-options", nil, &out); err != nil {
		return KeyOptions{}, err
	}
	if out.Models == nil {
		return KeyOptions{}, fmt.Errorf("%w: missing models", ErrUnexpected)
	}
	return out, nil
}

// CreateKeyRequest describes a new personal key.
type CreateKeyRequest struct {
	Application string     `json:"application,omitzero"`
	Name        string     `json:"name,omitzero"`
	Project     string     `json:"project,omitzero"`
	Allowed     []string   `json:"allowed,omitzero"`
	RPM         int        `json:"rpm,omitzero"`
	TPM         int        `json:"tpm,omitzero"`
	ExpiresAt   *time.Time `json:"expires_at,omitzero"`
}

// IssuedKey contains a one-time plaintext key. Do not log it.
type IssuedKey struct {
	Key    string `json:"key"`
	Record Key    `json:"record"`
}

// CreateKey issues a personal key once. If the reply is lost, list and
// revoke the unwanted key before issuing another.
func (m *MemberClient) CreateKey(ctx context.Context, req CreateKeyRequest) (IssuedKey, error) {
	var out IssuedKey
	if err := m.c.json(ctx, http.MethodPost, mePath+"/keys", req, &out); err != nil {
		return IssuedKey{}, err
	}
	if out.Key == "" || out.Record.ID == "" {
		return IssuedKey{}, fmt.Errorf("%w: incomplete key issuance", ErrUnexpected)
	}
	return out, nil
}

// RevokeKey revokes one of the caller's keys, given its public ID.
func (m *MemberClient) RevokeKey(ctx context.Context, id string) (Key, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return Key{}, fmt.Errorf("%w: invalid key ID", ErrArgument)
	}
	var out Key
	if err := m.c.json(ctx, http.MethodDelete, mePath+"/keys/"+url.PathEscape(id), nil, &out); err != nil {
		return Key{}, err
	}
	if out.ID != id {
		return Key{}, fmt.Errorf("%w: different key ID", ErrUnexpected)
	}
	return out, nil
}

// Budget lists the spending limits of a subject.
type Budget struct {
	Subject   string        `json:"subject"`
	Name      string        `json:"name"`
	Limits    []BudgetLimit `json:"limits"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// BudgetLimit covers one calendar or rolling window. Spent and Reserved
// are nil when budgets are unenforced.
type BudgetLimit struct {
	Window   string       `json:"window"`
	Max      toll.Amount  `json:"max"`
	Spent    *toll.Amount `json:"spent"`
	Reserved *toll.Amount `json:"reserved"`
}

// Budgets returns the limits applying to this caller.
func (m *MemberClient) Budgets(ctx context.Context) ([]Budget, error) {
	var out struct {
		Budgets []Budget `json:"budgets"`
	}
	if err := m.c.json(ctx, http.MethodGet, mePath+"/budgets", nil, &out); err != nil {
		return nil, err
	}
	if out.Budgets == nil {
		return nil, fmt.Errorf("%w: missing budgets", ErrUnexpected)
	}
	return out.Budgets, nil
}
