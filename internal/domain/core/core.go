// Package core holds weir's domain types: the members, projects and keys
// that use the gateway, the providers and routes it forwards to, and the
// budgets that cap spending. The store persists them; the gateway reads them
// from an immutable [Snapshot].
package core

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
)

// Errors of the domain. The admin API maps them to HTTP statuses.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
	ErrInvalid  = errors.New("invalid")
)

// Invalid returns an error matching [ErrInvalid] that names a field.
func Invalid(field, msg string) error { return &FieldError{Field: field, Msg: msg} }

// FieldError reports an invalid field. It matches [ErrInvalid].
type FieldError struct{ Field, Msg string }

func (e *FieldError) Error() string        { return e.Field + ": " + e.Msg }
func (e *FieldError) Is(target error) bool { return target == ErrInvalid }

// Role is a member's role.
type Role string

// The roles.
const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Member is a person or service that uses the gateway.
type Member struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email,omitempty"`
	Role      Role      `json:"role"`
	Disabled  bool      `json:"disabled,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the member's fields.
func (m *Member) Validate() error {
	if err := ValidateName("name", m.Name); err != nil {
		return err
	}
	if m.Role != RoleAdmin && m.Role != RoleMember {
		return Invalid("role", `must be "admin" or "member"`)
	}
	return nil
}

// Project groups spending, such as a team or a product.
type Project struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Validate checks the project's fields.
func (p *Project) Validate() error { return ValidateName("name", p.Name) }

// Key is an API key of a member. Only its hash is stored.
type Key struct {
	ApplicationID uuid.UUID `json:"application_id"`
	DenyAll       bool      `json:"deny_all,omitempty"`
	// ID is the key's public identifier, the part of the key between its
	// prefix and its secret.
	ID        string     `json:"id"`
	Hash      [32]byte   `json:"-"`
	Name      string     `json:"name,omitempty"`
	MemberID  uuid.UUID  `json:"member_id"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	// Admin lets the key use the admin API.
	Admin bool `json:"admin,omitempty"`
	// Allowed lists the routes the key may use, as names or patterns with
	// *; empty inherits the application unless DenyAll is set.
	Allowed []string `json:"allowed,omitempty"`
	// RPM caps the requests per minute; zero uses the gateway's default.
	RPM        int        `json:"rpm,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Validate checks the key's fields.
func (k *Key) Validate() error {
	for _, p := range k.Allowed {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return Invalid("allowed", fmt.Sprintf("%q is not a valid pattern", p))
		}
	}
	if k.RPM < 0 {
		return Invalid("rpm", "must not be negative")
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

// Usable reports whether the key works at t.
func (k *Key) Usable(t time.Time) bool {
	return k.RevokedAt == nil && (k.ExpiresAt == nil || t.Before(*k.ExpiresAt))
}

// The dialects a provider endpoint can speak, by loom's dialect names.
const (
	DialectOpenAI    = "openai"
	DialectResponses = "responses"
	DialectAnthropic = "anthropic"
	DialectGemini    = "gemini"
)

// Dialects lists the dialects in a stable order.
var Dialects = []string{DialectOpenAI, DialectResponses, DialectAnthropic, DialectGemini}

// EndpointRerank names a provider's rerank endpoint, whose base URL takes
// /rerank in the body Cohere, Jina, Voyage and others share.
const EndpointRerank = "rerank"

// Who turned a provider off.
const (
	DisabledAuto  = "auto"
	DisabledAdmin = "admin"
)

// ProviderOptions are the options a provider may set.
var ProviderOptions = []string{"platform", "region", "project", "resource", "api_version"}

// The cloud platforms a provider can be on, beyond a plain API.
const (
	PlatformVertex  = "vertex"
	PlatformBedrock = "bedrock"
	PlatformAzure   = "azure"
)

// Platforms lists the cloud platforms.
var Platforms = []string{PlatformVertex, PlatformBedrock, PlatformAzure}

// Provider is an upstream account, such as an Anthropic API key or a
// company's Bedrock-compatible endpoint.
type Provider struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Preset names the built-in preset the provider starts from, such as
	// "anthropic" or "deepseek"; empty for a custom provider.
	Preset string `json:"preset,omitempty"`
	// Endpoints are the base URLs by dialect. They override the preset's.
	Endpoints map[string]string `json:"endpoints,omitempty"`
	// Credential is a secret, such as an API key, that the admin API takes
	// as the provider's only credential: on create it becomes the first
	// credential of the pool, labelled "default". It is never returned.
	Credential string `json:"credential,omitempty"`
	// Credentials are the provider's key pool, each sealed in the
	// database; the gateway picks one per request. Their secrets are
	// never returned by the admin API.
	Credentials []Credential `json:"credentials,omitempty"`
	// Headers are extra request headers, which must not hold secrets.
	Headers map[string]string `json:"headers,omitempty"`
	// Options configure a cloud platform: region, project and platform
	// for Vertex AI and Bedrock, resource and api_version for Azure
	// OpenAI. See ProviderOptions.
	Options map[string]string `json:"options,omitempty"`
	// Proxy is an HTTP proxy URL for this provider; empty uses the
	// environment's.
	Proxy          string `json:"proxy,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
	DisabledReason string `json:"disabled_reason,omitempty"`
	// DisabledBy says who turned the provider off: DisabledAuto when it
	// refused its credential, which the prober may undo, or
	// DisabledAdmin. The admin API sets it.
	DisabledBy string `json:"disabled_by,omitempty"`
	// NoProbe keeps the prober from testing the provider.
	NoProbe bool `json:"no_probe,omitzero"`
	// Quota says how to read what the credentials have left; nil uses
	// the preset's reader, if it has one.
	Quota     *QuotaSource `json:"quota,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// Validate checks the provider's own fields; the gateway checks it against
// the presets.
func (p *Provider) Validate() error {
	if err := ValidateName("name", p.Name); err != nil {
		return err
	}
	if strings.Contains(p.Name, "/") {
		return Invalid("name", "must not contain /")
	}
	for d, u := range p.Endpoints {
		if !slices.Contains(Dialects, d) && d != EndpointRerank {
			return Invalid("endpoints", fmt.Sprintf("unknown endpoint %q; endpoints are %s and %s", d, strings.Join(Dialects, ", "), EndpointRerank))
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return Invalid("endpoints."+d, "must be an http or https URL")
		}
	}
	for k, v := range p.Options {
		if !slices.Contains(ProviderOptions, k) {
			return Invalid("options", fmt.Sprintf("unknown option %q; options are %s", k, strings.Join(ProviderOptions, ", ")))
		}
		if strings.ContainsAny(v, "/?#{} \t") {
			return Invalid("options."+k, "must be a plain name")
		}
		if k == "platform" && !slices.Contains(Platforms, v) {
			return Invalid("options.platform", "must be one of "+strings.Join(Platforms, ", "))
		}
	}
	if p.Quota != nil {
		if err := p.Quota.Validate(); err != nil {
			return err
		}
	}
	for h := range p.Headers {
		switch strings.ToLower(h) {
		case "authorization", "x-api-key", "x-goog-api-key", "api-key":
			return Invalid("headers", "put secrets in credential, not in "+h)
		}
	}
	return nil
}

// Pool returns the provider's credentials. A provider that holds only
// Credential, as one does before it is stored, has one credential labelled
// "default" with the provider's ID.
func (p *Provider) Pool() []Credential {
	if len(p.Credentials) > 0 || p.Credential == "" {
		return p.Credentials
	}
	return []Credential{{ID: p.ID, ProviderID: p.ID, Label: DefaultCredential, Secret: p.Credential}}
}

// FirstSecret returns the secret of the provider's first enabled
// credential, or of its first one, such as for the project of a Vertex AI
// service account key.
func (p *Provider) FirstSecret() string {
	pool := p.Pool()
	for _, c := range pool {
		if !c.Disabled {
			return c.Secret
		}
	}
	if len(pool) > 0 {
		return pool[0].Secret
	}
	return ""
}

// DefaultCredential labels the credential a provider is created with.
const DefaultCredential = "default"

// Credential is one secret of a provider's key pool, such as one of
// several API keys of an account.
type Credential struct {
	ID         uuid.UUID `json:"id"`
	ProviderID uuid.UUID `json:"provider_id"`
	// Label names the credential within its provider, such as "team-a".
	Label string `json:"label"`
	// Secret is the API key or other secret. It is stored encrypted and
	// never returned by the admin API.
	Secret string `json:"secret,omitempty"`
	// Weight shares requests among the provider's credentials; zero
	// means 1.
	Weight         int    `json:"weight,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
	DisabledReason string `json:"disabled_reason,omitempty"`
	// DisabledBy is DisabledAuto when the upstream refused the secret,
	// which the prober may undo, or DisabledAdmin.
	DisabledBy string    `json:"disabled_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Validate checks the credential's fields.
func (c *Credential) Validate() error {
	if err := ValidateName("label", c.Label); err != nil {
		return err
	}
	if strings.ContainsAny(c.Label, "/|") {
		return Invalid("label", "must not contain / or |")
	}
	if c.Secret == "" {
		return Invalid("secret", "must not be empty")
	}
	if c.Weight < 0 {
		return Invalid("weight", "must not be negative")
	}
	return nil
}

// Strategy is how a route picks among its targets.
type Strategy string

// The strategies.
const (
	// StrategyPriority uses the targets with the highest priority that
	// can take the request, picking among them by weight.
	StrategyPriority Strategy = "priority"
	// StrategyWeighted picks among all targets by weight.
	StrategyWeighted Strategy = "weighted"
	// StrategyFastest picks the target, and the credential, that
	// answered fastest lately: the shortest time to the first token
	// plus a reply's generation at the measured output speed. Targets
	// not measured yet go first, and a small share of requests go to a
	// random target to measure it again.
	StrategyFastest Strategy = "fastest"
	// StrategyQuota picks, among the targets and credentials with
	// allowance left, the one whose allowance renews soonest, so that
	// less of it is lost at the reset. See Quota.Rank.
	StrategyQuota Strategy = "quota"
)

// The kinds of route, by the API that serves them.
const (
	// KindChat routes serve the chat, messages, responses and Gemini APIs.
	KindChat = "chat"
	// KindEmbedding routes serve POST /v1/embeddings.
	KindEmbedding = "embedding"
	// KindRerank routes serve POST /v1/rerank.
	KindRerank = "rerank"
)

// Route is a model name that clients ask for, served by one or more
// targets.
type Route struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	// Kind is the API the route serves: KindChat, the default,
	// KindEmbedding or KindRerank.
	Kind     string   `json:"kind"`
	Strategy Strategy `json:"strategy"`
	// Sticky keeps a client's requests on the same target while it can
	// take them, so that provider-side prompt caches keep hitting. It is
	// false when Stickiness is StickyOff.
	Sticky bool `json:"sticky"`
	// Stickiness says how a sticky route keeps a session: StickyAuto,
	// the default, StickySession or StickyOff. Empty takes it from
	// Sticky.
	Stickiness Stickiness `json:"stickiness"`
	Targets    []Target   `json:"targets"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Stickiness is how a route keeps a client session on one target.
