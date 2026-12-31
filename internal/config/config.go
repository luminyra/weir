// Package config is weir's configuration file: its types, defaults and
// validation. Members, keys, providers, routes and budgets live in the
// database, not here.
package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/toll"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"

	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// Config is the whole configuration file. Sections tagged reload:"restart"
// keep their value until the next start.
type Config struct {
	// Ward makes ward the identity source of the admin API; without it
	// weir runs standalone, with its own members and admin keys.
	Ward Ward `toml:"ward" env:"WARD" reload:"restart"`
	// Listen is the address of the model APIs and the admin API.
	Listen string `toml:"listen" env:"LISTEN" default:":8080" reload:"restart" usage:"address of the model and admin APIs"`
	// TrustedProxies are the reverse proxies in front of weir, whose
	// X-Forwarded-For names the client: the usage log's client_ip
	// and the access log see that client instead of the proxy.
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES" reload:"restart" usage:"CIDR prefixes of reverse proxies whose X-Forwarded-For names the client"`
	// Internal is the address of the probes and the metrics.
	Internal  Internal         `toml:"internal" env:"INTERNAL" reload:"restart"`
	Database  cask.PoolConfig  `toml:"database" env:"DATABASE" reload:"restart"`
	Migrate   bool             `toml:"migrate" env:"MIGRATE" default:"true" reload:"restart" usage:"apply the database schema at startup"`
	Secrets   Secrets          `toml:"secrets" env:"SECRETS" reload:"restart"`
	Gateway   Gateway          `toml:"gateway" env:"GATEWAY" reload:"restart"`
	Budgets   Budgets          `toml:"budgets" env:"BUDGETS" reload:"restart"`
	Usage     Usage            `toml:"usage" env:"USAGE" reload:"restart"`
	Pricing   Pricing          `toml:"pricing" env:"PRICING"`
	Alerts    Alerts           `toml:"alerts" env:"ALERTS" reload:"restart"`
	Safety    Safety           `toml:"safety" env:"SAFETY" reload:"restart"`
	MCP       MCP              `toml:"mcp" env:"MCP" reload:"restart"`
	Probe     Probe            `toml:"probe" env:"PROBE" reload:"restart"`
	Catalog   Catalog          `toml:"catalog" env:"CATALOG" reload:"restart"`
	Quota     Quota            `toml:"quota" env:"QUOTA" reload:"restart"`
	Proxy     Proxy            `toml:"proxy" env:"PROXY" reload:"restart"`
	Admin     Admin            `toml:"admin" env:"ADMIN" reload:"restart"`
	Log       sl.Config        `toml:"log" env:"LOG" reload:"restart"`
	AccessLog bool             `toml:"access_log" env:"ACCESS_LOG" default:"true" reload:"restart" usage:"log every request"`
	Telemetry telemetry.Config `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config       `toml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	// Discovery registers weir's listen address in Consul while it is
	// ready, and resolves a ward.address of disc:///ward.
	Discovery consul.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	// Identity is weir's identity among the platform's services: the
	// listener serves mutual TLS with it, and weir calls ward with it.
	Identity workload.Config `toml:"identity" env:"IDENTITY" reload:"restart"`
	// ReloadInterval is how often the database configuration is read again
	// in case a notification was missed.
	ReloadInterval time.Duration `toml:"reload_interval" env:"RELOAD_INTERVAL" default:"1m" reload:"restart" usage:"how often to read members, keys and routes again"`
}

// Admin configures the admin API under /weir/v1.
type Admin struct {
	// CORSOrigins are the origins of web pages that may call the admin
	// API, such as the web console's, "https://console.example.com". A
	// console that a reverse proxy serves on weir's origin needs none.
	CORSOrigins []string `toml:"cors_origins" env:"CORS_ORIGINS" usage:"origins of web pages, such as the console's, that may call the admin API"`
}

// CORS is the admin API's cross-origin policy: its methods and the
// bearer token in Authorization, without cookies.
func (a Admin) CORS() trans.CORSConfig {
	return trans.CORSConfig{
		AllowedOrigins: a.CORSOrigins,
		AllowedMethods: []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"},
		AllowedHeaders: []string{"Authorization", "Content-Type"},
		MaxAge:         time.Hour,
	}
}

// Validate checks the origins.
func (a Admin) Validate() error {
	if slices.Contains(a.CORSOrigins, "*") {
		return errors.New("admin: cors_origins must name origins, not *")
	}
	if err := a.CORS().Validate(); err != nil {
		return fmt.Errorf("admin: %w", err)
	}
	return nil
}

// Probe configures the prober, which tests the providers weir turned off
// and the targets cooling down, and brings back those that work again.
type Probe struct {
	Disabled   bool          `toml:"disabled" env:"DISABLED" usage:"probe nothing; turn providers on by hand"`
	Interval   time.Duration `toml:"interval" env:"INTERVAL" default:"30s" usage:"how often the prober looks for work"`
	MinBackoff time.Duration `toml:"min_backoff" env:"MIN_BACKOFF" default:"1m" usage:"wait before the first probe, and after the first failure"`
	MaxBackoff time.Duration `toml:"max_backoff" env:"MAX_BACKOFF" default:"30m" usage:"longest wait between probes, which doubles after each failure"`
	Timeout    time.Duration `toml:"timeout" env:"TIMEOUT" default:"30s" usage:"time one probe may take"`
}

