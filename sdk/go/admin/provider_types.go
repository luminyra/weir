package admin

import (
	"encoding/json/jsontext"
	"time"
)

type Provider struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Preset            string            `json:"preset"`
	Endpoints         map[string]string `json:"endpoints,omitzero"`
	Credentials       []Credential      `json:"credentials,omitzero"`
	Headers           map[string]string `json:"headers,omitzero"`
	Options           map[string]string `json:"options,omitzero"`
	Proxy             string            `json:"proxy"`
	ProxyID           *string           `json:"proxy_id,omitzero"`
	ProxyDown         bool              `json:"proxy_down"`
	Disabled          bool              `json:"disabled"`
	DisabledReason    string            `json:"disabled_reason"`
	DisabledBy        string            `json:"disabled_by"`
	NoProbe           bool              `json:"no_probe"`
	Quota             *QuotaSource      `json:"quota,omitzero"`
	Rewrite           []RewriteRule     `json:"rewrite,omitzero"`
	WebSearch         *WebSearch        `json:"web_search,omitzero"`
	Models            []string          `json:"models,omitzero"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
	HasCredential     bool              `json:"has_credential"`
	ResolvedEndpoints map[string]string `json:"resolved_endpoints,omitempty"`
}

type CreateProviderRequest struct {
	Name           string             `json:"name,omitzero"`
	Preset         string             `json:"preset,omitzero"`
	Endpoints      map[string]string  `json:"endpoints,omitzero"`
	Credential     string             `json:"credential,omitzero"`
	Credentials    []CredentialChange `json:"credentials,omitzero"`
	Headers        map[string]string  `json:"headers,omitzero"`
	Options        map[string]string  `json:"options,omitzero"`
	Proxy          string             `json:"proxy,omitzero"`
	ProxyID        *string            `json:"proxy_id,omitzero"`
	Disabled       bool               `json:"disabled,omitzero"`
	DisabledReason string             `json:"disabled_reason,omitzero"`
	NoProbe        bool               `json:"no_probe,omitzero"`
	Quota          *QuotaSource       `json:"quota,omitzero"`
	Rewrite        []RewriteRule      `json:"rewrite,omitzero"`
	WebSearch      *WebSearch         `json:"web_search,omitzero"`
	Models         []string           `json:"models,omitzero"`
}

type ProviderPatch struct {
	Name           *string               `json:"name,omitzero"`
	Preset         *string               `json:"preset,omitzero"`
	Endpoints      map[string]string     `json:"endpoints,omitzero"`
	Credential     *string               `json:"credential,omitzero"`
	Headers        map[string]string     `json:"headers,omitzero"`
	Options        map[string]string     `json:"options,omitzero"`
	Proxy          *string               `json:"proxy,omitzero"`
	ProxyID        Nullable[string]      `json:"proxy_id,omitzero"`
	Disabled       *bool                 `json:"disabled,omitzero"`
	DisabledReason *string               `json:"disabled_reason,omitzero"`
	NoProbe        *bool                 `json:"no_probe,omitzero"`
	Quota          Nullable[QuotaSource] `json:"quota,omitzero"`
	Rewrite        []RewriteRule         `json:"rewrite,omitzero"`
	WebSearch      Nullable[WebSearch]   `json:"web_search,omitzero"`
	Models         []string              `json:"models,omitzero"`
}

type Credential struct {
	ID                      string     `json:"id"`
	ProviderID              string     `json:"provider_id"`
	Label                   string     `json:"label"`
	Weight                  int        `json:"weight"`
	MaxConcurrency          int        `json:"max_concurrency"`
	MinIntervalMillis       int        `json:"min_interval_ms"`
	SearchMinIntervalMillis int        `json:"search_min_interval_ms"`
	PriceRate               string     `json:"price_rate"`
	SpendCap                *SpendCap  `json:"spend_cap,omitzero"`
	Balance                 *Balance   `json:"balance,omitzero"`
	Spent                   string     `json:"spent"`
	CappedUntil             *time.Time `json:"capped_until,omitzero"`
	Disabled                bool       `json:"disabled"`
	DisabledReason          string     `json:"disabled_reason"`
	DisabledBy              string     `json:"disabled_by"`
	// Problem says why weir cannot use the credential, such as a stored
	// secret that does not decrypt. Entering the secret again clears it.
	Problem   string    `json:"problem"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CredentialChange includes a write-only secret. Never log the request.
type CredentialChange struct {
	Label          *string                `json:"label,omitzero"`
	Secret         *string                `json:"secret,omitzero"`
	Weight         *int                   `json:"weight,omitzero"`
	MaxConcurrency *int                   `json:"max_concurrency,omitzero"`
	MinInterval    *int                   `json:"min_interval_ms,omitzero"`
	SearchInterval *int                   `json:"search_min_interval_ms,omitzero"`
	Disabled       *bool                  `json:"disabled,omitzero"`
	DisabledReason *string                `json:"disabled_reason,omitzero"`
	PriceRate      *string                `json:"price_rate,omitzero"`
	SpendCap       Nullable[SpendCap]     `json:"spend_cap,omitzero"`
	Balance        Nullable[BalanceInput] `json:"balance,omitzero"`
}

type BalanceInput struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Low      string `json:"low"`
	// Since, when later than the balance's present one, starts the count
	// again from the moment of the change though the amount is the same.
	Since time.Time `json:"since,omitzero"`
}

type SpendCap struct {
	Amount string `json:"amount"`
	Window string `json:"window"`
}

type Balance struct {
	Amount   string    `json:"amount"`
	Currency string    `json:"currency"`
	Low      string    `json:"low"`
	Since    time.Time `json:"since"`
}