type Stickiness string

const (
	// StickyAuto keeps a session on the target and credential that last
	// served it while their prompt cache is likely warm, and lets the
	// strategy choose again once it has gone cold.
	StickyAuto Stickiness = "auto"
	// StickySession keeps a session on one target and credential for as
	// long as they are healthy, chosen by rendezvous hashing.
	StickySession Stickiness = "session"
	// StickyOff lets the strategy choose for every request.
	StickyOff Stickiness = "off"
)

// Target is one provider model behind a route, or another route.
type Target struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// Route names another route of the same kind instead of a provider
	// model: the outer route picks it as one member, and its own
	// strategy picks among its targets.
	Route string `json:"route,omitempty"`
	// Priority orders targets for StrategyPriority: higher goes first.
	Priority int `json:"priority,omitempty"`
	// Weight shares requests among targets of one priority; zero means 1.
	Weight int `json:"weight,omitempty"`
}

// Is reports whether the route is of a kind; a route without one is a
// chat route.
func (r *Route) Is(kind string) bool {
	if r.Kind == "" {
		return kind == KindChat
	}
	return r.Kind == kind
}

// Validate checks the route's fields.
func (r *Route) Validate() error {
	if err := ValidateName("name", r.Name); err != nil {
		return err
	}
	if strings.Contains(r.Name, "/") {
		return Invalid("name", "must not contain /, which addresses a provider directly")
	}
	switch r.Kind {
	case "":
		r.Kind = KindChat
	case KindChat, KindEmbedding, KindRerank:
	default:
		return Invalid("kind", `must be "chat", "embedding" or "rerank"`)
	}
	switch r.Strategy {
	case "":
		r.Strategy = StrategyPriority
	case StrategyPriority, StrategyWeighted, StrategyFastest, StrategyQuota:
	default:
		return Invalid("strategy", `must be "priority", "weighted", "fastest" or "quota"`)
	}
	switch r.Stickiness {
	case "":
		r.Stickiness = StickyOff
		if r.Sticky {
			r.Stickiness = StickyAuto
		}
	case StickyAuto, StickySession, StickyOff:
	default:
		return Invalid("stickiness", `must be "auto", "session" or "off"`)
	}
	r.Sticky = r.Stickiness != StickyOff
	if len(r.Targets) == 0 {
		return Invalid("targets", "must not be empty")
	}
	for i, t := range r.Targets {
		field := "targets[" + strconv.Itoa(i) + "]"
		switch {
		case t.Route != "" && (t.Provider != "" || t.Model != ""):
			return Invalid(field, "names a route or a provider and a model, not both")
		case t.Route != "" && strings.EqualFold(t.Route, r.Name):
			return Invalid(field, "a route cannot be its own target")
		case t.Route == "" && (t.Provider == "" || t.Model == ""):
			return Invalid(field, "needs a provider and a model, or a route")
		}
		if t.Weight < 0 {
			return Invalid(field+".weight", "must not be negative")
		}
	}
	return nil
}