// Validate checks the settings.
func (p Probe) Validate() error {
	if p.Interval <= 0 || p.MinBackoff <= 0 || p.MaxBackoff <= 0 || p.Timeout <= 0 {
		return errors.New("probe: interval, min_backoff, max_backoff and timeout must be positive")
	}
	if p.MinBackoff > p.MaxBackoff {
		return errors.New("probe: min_backoff must not exceed max_backoff")
	}
	return nil
}

// Proxy configures the background checks of the pool proxies, which one
// instance at a time runs.
type Proxy struct {
	CheckInterval time.Duration `toml:"check_interval" env:"CHECK_INTERVAL" default:"30s" usage:"how often each pool proxy is tested; two failures in a row take its providers out"`
}

// MinProxyCheckInterval is the shortest proxy.check_interval.
const MinProxyCheckInterval = 5 * time.Second

// Validate checks the settings.
func (p Proxy) Validate() error {
	if p.CheckInterval < MinProxyCheckInterval {
		return fmt.Errorf("proxy: check_interval must be at least %s", MinProxyCheckInterval)
	}
	return nil
}

// Quota configures the reading of providers' balances and allowance
// windows, by one instance at a time.
type Quota struct {
	Disabled bool          `toml:"disabled" env:"DISABLED" usage:"read no quotas"`
	Interval time.Duration `toml:"interval" env:"INTERVAL" default:"1m" usage:"how often the poller looks for credentials to read"`
	Refresh  time.Duration `toml:"refresh" env:"REFRESH" default:"10m" usage:"how often a credential is read when its quota sets no interval"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"30s" usage:"time one read may take"`
}

// Validate checks the settings.
func (q Quota) Validate() error {
	if q.Interval <= 0 || q.Refresh <= 0 || q.Timeout <= 0 {
		return errors.New("quota: interval, refresh and timeout must be positive")
	}
	return nil
}

// Catalog configures the sync of public model catalogs: models.dev's
// metadata and LiteLLM's prices.
type Catalog struct {
	Disabled     bool          `toml:"disabled" env:"DISABLED" usage:"sync no catalog on a schedule; weir admin catalog sync still does"`
	Interval     time.Duration `toml:"interval" env:"INTERVAL" default:"24h" usage:"how often the catalogs are synced, across all instances"`
	ModelsDevURL string        `toml:"models_dev_url" env:"MODELS_DEV_URL" default:"https://models.dev/api.json" usage:"models.dev's API document; empty to skip it"`
	LiteLLMURL   string        `toml:"litellm_url" env:"LITELLM_URL" default:"https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json" usage:"LiteLLM's price list; empty to skip it"`
	Timeout      time.Duration `toml:"timeout" env:"TIMEOUT" default:"1m" usage:"time one fetch may take"`
	MaxBytes     int64         `toml:"max_bytes" env:"MAX_BYTES" default:"67108864" usage:"largest catalog document"`
	// Alert sends a catalog.changed alert when a sync adds, removes or
	// reprices models.
	Alert bool `toml:"alert" env:"ALERT" usage:"alert when a sync changes models or prices"`
}

// Validate checks the settings.
func (c Catalog) Validate() error {
	if c.Interval <= 0 || c.Timeout <= 0 || c.MaxBytes <= 0 {
		return errors.New("catalog: interval, timeout and max_bytes must be positive")
	}
	for name, u := range map[string]string{"models_dev_url": c.ModelsDevURL, "litellm_url": c.LiteLLMURL} {
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("catalog.%s: expected an HTTP or HTTPS URL", name)
		}
	}
	return nil
}

// Alerts configures the alert webhooks.
type Alerts struct {
	// Enabled turns alerts on; when off, nothing is sent and the endpoints
	// are not checked.
	Enabled bool `toml:"enabled" env:"ENABLED" usage:"send alerts"`
	// Thresholds are the percentages of a budget limit that alert, each
	// once per window. Empty means 80 and 100.
	Thresholds []int `toml:"thresholds"`
	// KeyExpiryWarning is how long before a key expires it alerts.
	KeyExpiryWarning time.Duration `toml:"key_expiry_warning" env:"KEY_EXPIRY_WARNING" default:"168h" usage:"how long before a key expires to alert; zero for never"`
	// AllowPrivateNetworks lets alert endpoints be private, loopback or
	// link-local addresses, which are refused by default.
	AllowPrivateNetworks bool `toml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS" usage:"let alert webhooks reach private addresses"`
	// QuotaThreshold is the percentage of a provider's allowance window
	// whose use alerts, once per window; zero never.
	QuotaThreshold int `toml:"quota_threshold" env:"QUOTA_THRESHOLD" default:"90" usage:"percentage of a provider's allowance window that alerts; zero for never"`
	// Endpoints are webhooks in addition to those the admin API manages.
	Endpoints []AlertEndpoint `toml:"endpoints"`
}

// AlertEndpoint is a webhook in the configuration file.
type AlertEndpoint struct {
	// Enabled turns the endpoint on. A disabled endpoint is sent nothing
	// and its fields are not checked.
	Enabled bool     `toml:"enabled"`
	Name    string   `toml:"name"`
	URL     string   `toml:"url" secret:"true"`
	Format  string   `toml:"format"`
	Secret  string   `toml:"secret" secret:"true"`
	Events  []string `toml:"events"`
}