type WebSearch struct {
	Mode    string                    `json:"mode"`
	Adapter string                    `json:"adapter"`
	Options map[string]jsontext.Value `json:"options,omitzero"`
}

type QuotaSource struct {
	Kind       string       `json:"kind"`
	URL        string       `json:"url"`
	Auth       string       `json:"auth"`
	Windows    []QuotaPaths `json:"windows,omitzero"`
	Balance    string       `json:"balance"`
	Currency   string       `json:"currency"`
	Interval   string       `json:"interval"`
	LowBalance float64      `json:"low_balance"`
}

type QuotaPaths struct {
	Name      string `json:"name"`
	Used      string `json:"used"`
	Remaining string `json:"remaining"`
	Limit     string `json:"limit"`
	Reset     string `json:"reset"`
	Unit      string `json:"unit"`
}

type QuotaWindow struct {
	Name     string     `json:"name"`
	Used     float64    `json:"used"`
	Limit    float64    `json:"limit"`
	Unit     string     `json:"unit"`
	ResetsAt *time.Time `json:"resets_at,omitzero"`
	Span     int64      `json:"span"`
}

type ProxyCheck struct {
	At        time.Time `json:"at"`
	OK        bool      `json:"ok"`
	LatencyMS int64     `json:"latency_ms"`
	IP        string    `json:"ip"`
	Country   string    `json:"country"`
	Error     string    `json:"error"`
}

type Preset struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Auth        string            `json:"auth"`
	Platform    string            `json:"platform"`
	Endpoints   map[string]string `json:"endpoints,omitzero"`
	Options     []string          `json:"options,omitzero"`
	Quota       string            `json:"quota"`
	WebSearch   map[string]string `json:"web_search,omitzero"`
	Passthrough []string          `json:"passthrough,omitzero"`
	Images      []string          `json:"images,omitzero"`
}

type QuotaStatus struct {
	ProviderID   string        `json:"provider_id"`
	CredentialID string        `json:"credential_id"`
	Provider     string        `json:"provider"`
	Credential   string        `json:"credential"`
	Windows      []QuotaWindow `json:"windows,omitzero"`
	Balance      *float64      `json:"balance,omitzero"`
	Currency     string        `json:"currency"`
	Available    *bool         `json:"available,omitzero"`
	Estimated    bool          `json:"estimated"`
	LowBalance   *float64      `json:"low_balance,omitzero"`
	Plan         string        `json:"plan"`
	ReadAt       *time.Time    `json:"read_at,omitzero"`
	Error        string        `json:"error"`
	ErrorAt      *time.Time    `json:"error_at,omitzero"`
	Source       string        `json:"source"`
	Exhausted    bool          `json:"exhausted"`
	RestsUntil   *time.Time    `json:"rests_until,omitzero"`
}

type Proxy struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	URL         string      `json:"url"`
	Username    string      `json:"username"`
	Description string      `json:"description"`
	Check       *ProxyCheck `json:"check,omitzero"`
	Failures    int         `json:"failures"`
	DownSince   *time.Time  `json:"down_since,omitzero"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
	HasPassword bool        `json:"has_password"`
	State       string      `json:"state"`
	Providers   []string    `json:"providers"`
}

type CreateProxyRequest struct {
	Name        string `json:"name,omitzero"`
	URL         string `json:"url,omitzero"`
	Username    string `json:"username,omitzero"`
	Password    string `json:"password,omitzero"`
	Description string `json:"description,omitzero"`
}

type ProxyPatch struct {
	Name        *string `json:"name,omitzero"`
	URL         *string `json:"url,omitzero"`
	Username    *string `json:"username,omitzero"`
	Password    *string `json:"password,omitzero"`
	Description *string `json:"description,omitzero"`
}

type ProviderTest struct {
	Model      string `json:"model,omitzero"`
	Dialect    string `json:"dialect,omitzero"`
	Credential string `json:"credential,omitzero"`
}

type ProbeResult struct {
	Dialect string `json:"dialect"`
	URL     string `json:"url"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status"`
	Latency int64  `json:"latency_ms"`
	Error   string `json:"error"`
	Output  string `json:"output"`
}

type UpstreamModel struct {
	ID string `json:"id"`
}

type OAuthStart struct {
	Profile string `json:"profile,omitzero"`
}

type OAuthAuthorization struct {
	AuthorizationURL string `json:"authorization_url"`
	VerificationURI  string `json:"verification_uri"`
	UserCode         string `json:"user_code"`
	ExpiresIn        int    `json:"expires_in"`
	Interval         int    `json:"interval"`
}

// OAuthComplete sends the browser callback for Claude and ChatGPT.
// For Grok, omit Callback and poll at the specified interval.
type OAuthComplete struct {
	Callback       string                 `json:"callback,omitzero"`
	Label          string                 `json:"label,omitzero"`
	Weight         *int                   `json:"weight,omitzero"`
	MaxConcurrency *int                   `json:"max_concurrency,omitzero"`
	MinInterval    *int                   `json:"min_interval_ms,omitzero"`
	SearchInterval *int                   `json:"search_min_interval_ms,omitzero"`
	Disabled       *bool                  `json:"disabled,omitzero"`
	DisabledReason *string                `json:"disabled_reason,omitzero"`
	PriceRate      *string                `json:"price_rate,omitzero"`
	SpendCap       Nullable[SpendCap]     `json:"spend_cap,omitzero"`
	Balance        Nullable[BalanceInput] `json:"balance,omitzero"`
}

// OAuthResult exposes either Pending or a newly linked credential.
type OAuthResult struct {
	Pending    bool
	Credential *Credential
}