// MaxNesting is how deep routes may nest: a route's target may be a
// route whose target is a route, and so on, this many levels down.
const MaxNesting = 3

// Nesting checks the targets of r that name routes, recursively, among
// routes by lower-case name: each must exist and be of r's kind, no route
// may lead back to itself, and routes may nest MaxNesting levels at most.
func Nesting(r *Route, routes map[string]*Route) error {
	var walk func(r *Route, stack []string) (int, error)
	walk = func(r *Route, stack []string) (int, error) {
		stack = append(stack, strings.ToLower(r.Name))
		depth := 0
		for _, t := range r.Targets {
			if t.Route == "" {
				continue
			}
			key := strings.ToLower(t.Route)
			if slices.Contains(stack, key) {
				return 0, Invalid("targets", "route "+r.Name+" leads back to route "+t.Route)
			}
			inner, ok := routes[key]
			if !ok {
				return 0, Invalid("targets", "route "+t.Route+" does not exist")
			}
			if !inner.Is(kindOf(r)) {
				return 0, Invalid("targets", "route "+t.Route+" is of kind "+kindOf(inner)+", not "+kindOf(r))
			}
			d, err := walk(inner, stack)
			if err != nil {
				return 0, err
			}
			depth = max(depth, d+1)
		}
		if depth > MaxNesting {
			return 0, Invalid("targets", fmt.Sprintf("routes nest %d levels below route %s; at most %d may", depth, r.Name, MaxNesting))
		}
		return depth, nil
	}
	_, err := walk(r, nil)
	return err
}