// Endpoint returns e as the core type.
func (e AlertEndpoint) Endpoint() alert.Endpoint {
	f := alert.Format(e.Format)
	if f == "" {
		f = alert.FormatStandard
	}
	return alert.Endpoint{Name: e.Name, URL: e.URL, Format: f, Secret: e.Secret, Events: e.Events, Enabled: e.Enabled}
}

// Levels returns the thresholds, 80 and 100 when none are set, highest
// first.
func (a Alerts) Levels() []int {
	if len(a.Thresholds) == 0 {
		return []int{100, 80}
	}
	out := slices.Clone(a.Thresholds)
	slices.SortFunc(out, func(x, y int) int { return y - x })
	return out
}

// Validate checks the thresholds and, when alerts are on, the enabled
// endpoints.
func (a Alerts) Validate() error {
	for _, t := range a.Thresholds {
		if t <= 0 || t > 1000 {
			return fmt.Errorf("alerts.thresholds: %d is not a percentage between 1 and 1000", t)
		}
	}
	if a.QuotaThreshold < 0 || a.QuotaThreshold > 100 {
		return errors.New("alerts.quota_threshold: must be a percentage between 0 and 100")
	}
	if a.KeyExpiryWarning < 0 {
		return errors.New("alerts.key_expiry_warning: must not be negative")
	}
	for i, e := range a.Endpoints {
		if !a.Enabled || !e.Enabled {
			continue
		}
		ep := e.Endpoint()
		if err := ep.Validate(); err != nil {
			return fmt.Errorf("alerts.endpoints[%d]: %w", i, err)
		}
		if ep.Format == alert.FormatStandard {
			if _, err := hail.ParseSecret(ep.Secret); err != nil {
				return fmt.Errorf("alerts.endpoints[%d]: a standard endpoint needs a secret (whsec_...): %w", i, err)
			}
		}
	}
	return nil
}

// Safety configures what content policies need beyond the database.
type Safety struct {
	Moderation Moderation `toml:"moderation" env:"MODERATION"`
}

// Moderation is an endpoint in the format of OpenAI's Moderations API that
// checks the text of requests whose content policy asks for it.
type Moderation struct {
	// Enabled lets policies ask for moderation; when off, no text is sent
	// and the other settings are not checked.
	Enabled bool          `toml:"enabled" env:"ENABLED" usage:"send the requests of policies with moderation to the endpoint"`
	URL     string        `toml:"url" env:"URL" default:"https://api.openai.com/v1/moderations" usage:"moderation endpoint"`
	Key     string        `toml:"key" env:"KEY" secret:"true" usage:"API key of the moderation endpoint"`
	Model   string        `toml:"model" env:"MODEL" default:"omni-moderation-latest" usage:"moderation model; empty leaves it to the endpoint"`
	Timeout time.Duration `toml:"timeout" env:"TIMEOUT" default:"5s" usage:"time moderating one request may take"`
	// OnFailure is FailOpen or FailClosed, which has no default: whether a
	// request passes when the endpoint gives no verdict.
	OnFailure string `toml:"on_failure" env:"ON_FAILURE" usage:"what happens to a request the endpoint gives no verdict on: open lets it pass, closed refuses it"`
}

// The values of [Moderation.OnFailure].
const (
	FailOpen   = "open"
	FailClosed = "closed"
)

// Validate checks the settings when moderation is on.
func (m Moderation) Validate() error {
	if !m.Enabled {
		return nil
	}
	var errs []error
	if veto.URL(m.URL) != nil {
		errs = append(errs, errors.New("safety.moderation.url: expected an HTTP or HTTPS URL"))
	}
	if m.Timeout <= 0 {
		errs = append(errs, errors.New("safety.moderation.timeout: must be positive"))
	}
	if m.OnFailure != FailOpen && m.OnFailure != FailClosed {
		errs = append(errs, errors.New(`safety.moderation.on_failure: choose "open" or "closed"`))
	}
	return errors.Join(errs...)
}

// MCP configures the MCP gateway, whose servers admins register.
type MCP struct {
	// Enabled serves /mcp and lets weir call the registered servers; when
	// off, none is called and the other settings are not checked.
	Enabled bool `toml:"enabled" env:"ENABLED" usage:"offer the tools of the registered MCP servers at /mcp"`
	// AllowPrivateNetworks lets servers lie on private, loopback and
	// link-local addresses and use plain HTTP.
	AllowPrivateNetworks bool          `toml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS" usage:"let MCP servers lie on private networks and use plain HTTP"`
	Timeout              time.Duration `toml:"timeout" env:"TIMEOUT" default:"1m" usage:"time one tool call may take, unless the server sets its own"`
	MaxResultBytes       int64         `toml:"max_result_bytes" env:"MAX_RESULT_BYTES" default:"8388608" usage:"largest answer taken from a server, unless it sets its own"`
	ToolsTTL             time.Duration `toml:"tools_ttl" env:"TOOLS_TTL" default:"5m" usage:"how long a server's list of tools is reused"`
	// LogRetention is how long the call log is kept.
	LogRetention time.Duration `toml:"log_retention" env:"LOG_RETENTION" default:"720h" usage:"how long the log of tool calls is kept; 0 keeps it forever"`
}

