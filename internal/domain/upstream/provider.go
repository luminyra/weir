// Package upstream holds what weir forwards to: providers, their pools of
// credentials, what those credentials have left, and the cooldowns that
// keep a target out after the upstream rate limited or overloaded it.
package upstream

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/rewrite"
)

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

// EndpointDecisions names a provider's decisions endpoint, whose base URL
// takes /decisions in OpenAI's Decisions API body.
const EndpointDecisions = "decisions"

// Who turned a provider off.
const (
	DisabledAuto  = "auto"
	DisabledAdmin = "admin"
	// DisabledProblem is a credential the gateway leaves out for its
	// Problem. Only what the gateway serves from has it, not the database.
	DisabledProblem = "problem"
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
	// Proxy is a proxy URL for this provider; empty uses the
	// environment's. The admin API shows its password as [ProxyMask].
	// ProxyID names a proxy of the pool instead; the two are not set
	// together.
	Proxy   string     `json:"proxy,omitempty"`
	ProxyID *uuid.UUID `json:"proxy_id,omitempty"`
	// ProxyAddress is the address of the pool proxy ProxyID names, with
	// its credentials, filled in when the provider is read for serving.
	ProxyAddress string `json:"-"`
	// ProxyDown is set, when the provider is read, while its pool proxy
	// is down; the provider takes no requests until it comes back.
	ProxyDown      bool   `json:"proxy_down,omitempty"`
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
	Quota *QuotaSource `json:"quota,omitempty"`
	// Rewrite changes the requests sent to the provider, after the
	// rules of the routes that lead to it.
	Rewrite []rewrite.Rule `json:"rewrite,omitempty"`
	// WebSearch says how the provider serves requests that ask to search
	// the web; nil uses its preset's adapter.
	WebSearch *WebSearch `json:"web_search,omitempty"`
	// Models lists the models the provider offers, as the admin chose
	// them, such as from its upstream's list. Routes may still send it
	// models it does not list.
	Models    []string  `json:"models,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the provider's own fields; the gateway checks it against
// the presets.
func (p *Provider) Validate() error {
	if err := domain.ValidateName("name", p.Name); err != nil {
		return err
	}
	if strings.Contains(p.Name, "/") {
		return domain.Invalid("name", "must not contain /")
	}
	if p.Proxy != "" && p.ProxyID != nil {
		return domain.Invalid("proxy", "set either proxy or proxy_id")
	}
	if p.Proxy != "" {
		if err := ValidateProxyURL(p.Proxy); err != nil {
			return domain.Invalid("proxy", "must be a URL such as http://127.0.0.1:7890 or socks5://user:pass@proxy:1080")
		}
	}
	for d, u := range p.Endpoints {
		if !slices.Contains(Dialects, d) && d != EndpointRerank && d != EndpointDecisions {
			return domain.Invalid("endpoints", fmt.Sprintf("unknown endpoint %q; endpoints are %s, %s and %s", d, strings.Join(Dialects, ", "), EndpointRerank, EndpointDecisions))
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return domain.Invalid("endpoints."+d, "must be an http or https URL")
		}
	}
	for k, v := range p.Options {
		if !slices.Contains(ProviderOptions, k) {
			return domain.Invalid("options", fmt.Sprintf("unknown option %q; options are %s", k, strings.Join(ProviderOptions, ", ")))
		}
		if strings.ContainsAny(v, "/?#{} \t") {
			return domain.Invalid("options."+k, "must be a plain name")
		}
		if k == "platform" && !slices.Contains(Platforms, v) {
			return domain.Invalid("options.platform", "must be one of "+strings.Join(Platforms, ", "))
		}
	}
	if p.Quota != nil {
		if err := p.Quota.Validate(); err != nil {
			return err
		}
	}
	if err := rewrite.Validate(p.Rewrite); err != nil {
		return err
	}
	if err := validateModels(p.Models); err != nil {
		return err
	}
	if p.WebSearch != nil {
		if err := p.WebSearch.Validate(); err != nil {
			return err
		}
	}
	for h := range p.Headers {
		switch strings.ToLower(h) {
		case "authorization", "x-api-key", "x-goog-api-key", "api-key":
			return domain.Invalid("headers", "put secrets in credential, not in "+h)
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
// credential that has no problem, or of its first one, such as for the project of a Vertex AI
// service account key.
func (p *Provider) FirstSecret() string {
	pool := p.Pool()
	for _, c := range pool {
		if !c.Disabled && c.Problem == "" {
			return c.Secret
		}
	}
	if len(pool) > 0 {
		return pool[0].Secret
	}
	return ""
}

// MaxPaceMillis caps a credential's pacing interval: an hour.
const MaxPaceMillis = 3600000

// The kinds of upstream call a credential paces apart.
const (
	PaceModel  = "model"
	PaceSearch = "search"
)

// Pace returns the interval between two calls of a kind on the
// credential, zero when it does not pace them.
func (c *Credential) Pace(kind string) time.Duration {
	ms := c.MinIntervalMillis
	if kind == PaceSearch {
		ms = c.SearchMinIntervalMillis
	}
	return time.Duration(ms) * time.Millisecond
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
	Weight int `json:"weight,omitempty"`
	// MaxConcurrency caps in-flight inference requests across gateway instances.
	MaxConcurrency int `json:"max_concurrency,omitempty"`
	// MinIntervalMillis is the least time, in milliseconds, between the
	// starts of two upstream model calls on the credential, across
	// gateway instances: a request, and each further call of a web
	// search loop. Zero does not pace. A vendor's limit of N requests a
	// second is 1000/N; N a minute is 60000/N.
	MinIntervalMillis int `json:"min_interval_ms,omitempty"`
	// SearchMinIntervalMillis paces, the same way, the calls weir makes
	// to the vendor's own search API for web search (DeepSeek's and
	// Moonshot's), for a vendor that limits them apart from its model.
	// Zero does not pace them.
	SearchMinIntervalMillis int `json:"search_min_interval_ms,omitempty"`
	// PriceRate multiplies the model's price for the requests the
	// credential serves, such as "0.5" for a discounted account: their
	// recorded cost, and so budgets and spend caps, is the price times
	// the rate. Empty is 1. See ParsePriceRate.
	PriceRate string `json:"price_rate,omitempty"`
	// SpendCap rests the credential once what it spent in its window
	// reaches an amount; nil has no cap.
	SpendCap *SpendCap `json:"spend_cap,omitempty"`
	// Balance is what an admin says the credential's account had left,
	// for a vendor whose balance weir cannot read; nil has none.
	Balance *Balance `json:"balance,omitempty"`
	// Spent is what the credential spent in its cap's current window, as
	// the gateway last summed it; read only, set when it has a cap.
	Spent string `json:"spent,omitempty"`
	// CappedUntil is when the credential's cap stops holding it, while it
	// does; read only.
	CappedUntil    *time.Time `json:"capped_until,omitempty"`
	Disabled       bool       `json:"disabled,omitempty"`
	DisabledReason string     `json:"disabled_reason,omitempty"`
	// DisabledBy is DisabledAuto when the upstream refused the secret,
	// which the prober may undo, or DisabledAdmin.
	DisabledBy string `json:"disabled_by,omitempty"`
	// Problem says why weir cannot use the credential, whose Secret is then
	// empty: the stored one does not decrypt, or a gateway's release may not
	// send it. Read only; entering the secret again clears it.
	Problem   string    `json:"problem,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the credential's fields.
func (c *Credential) Validate() error {
	if err := domain.ValidateName("label", c.Label); err != nil {
		return err
	}
	if strings.ContainsAny(c.Label, "/|") {
		return domain.Invalid("label", "must not contain / or |")
	}
	if c.Secret == "" && c.Problem == "" {
		return domain.Invalid("secret", "must not be empty")
	}
	if err := domain.ValidateConcurrency(c.MaxConcurrency); err != nil {
		return err
	}
	if c.MinIntervalMillis < 0 || c.MinIntervalMillis > MaxPaceMillis {
		return domain.Invalid("min_interval_ms", "must be between 0 and 3600000")
	}
	if c.SearchMinIntervalMillis < 0 || c.SearchMinIntervalMillis > MaxPaceMillis {
		return domain.Invalid("search_min_interval_ms", "must be between 0 and 3600000")
	}
	if c.Weight < 0 || c.Weight > MaxWeight {
		return domain.Invalid("weight", "must be between 0 and 1000000")
	}
	rate, err := NormalizePriceRate(c.PriceRate)
	if err != nil {
		return err
	}
	c.PriceRate = rate
	if c.SpendCap != nil {
		if err := c.SpendCap.Validate(); err != nil {
			return err
		}
	}
	if c.Balance != nil {
		if err := c.Balance.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Cooldown keeps a route target out of rotation until a time, after the
// upstream rate limited, overloaded or refused it. Target is the lower-case provider
// name and the upstream model, joined by "|"; a cooldown of one credential
// adds "|" and the credential's ID.
type Cooldown struct {
	Target    string    `json:"target"`
	Until     time.Time `json:"until"`
	RateLimit bool      `json:"rate_limit"`
	// Unpaid says the vendor answered 402. Instances tell each other; the
	// database does not keep it.
	Unpaid bool `json:"unpaid,omitempty"`
	// Clear ends the target's cooldown early, after a probe succeeded.
	Clear bool `json:"clear,omitempty"`
}

// UpstreamProxy is the proxy the provider's requests go through: its
// pool proxy, or its own URL; empty uses the environment's.
func (p *Provider) UpstreamProxy() string {
	if p.ProxyID != nil {
		return p.ProxyAddress
	}
	return p.Proxy
}

// MaxWeight is the largest credential weight, which keeps the sum of a
// pool's weights far from overflowing.
const MaxWeight = 1_000_000