func kindOf(r *Route) string {
	if r.Kind == "" {
		return KindChat
	}
	return r.Kind
}

// Model is what weir knows about an upstream model beyond its name: an
// optional price that overrides the configured catalogs.
type Model struct {
	Name  string      `json:"name"`
	Price *toll.Price `json:"price,omitempty"`
	// ContextWindow is the model's context length in tokens; routing
	// skips a target whose window a request does not fit. Zero leaves it
	// to the catalog.
	ContextWindow int `json:"context_window,omitempty"`
	// MaxOutputTokens is the most tokens a reply may have, which weir asks
	// for when a request sets no limit and the upstream needs one. Zero
	// leaves it to the catalog.
	MaxOutputTokens int       `json:"max_output_tokens,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Validate checks the model's fields.
func (m *Model) Validate() error {
	if err := ValidateName("name", m.Name); err != nil {
		return err
	}
	if m.Price != nil {
		if err := m.Price.Validate(); err != nil {
			return Invalid("price", err.Error())
		}
	}
	if m.ContextWindow < 0 || m.MaxOutputTokens < 0 {
		return Invalid("context_window", "limits must not be negative")
	}
	return nil
}

// Subject kinds of budgets.
const (
	SubjectApplication = "application"
	SubjectKey         = "key"
	SubjectMember      = "member"
	SubjectProject     = "project"
)

// Subject returns the budget subject of a kind and ID, such as
// "member:0193...".
func Subject(kind, id string) string { return kind + ":" + id }

// Limit caps spending over a window. Window is "day", "week", "month" or a
// rolling duration such as "5h".
type Limit struct {
	Window string      `json:"window"`
	Max    toll.Amount `json:"max"`
}

// BudgetWindow parses the window.
func (l Limit) BudgetWindow() (budget.Window, error) {
	switch l.Window {
	case "day":
		return budget.Day, nil
	case "week":
		return budget.Week, nil
	case "month":
		return budget.Month, nil
	}
	d, err := time.ParseDuration(l.Window)
	if err != nil || d < 12*time.Second {
		return budget.Window{}, Invalid("window", `must be "day", "week", "month" or a duration of at least 12s, such as "5h"`)
	}
	return budget.Rolling(d), nil
}

// Budget is the limits of one subject.
type Budget struct {
	Subject   string    `json:"subject"`
	Limits    []Limit   `json:"limits"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the budget's fields.
func (b *Budget) Validate() error {
	kind, id, ok := strings.Cut(b.Subject, ":")
	if !ok || id == "" || (kind != SubjectKey && kind != SubjectMember && kind != SubjectProject && kind != SubjectApplication) {
		return Invalid("subject", `must be "key:<id>", "member:<id>", "application:<id>" or "project:<id>"`)
	}
	for i, l := range b.Limits {
		if _, err := l.BudgetWindow(); err != nil {
			return Invalid("limits["+strconv.Itoa(i)+"].window", err.(*FieldError).Msg)
		}
		if l.Max <= 0 {
			return Invalid("limits["+strconv.Itoa(i)+"].max", "must be positive")
		}
	}
	return nil
}

// BudgetLimits converts the limits for toll/budget.
func (b *Budget) BudgetLimits() []budget.Limit {
	out := make([]budget.Limit, 0, len(b.Limits))
	for _, l := range b.Limits {
		w, err := l.BudgetWindow()
		if err == nil {
			out = append(out, budget.Limit{Window: w, Max: l.Max})
		}
	}
	return out
}

func ValidateName(field, s string) error {
	switch {
	case strings.TrimSpace(s) == "":
		return Invalid(field, "must not be empty")
	case len(s) > 128:
		return Invalid(field, "must be at most 128 bytes")
	case strings.ContainsAny(s, "\x00\r\n\t"):
		return Invalid(field, "must not contain control characters")
	}
	return nil
}

// Cooldown keeps a route target out of rotation until a time, after the
// upstream rate limited or overloaded it. Target is the lower-case provider
// name and the upstream model, joined by "|"; a cooldown of one credential
// adds "|" and the credential's ID.
type Cooldown struct {
	Target    string    `json:"target"`
	Until     time.Time `json:"until"`
	RateLimit bool      `json:"rate_limit"`
	// Clear ends the target's cooldown early, after a probe succeeded.
	Clear bool `json:"clear,omitempty"`
}

// AlertFormat is the payload an alert endpoint takes.
type AlertFormat string

// The alert formats: Standard Webhooks JSON, signed, and the text message
// of a chat bot's incoming webhook.
const (
	FormatStandard AlertFormat = "standard"
	FormatFeishu   AlertFormat = "feishu"
	FormatWeCom    AlertFormat = "wecom"
	FormatDingTalk AlertFormat = "dingtalk"
	FormatSlack    AlertFormat = "slack"
)

// AlertEndpoint is a webhook that alerts go to.
type AlertEndpoint struct {
	ID     uuid.UUID   `json:"id"`
	Name   string      `json:"name"`
	URL    string      `json:"url"`
	Format AlertFormat `json:"format"`
	// Secret signs the requests: a Standard Webhooks secret (whsec_...),
	// or the signing secret of a Feishu or DingTalk bot. It is never
	// shown after it is set.
	Secret string `json:"secret,omitempty"`
	// Events lists the alert types the endpoint takes, exactly or as a
	// prefix ending in "*", such as "provider.*"; empty takes all.
	Events    []string  `json:"events,omitempty"`
	Disabled  bool      `json:"disabled,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the endpoint's fields.
func (e *AlertEndpoint) Validate() error {
	if err := ValidateName("name", e.Name); err != nil {
		return err
	}
	u, err := url.Parse(e.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Invalid("url", "must be an http or https URL")
	}
	switch e.Format {
	case FormatStandard, FormatFeishu, FormatWeCom, FormatDingTalk, FormatSlack:
	default:
		return Invalid("format", "must be standard, feishu, wecom, dingtalk or slack")
	}
	if e.Secret != "" && (e.Format == FormatWeCom || e.Format == FormatSlack) {
		return Invalid("secret", "WeCom and Slack webhooks take no secret; the URL carries the credential")
	}
	for _, ev := range e.Events {
		if ev == "" || strings.ContainsAny(ev, " \t") {
			return Invalid("events", fmt.Sprintf("%q is not an alert type", ev))
		}
	}
	return nil
}

// Subjects returns each spending scope of a key once.
func (k *Key) Subjects() []string {
	subjects := []string{Subject(SubjectKey, k.ID), Subject(SubjectMember, k.MemberID.String())}
	if k.ApplicationID != (uuid.UUID{}) {
		subjects = append(subjects, Subject(SubjectApplication, k.ApplicationID.String()))
	}
	if k.ProjectID != nil {
		subjects = append(subjects, Subject(SubjectProject, k.ProjectID.String()))
	}

	return subjects
}