// Validate checks the settings when the MCP gateway is on.
func (m MCP) Validate() error {
	if !m.Enabled {
		return nil
	}
	var errs []error
	if m.Timeout <= 0 || m.Timeout > mcp.MaxTimeout {
		errs = append(errs, errors.New("mcp.timeout: must be positive and at most 10m"))
	}
	if m.MaxResultBytes <= 0 || m.MaxResultBytes > mcp.MaxResultBytes {
		errs = append(errs, errors.New("mcp.max_result_bytes: must be positive and at most 67108864"))
	}
	if m.ToolsTTL <= 0 {
		errs = append(errs, errors.New("mcp.tools_ttl: must be positive"))
	}
	if m.LogRetention < 0 {
		errs = append(errs, errors.New("mcp.log_retention: must not be negative"))
	}
	return errors.Join(errs...)
}

// Internal is the listener of probes and metrics.
type Internal struct {
	Address  string `toml:"address" env:"ADDRESS" default:"127.0.0.1:9902" usage:"address of probes and metrics"`
	Disabled bool   `toml:"disabled" env:"DISABLED" usage:"turn the internal listener off"`
}

// Secrets holds the keys that seal provider credentials.
type Secrets struct {
	// Key is the current 32-byte key, base64. KeyFile reads it from a file
	// instead.
	Key     string `toml:"key" env:"KEY" secret:"true" usage:"base64 32-byte key that seals provider credentials"`
	KeyFile string `toml:"key_file" env:"KEY_FILE" usage:"file holding the key"`
	// KeyID names the current key in sealed values.
	KeyID string `toml:"key_id" env:"KEY_ID" default:"1" usage:"ID of the current key"`
	// Previous are the keys before a rotation, by ID, so values they sealed
	// still open; weir seals them again with the current key at startup.
	Previous map[string]string `toml:"previous" secret:"true"`
}

// Scheme starts weir's sealed values: "wenc1:<key ID>:<base64url>", the
// text form of seal/safe under weir's own label.
const Scheme = "wenc1"

// Keyring builds the keyring: the current key seals, and it and the
// previous keys open.
func (s Secrets) Keyring() (*safe.Keyring, error) {
	raw := s.Key
	if s.KeyFile != "" {
		data, err := os.ReadFile(s.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("secrets.key_file: %w", err)
		}
		raw = string(data)
	}
	if raw == "" {
		return nil, errors.New("secrets.key: required; generate one with `weir keygen`")
	}
	key, err := safe.ParseKey(raw)
	if err != nil {
		return nil, fmt.Errorf("secrets.key: %w", err)
	}
	keys := []safe.Key{{ID: s.KeyID, Secret: key}}
	for _, id := range slices.Sorted(maps.Keys(s.Previous)) {
		if id == s.KeyID {
			continue
		}
		k, err := safe.ParseKey(s.Previous[id])
		if err != nil {
			return nil, fmt.Errorf("secrets.previous.%s: %w", id, err)
		}
		keys = append(keys, safe.Key{ID: id, Secret: k})
	}
	ring, err := safe.NewKeyring(keys...)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	return ring.WithScheme(Scheme), nil
}

