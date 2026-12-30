package admin

import (
	"time"

	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
)

type Application struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Disabled         bool      `json:"disabled"`
	Allowed          []string  `json:"allowed"`
	AllowedProviders []string  `json:"allowed_providers"`
	MaxConcurrency   int       `json:"max_concurrency"`
	SafetyPolicy     *string   `json:"safety_policy,omitzero"`
	DurableUsage     bool      `json:"durable_usage"`
	WardIssuer       string    `json:"ward_issuer"`
	WardAppID        string    `json:"ward_app_id"`
	Revision         int64     `json:"revision"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ApplicationChange sets only the fields supplied. Empty slices revoke all grants.
type ApplicationChange struct {
	Name             *string          `json:"name,omitzero"`
	Disabled         *bool            `json:"disabled,omitzero"`
	Allowed          []string         `json:"allowed,omitzero"`
	AllowedProviders []string         `json:"allowed_providers,omitzero"`
	MaxConcurrency   *int             `json:"max_concurrency,omitzero"`
	SafetyPolicy     Nullable[string] `json:"safety_policy,omitzero"`
	DurableUsage     *bool            `json:"durable_usage,omitzero"`
	WardIssuer       *string          `json:"ward_issuer,omitzero"`
	WardAppID        *string          `json:"ward_app_id,omitzero"`
}

type Project struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	WardOrganizationID string    `json:"ward_organization_id"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type CreateProjectRequest struct {
	Name               string `json:"name,omitzero"`
	Description        string `json:"description,omitzero"`
	WardOrganizationID string `json:"ward_organization_id,omitzero"`
}

type ProjectPatch struct {
	Name               *string `json:"name,omitzero"`
	Description        *string `json:"description,omitzero"`
	WardOrganizationID *string `json:"ward_organization_id,omitzero"`
}

// Member includes the Ward deletion marker returned by GetMember and ListMembers.
type Member struct {
	weir.Member
	WardDeleted bool `json:"ward_deleted"`
}

type CreateMemberRequest struct {
	Name           string `json:"name,omitzero"`
	Email          string `json:"email,omitzero"`
	Avatar         string `json:"avatar,omitzero"`
	Role           string `json:"role,omitzero"`
	Disabled       bool   `json:"disabled,omitzero"`
	MaxConcurrency int    `json:"max_concurrency,omitzero"`
}

type MemberPatch struct {
	Name           *string `json:"name,omitzero"`
	Email          *string `json:"email,omitzero"`
	Avatar         *string `json:"avatar,omitzero"`
	Role           *string `json:"role,omitzero"`
	Disabled       *bool   `json:"disabled,omitzero"`
	MaxConcurrency *int    `json:"max_concurrency,omitzero"`
}

type CreateKeyRequest struct {
	Application    string     `json:"application,omitzero"`
	Member         string     `json:"member,omitzero"`
	Name           string     `json:"name,omitzero"`
	Project        string     `json:"project,omitzero"`
	Admin          bool       `json:"admin,omitzero"`
	EndUsers       bool       `json:"end_users,omitzero"`
	Allowed        []string   `json:"allowed,omitzero"`
	RPM            int        `json:"rpm,omitzero"`
	TPM            int        `json:"tpm,omitzero"`
	MaxConcurrency int        `json:"max_concurrency,omitzero"`
	ExpiresAt      *time.Time `json:"expires_at,omitzero"`
	Disabled       bool       `json:"disabled,omitzero"`
}

// KeyPatch can clear Project or ExpiresAt with a pointer to an empty string.
type KeyPatch struct {
	Member         *string  `json:"member,omitzero"`
	Application    *string  `json:"application,omitzero"`
	Inherit        bool     `json:"inherit,omitzero"`
	Name           *string  `json:"name,omitzero"`
	Project        *string  `json:"project,omitzero"`
	Admin          *bool    `json:"admin,omitzero"`
	EndUsers       *bool    `json:"end_users,omitzero"`
	Allowed        []string `json:"allowed,omitzero"`
	RPM            *int     `json:"rpm,omitzero"`
	TPM            *int     `json:"tpm,omitzero"`
	MaxConcurrency *int     `json:"max_concurrency,omitzero"`
	ExpiresAt      *string  `json:"expires_at,omitzero"`
	Revoked        *bool    `json:"revoked,omitzero"`
	Disabled       *bool    `json:"disabled,omitzero"`
}

type Limit struct {
	Window string      `json:"window"`
	Max    toll.Amount `json:"max"`
}

type BudgetRequest struct {
	Limits []Limit `json:"limits"`
}

type KeyQuery struct {
	PageQuery
	Member, Application string
}