// Gateway tunes request handling.
type Gateway struct {
	NodeID             string        `toml:"node_id" env:"NODE_ID" usage:"stable unique name of this standalone gateway, defaults to hostname and listen address"`
	ClaudeClientID     string        `toml:"claude_client_id" env:"CLAUDE_CLIENT_ID" usage:"Claude Platform OAuth client ID"`
	ClaudeClientSecret string        `toml:"claude_client_secret" env:"CLAUDE_CLIENT_SECRET" secret:"true"`
	ChatGPTPlan        bool          `toml:"chatgpt_plan" env:"CHATGPT_PLAN" usage:"enable browser linking for personal self-hosted ChatGPT Plan authorization"`
	StreamIdleTimeout  time.Duration `toml:"stream_idle_timeout" env:"STREAM_IDLE_TIMEOUT" default:"3m" usage:"maximum wait between response reads and per stream write"`
	MaxBodyBytes       int64         `toml:"max_body_bytes" env:"MAX_BODY_BYTES" default:"33554432" usage:"largest request body"`
	MaxAttempts        int           `toml:"max_attempts" env:"MAX_ATTEMPTS" default:"3" usage:"most targets one request tries"`
	DefaultMaxTokens   int           `toml:"default_max_tokens" env:"DEFAULT_MAX_TOKENS" default:"8192" usage:"output limit when a request sets none and the model's is unknown, which budgets then reserve"`
	MaxOutputTokens    int           `toml:"max_output_tokens" env:"MAX_OUTPUT_TOKENS" default:"32768" usage:"most output tokens weir asks for when a request sets none and the upstream needs a limit or a budget applies"`
	DefaultRPM         int           `toml:"default_rpm" env:"DEFAULT_RPM" usage:"requests per minute per key when the key sets none; zero for no limit"`
	DefaultTPM         int           `toml:"default_tpm" env:"DEFAULT_TPM" usage:"tokens per minute per key (uncached input, cache writes and output) when the key sets none; zero for no limit"`
	AutoCache          bool          `toml:"auto_cache" env:"AUTO_CACHE" default:"true" usage:"mark prompt cache breakpoints on Anthropic requests that have none; rewrite rules can turn it off per route, provider or model"`
	OverloadCooldown   time.Duration `toml:"overload_cooldown" env:"OVERLOAD_COOLDOWN" default:"10s" usage:"how long an overloaded target is skipped"`
	RateLimitCooldown  time.Duration `toml:"rate_limit_cooldown" env:"RATE_LIMIT_COOLDOWN" default:"30s" usage:"how long a rate-limited target is skipped when the provider does not say"`
	MaxCooldown        time.Duration `toml:"max_cooldown" env:"MAX_COOLDOWN" default:"10m" usage:"longest cooldown"`
	AllowDirect        bool          `toml:"allow_direct" env:"ALLOW_DIRECT" usage:"let every key call provider/model directly"`
	HostedTools        []string      `toml:"hosted_tools" env:"HOSTED_TOOLS" usage:"hosted tools clients may use though weir has no price for them, such as image_generation; never under a spending limit or for an application that charges for its usage"`
	KeyCacheTTL        time.Duration `toml:"key_cache_ttl" env:"KEY_CACHE_TTL" default:"30s" usage:"how long a key record is cached"`
	// Auto sticky routes.
	CacheTTL      time.Duration `toml:"cache_ttl" env:"CACHE_TTL" default:"5m" usage:"how long an auto sticky route keeps a session on its target after a request; 1h for requests with a 1h cache breakpoint"`
	MaxSessions   int           `toml:"max_sessions" env:"MAX_SESSIONS" default:"100000" usage:"most sessions of auto sticky routes each instance remembers"`
	ShareSessions bool          `toml:"share_sessions" env:"SHARE_SESSIONS" usage:"share the sessions of auto sticky routes through PostgreSQL"`
	// Upstream connections.
	DialTimeout           time.Duration `toml:"dial_timeout" env:"DIAL_TIMEOUT" default:"10s" usage:"upstream connect timeout"`
	ResponseHeaderTimeout time.Duration `toml:"response_header_timeout" env:"RESPONSE_HEADER_TIMEOUT" default:"10m" usage:"time an upstream may take to answer"`
	MaxIdleConnsPerHost   int           `toml:"max_idle_conns_per_host" env:"MAX_IDLE_CONNS_PER_HOST" default:"64" usage:"idle connections kept per upstream host"`
}

// Validate checks the settings.
func (g Gateway) Validate() error {
	if len(g.NodeID) > 128 || strings.IndexFunc(g.NodeID, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return errors.New("gateway.node_id: use at most 128 printable ASCII characters without spaces")
	}
	if (g.ClaudeClientID == "") != (g.ClaudeClientSecret == "") {
		return errors.New("configure both Claude client ID and secret")
	}
	var errs []error
	if g.StreamIdleTimeout < 0 {
		errs = append(errs, errors.New("gateway.stream_idle_timeout: must not be negative"))
	}
	if g.MaxBodyBytes <= 0 {
		errs = append(errs, errors.New("gateway.max_body_bytes: must be positive"))
	}
	if g.MaxAttempts < 1 || g.MaxAttempts > 10 {
		errs = append(errs, errors.New("gateway.max_attempts: must be between 1 and 10"))
	}
	if g.CacheTTL < 0 || g.CacheTTL > 24*time.Hour {
		errs = append(errs, errors.New("gateway.cache_ttl: must be at most 24h"))
	}
	if g.MaxSessions < 0 {
		errs = append(errs, errors.New("gateway.max_sessions: must not be negative"))
	}
	if g.DefaultRPM < 0 || g.DefaultTPM < 0 || g.DefaultMaxTokens < 0 || g.MaxOutputTokens < 0 {
		errs = append(errs, errors.New("gateway: limits must not be negative"))
	}
	return errors.Join(errs...)
}

// Budgets configures spending limits.
type Budgets struct {
	// TimeZone is the zone of daily, weekly and monthly windows.
	TimeZone string        `toml:"time_zone" env:"TIME_ZONE" default:"UTC" usage:"IANA time zone of calendar budget windows"`
	HoldTTL  time.Duration `toml:"hold_ttl" env:"HOLD_TTL" default:"30m" usage:"how long an unfinished request holds budget"`
	Disabled bool          `toml:"disabled" env:"DISABLED" usage:"enforce no budgets"`
}

// Location parses the time zone.
func (b Budgets) Location() (*time.Location, error) { return time.LoadLocation(b.TimeZone) }

// Validate checks the time zone.
func (b Budgets) Validate() error {
	if _, err := b.Location(); err != nil {
		return fmt.Errorf("budgets.time_zone: %w", err)
	}
	return nil
}

// Usage configures usage logging.
type Usage struct {
	Buffer          int           `toml:"buffer" env:"BUFFER" default:"10000" usage:"usage records that may wait to be written"`
	Batch           int           `toml:"batch" env:"BATCH" default:"500" usage:"usage records per insert"`
	Interval        time.Duration `toml:"interval" env:"INTERVAL" default:"1s" usage:"longest a usage record waits"`
	PartitionsAhead int           `toml:"partitions_ahead" env:"PARTITIONS_AHEAD" default:"2" usage:"monthly usage partitions created in advance"`
	// Retention is how long usage records are kept: a monthly partition is
	// dropped once all of it is older. Zero keeps them forever.
	Retention time.Duration `toml:"retention" env:"RETENTION" usage:"how long usage records are kept, such as 2160h; zero keeps them"`
	// DurableConnections are the database connections of an instance that
	// store the usage of applications that charge for it, apart from
	// those of database.max_open_conns.
	DurableConnections int `toml:"durable_connections" env:"DURABLE_CONNECTIONS" default:"8" usage:"database connections that store the usage of charging applications"`
	// LingerTimeout is how long weir reads on for the usage of an answer
	// whose client left, for an application that charges for its usage;
	// LingerLimit caps such answers of one application on an instance, and
	// LingerLimitPerUser those of one of its end users, or of a key when a
	// request names none.
	LingerTimeout time.Duration `toml:"linger_timeout" env:"LINGER_TIMEOUT" default:"30s" usage:"longest a charging application's answer is read on for its usage after its client left; zero estimates it at once"`
	LingerLimit   int           `toml:"linger_limit" env:"LINGER_LIMIT" default:"100" usage:"answers read on at once for one charging application on an instance"`

	LingerLimitPerUser int `toml:"linger_limit_per_user" env:"LINGER_LIMIT_PER_USER" default:"5" usage:"of those, answers of one end user, or of one key whose requests name none"`
	// UnseenTokensPerSecond and UnseenTokenLimit guess what a model reasoned
	// without showing it, in an answer whose client left and whose usage
	// stays unknown.
	UnseenTokensPerSecond int `toml:"unseen_tokens_per_second" env:"UNSEEN_TOKENS_PER_SECOND" default:"100" usage:"speed that reasoning nobody saw is guessed at, for a target whose speed weir has not measured"`
	UnseenTokenLimit      int `toml:"unseen_token_limit" env:"UNSEEN_TOKEN_LIMIT" default:"10000" usage:"most tokens one estimate adds for reasoning nobody saw; zero adds none"`
}

// Validate checks the retention and what charging applications may take.
func (u Usage) Validate() error {
	if u.Retention < 0 {
		return fmt.Errorf("usage.retention: must not be negative, got %s", u.Retention)
	}
	if u.LingerTimeout < 0 {
		return fmt.Errorf("usage.linger_timeout: must not be negative, got %s", u.LingerTimeout)
	}
	if u.DurableConnections < 0 {
		return fmt.Errorf("usage.durable_connections: must not be negative, got %d", u.DurableConnections)
	}
	if u.LingerLimit < 0 {
		return fmt.Errorf("usage.linger_limit: must not be negative, got %d", u.LingerLimit)
	}
	if u.LingerLimitPerUser < 0 {
		return fmt.Errorf("usage.linger_limit_per_user: must not be negative, got %d", u.LingerLimitPerUser)
	}
	if u.UnseenTokensPerSecond < 0 {
		return fmt.Errorf("usage.unseen_tokens_per_second: must not be negative, got %d", u.UnseenTokensPerSecond)
	}
	if u.UnseenTokenLimit < 0 {
		return fmt.Errorf("usage.unseen_token_limit: must not be negative, got %d", u.UnseenTokenLimit)
	}
	return nil
}

// Pricing names the price lists. It reloads.
type Pricing struct {
	// CatalogFile is a JSON array of toll.Entry values.
	CatalogFile string `toml:"catalog_file" env:"CATALOG_FILE" usage:"JSON price catalog"`
	// LiteLLMFile is a copy of LiteLLM's model_prices_and_context_window.json.
	LiteLLMFile string `toml:"litellm_file" env:"LITELLM_FILE" usage:"LiteLLM price list"`
	// CNYPerUSD is the yuan per US dollar that converts the built-in
	// prices of vendors that bill in yuan; zero uses
	// presets.DefaultCNYPerUSD.
	CNYPerUSD float64 `toml:"cny_per_usd" env:"CNY_PER_USD" usage:"yuan per US dollar for the built-in yuan prices"`
	// Fallback prices the models no source prices. Without it a model with
	// no price is refused to keys under a budget.
	Fallback *Price `toml:"fallback"`
}

// Price is a flat price: USD per million of each meter, such as
// input_tokens: 3.
type Price struct {
	Rates map[toll.Meter]toll.Rate `toml:"rates"`
}

// Price returns p as a toll price, or nil when p is nil.
func (p *Price) Price() *toll.Price {
	if p == nil {
		return nil
	}
	return &toll.Price{Rates: p.Rates}
}

// Validate checks the fallback price.
func (p Pricing) Validate() error {
	if p.CNYPerUSD < 0 {
		return fmt.Errorf("pricing.cny_per_usd: must not be negative, got %v", p.CNYPerUSD)
	}
	if p.Fallback != nil {
		if err := p.Fallback.Price().Validate(); err != nil {
			return fmt.Errorf("pricing.fallback: %w", err)
		}
	}
	return nil
}

// Catalog reads the catalog file.
func (p Pricing) Catalog() ([]toll.Entry, error) {
	if p.CatalogFile == "" {
		return nil, nil
	}
	data, err := os.ReadFile(p.CatalogFile)
	if err != nil {
		return nil, err
	}
	var entries []toll.Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("pricing.catalog_file: %w", err)
	}
	return entries, nil
}

// Ward signs weir's members in: the admin API and the CLI take ward access
// tokens of Apps, ward's roles say who administers weir, and ward's events
// disable the members whose users ward disables or deletes. Without an
// issuer weir runs standalone.
type Ward struct {
	// Issuer is ward's issuer setting, the iss of its tokens.
	Issuer string `toml:"issuer" env:"ISSUER" usage:"ward's issuer URL; empty runs weir standalone"`
	// JWKSURL fetches ward's keys from another address than
	// <issuer>/.well-known/jwks.json, such as ward's address inside the
	// cluster. Empty uses the issuer's. A plain http URL whose host is not
	// a loopback address needs JWKS.AllowHTTP.
	JWKSURL string          `toml:"jwks_url" env:"JWKS_URL" usage:"where ward's keys are fetched; default <issuer>/.well-known/jwks.json"`
	JWKS    seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway  time.Duration   `toml:"leeway" env:"LEEWAY" default:"30s" usage:"clock skew allowed on ward's tokens"`
	// Apps are the ward apps whose access tokens weir takes, the aud of
	// the tokens.
	Apps []string `toml:"apps" env:"APPS" usage:"ward apps whose access tokens weir takes"`
	// ConsoleApp is the ward app that the web console signs members in
	// with, one of Apps; empty is the first.
	ConsoleApp string `toml:"console_app" env:"CONSOLE_APP" usage:"ward app the web console signs in with, one of apps; default the first"`
	// AdminRoles are the app roles that make a user a weir admin; the
	// other users of Apps are members.
	AdminRoles []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"weir.admin" usage:"ward app roles that make a user a weir admin"`
	// MemberRoles, when set, are the roles a user needs to be let in at
	// all; empty lets every user of Apps in as a member.
	MemberRoles []string `toml:"member_roles" env:"MEMBER_ROLES" usage:"ward app roles that let a user in; empty lets every user in"`
	// AdminOnlyApps are those of Apps from which only a user with one of
	// AdminRoles is let in, whatever MemberRoles and UsageRoles say, such as
	// an app that several services share for their operators.
	AdminOnlyApps []string `toml:"admin_only_apps" env:"ADMIN_ONLY_APPS" usage:"those of apps that let in nobody without one of admin_roles"`
	// SelfServiceApps are those of Apps whose members make keys for themselves.
	// Admins do so from any app. weir pays for what those keys use, with no
	// limit but those of the default application and of its budgets, so an app
	// whose users are customers does not belong here.
	SelfServiceApps []string `toml:"self_service_apps" env:"SELF_SERVICE_APPS" usage:"those of apps whose members make keys for themselves; empty leaves it to admins"`
	// UsageRoles are the roles that read the usage and the cost of the
	// requests of the application linked to the token's app, and nothing
	// else.
	UsageRoles []string `toml:"usage_roles" env:"USAGE_ROLES" default:"weir.usage.read" usage:"ward app roles that only read the usage of their own application"`
	// Address is ward's gRPC address, host:port or disc:///ward with
	// discovery, with which weir checks the ward apps that applications
	// link to, using SecretKeys.
	Address string `toml:"address" env:"ADDRESS" usage:"ward's gRPC address, which checks the apps that applications link to"`
	// SecretKeys are the secret keys at ward that only read, rk_, of the apps
	// that weir may link applications to, by app ID. weir looks users and
	// machines up with them and does nothing else, so a full key, sk_, is
	// refused: it could give a user of the app any role.
	SecretKeys map[string]string `toml:"secret_keys" secret:"true"`
	// CheckInterval is how often weir asks ward, at Address, for the roles and
	// the state of its admins and machines, which ward tells of in no event;
	// zero never asks.
	CheckInterval time.Duration `toml:"check_interval" env:"CHECK_INTERVAL" default:"5m" usage:"how often the roles of admins and machines are read from ward.address; zero never"`
	// Insecure calls ward without TLS, inside a private network only.
	Insecure bool `toml:"insecure" env:"INSECURE" usage:"call ward's gRPC API without TLS"`
	// Webhook receives ward's user events on the public listener.
	Webhook WardWebhook `toml:"webhook" env:"WEBHOOK"`
	// Events reads ward's user events from NATS JetStream.
	Events WardEvents `toml:"events" env:"EVENTS"`
}

// Enabled reports whether ward is the identity source.
func (w Ward) Enabled() bool { return w.Issuer != "" }

// SignInApp is the ward app that the web console signs members in with.
func (w Ward) SignInApp() string {
	if w.ConsoleApp != "" || len(w.Apps) == 0 {
		return w.ConsoleApp
	}
	return w.Apps[0]
}

// WardWebhook receives the webhooks ward posts of its users.
type WardWebhook struct {
	Path string `toml:"path" env:"PATH" default:"/hooks/ward" usage:"where ward posts its webhooks"`
	// Secrets are the whsec_ secrets of webhooks that take the events of
	// every app; AppSecrets those of each app's own, by app ID. No secret
	// turns the webhook off.
	Secrets    []string            `toml:"secrets" env:"SECRETS" secret:"true" usage:"whsec_ secrets of ward's webhooks"`
	AppSecrets map[string][]string `toml:"app_secrets" secret:"true"`
}

// Configured reports whether a secret is set, which turns the webhook on.
func (w WardWebhook) Configured() bool {
	return len(w.Secrets) > 0 || slices.ContainsFunc(slices.Collect(maps.Values(w.AppSecrets)), func(s []string) bool { return len(s) > 0 })
}

// WardEvents reads the user events that ward publishes to NATS JetStream.
type WardEvents struct {
	// URL is the NATS that ward publishes to; empty reads no events.
	URL       string `toml:"url" env:"URL" secret:"true" usage:"NATS that ward publishes its events to; empty reads none"`
	CredsFile string `toml:"creds_file" env:"CREDS_FILE" usage:"NATS credentials file"`
	// Stream is ward's stream and SubjectPrefix its nats.subject_prefix.
	Stream        string `toml:"stream" env:"STREAM" default:"WARD_EVENTS" usage:"ward's JetStream stream"`
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"ward.events" usage:"ward's nats.subject_prefix"`
	// Group is the durable consumer that weir's replicas share.
	Group string `toml:"group" env:"GROUP" default:"weir" usage:"durable consumer weir's replicas share"`
}

// Validate checks the settings.
func (w Ward) Validate() error {
	if !w.Enabled() {
		if len(w.Apps) > 0 || len(w.AdminOnlyApps) > 0 || len(w.SelfServiceApps) > 0 || w.ConsoleApp != "" || w.JWKSURL != "" || w.Address != "" || w.Webhook.Configured() || w.Events.URL != "" {
			return errors.New("ward: issuer is required with the other ward settings")
		}
		return nil
	}
	var errs []error
	https := veto.HTTPS(veto.Loopback, veto.Localhost)
	if https(w.Issuer) != nil {
		errs = append(errs, errors.New("ward.issuer: expected an HTTPS URL, or HTTP on loopback"))
	}
	if w.JWKSURL != "" {
		if w.JWKS.AllowHTTP {
			https = veto.URL
		}
		if https(w.JWKSURL) != nil {
			errs = append(errs, errors.New("ward.jwks_url: expected an HTTPS URL, HTTP on loopback, or any HTTP URL with ward.jwks.allow_http"))
		}
	}
	if len(w.Apps) == 0 {
		errs = append(errs, errors.New("ward.apps: name the ward apps whose tokens weir takes"))
	}
	if w.ConsoleApp != "" && !slices.Contains(w.Apps, w.ConsoleApp) {
		errs = append(errs, errors.New("ward.console_app: must be one of ward.apps"))
	}
	for _, app := range w.AdminOnlyApps {
		if !slices.Contains(w.Apps, app) {
			errs = append(errs, fmt.Errorf("ward.admin_only_apps: %q must be one of ward.apps", app))
		}
	}
	for _, app := range w.SelfServiceApps {
		if !slices.Contains(w.Apps, app) {
			errs = append(errs, fmt.Errorf("ward.self_service_apps: %q must be one of ward.apps", app))
		}
	}
	if len(w.AdminRoles) == 0 {
		errs = append(errs, errors.New("ward.admin_roles: name the roles of weir's admins"))
	}
	if w.Leeway < 0 {
		errs = append(errs, errors.New("ward.leeway: must not be negative"))
	}
	if w.CheckInterval != 0 && w.CheckInterval < 10*time.Second {
		errs = append(errs, errors.New("ward.check_interval: must be zero or at least 10s"))
	}
	if (w.Address == "") != (len(w.SecretKeys) == 0) {
		errs = append(errs, errors.New("ward.address and ward.secret_keys: set both or neither"))
	}
	for _, app := range slices.Sorted(maps.Keys(w.SecretKeys)) {
		switch key := w.SecretKeys[app]; {
		case strings.HasPrefix(key, "sk_"):
			errs = append(errs, fmt.Errorf("ward.secret_keys: the key of app %q, sk_, can change users: make one at ward that only reads, rk_, put it in its place, and revoke this one if nothing else uses it", app))
		case !strings.HasPrefix(key, "rk_"):
			errs = append(errs, fmt.Errorf("ward.secret_keys: the key of app %q must be one that ward issued and that only reads, starting with rk_", app))
		}
	}
	if !strings.HasPrefix(w.Webhook.Path, "/") {
		errs = append(errs, errors.New("ward.webhook.path: must start with /"))
	}
	if dovenats.CheckURL(w.Events.URL) != nil {
		errs = append(errs, errors.New("ward.events.url: must be a URL such as nats://host:4222, or several separated by commas"))
	}
	if w.Events.URL != "" && (w.Events.Stream == "" || w.Events.Group == "" || w.Events.SubjectPrefix == "" || strings.ContainsAny(w.Events.SubjectPrefix, "*> ")) {
		errs = append(errs, errors.New("ward.events: stream, group and a subject_prefix without wildcards are required"))
	}
	return errors.Join(errs...)
}

// Decode decodes a TOML configuration file strictly: unknown keys are errors.
func Decode(data []byte, v any) error { return toml.Unmarshal(data, v) }
