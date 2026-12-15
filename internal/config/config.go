// Package config is weir's configuration file: its types, defaults and
// validation. Members, keys, providers, routes and budgets live in the
// database, not here.
package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/domain/core"
)

// Config is the whole configuration file. Sections tagged reload:"restart"
// keep their value until the next start.
type Config struct {
	WardIssuer string   `yaml:"ward_issuer" env:"WARD_ISSUER" reload:"restart"`
	WardApps   []string `yaml:"ward_apps" env:"WARD_APPS" reload:"restart"`
	// Listen is the address of the model APIs and the admin API.
	Listen string `yaml:"listen" env:"LISTEN" default:":8080" reload:"restart" usage:"address of the model and admin APIs"`
	// Internal is the address of the probes and the metrics.
	Internal  Internal         `yaml:"internal" env:"INTERNAL" reload:"restart"`
	Database  cask.PoolConfig  `yaml:"database" env:"DATABASE" reload:"restart"`
	Migrate   bool             `yaml:"migrate" env:"MIGRATE" default:"true" reload:"restart" usage:"apply the database schema at startup"`
	Secrets   Secrets          `yaml:"secrets" env:"SECRETS" reload:"restart"`
	Gateway   Gateway          `yaml:"gateway" env:"GATEWAY" reload:"restart"`
	Budgets   Budgets          `yaml:"budgets" env:"BUDGETS" reload:"restart"`
	Usage     Usage            `yaml:"usage" env:"USAGE" reload:"restart"`
	Pricing   Pricing          `yaml:"pricing" env:"PRICING"`
	Alerts    Alerts           `yaml:"alerts" env:"ALERTS" reload:"restart"`
	Probe     Probe            `yaml:"probe" env:"PROBE" reload:"restart"`
	Catalog   Catalog          `yaml:"catalog" env:"CATALOG" reload:"restart"`
	Quota     Quota            `yaml:"quota" env:"QUOTA" reload:"restart"`
	Log       sl.Config        `yaml:"log" env:"LOG" reload:"restart"`
	AccessLog bool             `yaml:"access_log" env:"ACCESS_LOG" default:"true" reload:"restart" usage:"log every request"`
	Telemetry telemetry.Config `yaml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config       `yaml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	// ReloadInterval is how often the database configuration is read again
	// in case a notification was missed.
	ReloadInterval time.Duration `yaml:"reload_interval" env:"RELOAD_INTERVAL" default:"1m" reload:"restart" usage:"how often to read members, keys and routes again"`
}

// Probe configures the prober, which tests the providers weir turned off
// and the targets cooling down, and brings back those that work again.
type Probe struct {
	Disabled   bool          `yaml:"disabled" env:"DISABLED" usage:"probe nothing; turn providers on by hand"`
	Interval   time.Duration `yaml:"interval" env:"INTERVAL" default:"30s" usage:"how often the prober looks for work"`
	MinBackoff time.Duration `yaml:"min_backoff" env:"MIN_BACKOFF" default:"1m" usage:"wait before the first probe, and after the first failure"`
	MaxBackoff time.Duration `yaml:"max_backoff" env:"MAX_BACKOFF" default:"30m" usage:"longest wait between probes, which doubles after each failure"`
	Timeout    time.Duration `yaml:"timeout" env:"TIMEOUT" default:"30s" usage:"time one probe may take"`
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

// Quota configures the reading of providers' balances and allowance
// windows, by one instance at a time.
type Quota struct {
	Disabled bool          `yaml:"disabled" env:"DISABLED" usage:"read no quotas"`
	Interval time.Duration `yaml:"interval" env:"INTERVAL" default:"1m" usage:"how often the poller looks for credentials to read"`
	Refresh  time.Duration `yaml:"refresh" env:"REFRESH" default:"10m" usage:"how often a credential is read when its quota sets no interval"`
	Timeout  time.Duration `yaml:"timeout" env:"TIMEOUT" default:"30s" usage:"time one read may take"`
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
	Disabled     bool          `yaml:"disabled" env:"DISABLED" usage:"sync no catalog on a schedule; weir admin catalog sync still does"`
	Interval     time.Duration `yaml:"interval" env:"INTERVAL" default:"24h" usage:"how often the catalogs are synced, across all instances"`
	ModelsDevURL string        `yaml:"models_dev_url" env:"MODELS_DEV_URL" default:"https://models.dev/api.json" usage:"models.dev's API document; empty to skip it"`
	LiteLLMURL   string        `yaml:"litellm_url" env:"LITELLM_URL" default:"https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json" usage:"LiteLLM's price list; empty to skip it"`
	Timeout      time.Duration `yaml:"timeout" env:"TIMEOUT" default:"1m" usage:"time one fetch may take"`
	MaxBytes     int64         `yaml:"max_bytes" env:"MAX_BYTES" default:"67108864" usage:"largest catalog document"`
	// Alert sends a catalog.changed alert when a sync adds, removes or
	// reprices models.
	Alert bool `yaml:"alert" env:"ALERT" usage:"alert when a sync changes models or prices"`
}

// Validate checks the settings.
func (c Catalog) Validate() error {
	if c.Interval <= 0 || c.Timeout <= 0 || c.MaxBytes <= 0 {
		return errors.New("catalog: interval, timeout and max_bytes must be positive")
	}
	for _, u := range []string{c.ModelsDevURL, c.LiteLLMURL} {
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("catalog: %q is not an http or https URL", u)
		}
	}
	return nil
}

// Alerts configures the alert webhooks.
type Alerts struct {
	Disabled bool `yaml:"disabled" env:"DISABLED" usage:"send no alerts"`
	// Thresholds are the percentages of a budget limit that alert, each
	// once per window. Empty means 80 and 100.
	Thresholds []int `yaml:"thresholds"`
	// KeyExpiryWarning is how long before a key expires it alerts.
	KeyExpiryWarning time.Duration `yaml:"key_expiry_warning" env:"KEY_EXPIRY_WARNING" default:"168h" usage:"how long before a key expires to alert; zero for never"`
	// AllowPrivateNetworks lets alert endpoints be private, loopback or
	// link-local addresses, which are refused by default.
	AllowPrivateNetworks bool `yaml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS" usage:"let alert webhooks reach private addresses"`
	// QuotaThreshold is the percentage of a provider's allowance window
	// whose use alerts, once per window; zero never.
	QuotaThreshold int `yaml:"quota_threshold" env:"QUOTA_THRESHOLD" default:"90" usage:"percentage of a provider's allowance window that alerts; zero for never"`
	// Endpoints are webhooks in addition to those the admin API manages.
	Endpoints []AlertEndpoint `yaml:"endpoints"`
}

// AlertEndpoint is a webhook in the configuration file.
type AlertEndpoint struct {
	Name   string   `yaml:"name"`
	URL    string   `yaml:"url"`
	Format string   `yaml:"format"`
	Secret string   `yaml:"secret"`
	Events []string `yaml:"events"`
}

// Endpoint returns e as the core type.
func (e AlertEndpoint) Endpoint() core.AlertEndpoint {
	f := core.AlertFormat(e.Format)
	if f == "" {
		f = core.FormatStandard
	}
	return core.AlertEndpoint{Name: e.Name, URL: e.URL, Format: f, Secret: e.Secret, Events: e.Events}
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

// Validate checks the thresholds and endpoints.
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
		ep := e.Endpoint()
		if err := ep.Validate(); err != nil {
			return fmt.Errorf("alerts.endpoints[%d]: %w", i, err)
		}
		if ep.Format == core.FormatStandard {
			if _, err := hail.ParseSecret(ep.Secret); err != nil {
				return fmt.Errorf("alerts.endpoints[%d]: a standard endpoint needs a secret (whsec_...): %w", i, err)
			}
		}
	}
	return nil
}

// Internal is the listener of probes and metrics.
type Internal struct {
	Address  string `yaml:"address" env:"ADDRESS" default:"127.0.0.1:9902" usage:"address of probes and metrics"`
	Disabled bool   `yaml:"disabled" env:"DISABLED" usage:"turn the internal listener off"`
}

// Secrets holds the keys that seal provider credentials.
type Secrets struct {
	// Key is the current 32-byte key, base64. KeyFile reads it from a file
	// instead.
	Key     string `yaml:"key" env:"KEY" secret:"true" usage:"base64 32-byte key that seals provider credentials"`
	KeyFile string `yaml:"key_file" env:"KEY_FILE" usage:"file holding the key"`
	// KeyID names the current key in sealed values.
	KeyID string `yaml:"key_id" env:"KEY_ID" default:"1" usage:"ID of the current key"`
	// Previous are the keys before a rotation, by ID, so values they sealed
	// still open; weir seals them again with the current key at startup.
	Previous map[string]string `yaml:"previous" secret:"true"`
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
	MaxBodyBytes      int64         `yaml:"max_body_bytes" env:"MAX_BODY_BYTES" default:"33554432" usage:"largest request body"`
	MaxAttempts       int           `yaml:"max_attempts" env:"MAX_ATTEMPTS" default:"3" usage:"most targets one request tries"`
	DefaultMaxTokens  int           `yaml:"default_max_tokens" env:"DEFAULT_MAX_TOKENS" default:"8192" usage:"output limit when a request sets none and the model's is unknown, and for budget estimates"`
	MaxOutputTokens   int           `yaml:"max_output_tokens" env:"MAX_OUTPUT_TOKENS" default:"32768" usage:"most output tokens weir asks for when a request sets none and the upstream needs a limit"`
	DefaultRPM        int           `yaml:"default_rpm" env:"DEFAULT_RPM" usage:"requests per minute per key when the key sets none; zero for no limit"`
	OverloadCooldown  time.Duration `yaml:"overload_cooldown" env:"OVERLOAD_COOLDOWN" default:"10s" usage:"how long an overloaded target is skipped"`
	RateLimitCooldown time.Duration `yaml:"rate_limit_cooldown" env:"RATE_LIMIT_COOLDOWN" default:"30s" usage:"how long a rate-limited target is skipped when the provider does not say"`
	MaxCooldown       time.Duration `yaml:"max_cooldown" env:"MAX_COOLDOWN" default:"10m" usage:"longest cooldown"`
	AllowDirect       bool          `yaml:"allow_direct" env:"ALLOW_DIRECT" usage:"let every key call provider/model directly"`
	KeyCacheTTL       time.Duration `yaml:"key_cache_ttl" env:"KEY_CACHE_TTL" default:"30s" usage:"how long a key record is cached"`
	// Auto sticky routes.
	CacheTTL      time.Duration `yaml:"cache_ttl" env:"CACHE_TTL" default:"5m" usage:"how long an auto sticky route keeps a session on its target after a request; 1h for requests with a 1h cache breakpoint"`
	MaxSessions   int           `yaml:"max_sessions" env:"MAX_SESSIONS" default:"100000" usage:"most sessions of auto sticky routes each instance remembers"`
	ShareSessions bool          `yaml:"share_sessions" env:"SHARE_SESSIONS" usage:"share the sessions of auto sticky routes through PostgreSQL"`
	// Upstream connections.
	DialTimeout           time.Duration `yaml:"dial_timeout" env:"DIAL_TIMEOUT" default:"10s" usage:"upstream connect timeout"`
	ResponseHeaderTimeout time.Duration `yaml:"response_header_timeout" env:"RESPONSE_HEADER_TIMEOUT" default:"10m" usage:"time an upstream may take to answer"`
	MaxIdleConnsPerHost   int           `yaml:"max_idle_conns_per_host" env:"MAX_IDLE_CONNS_PER_HOST" default:"64" usage:"idle connections kept per upstream host"`
}

// Validate checks the settings.
func (g Gateway) Validate() error {
	var errs []error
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
	if g.DefaultRPM < 0 || g.DefaultMaxTokens < 0 || g.MaxOutputTokens < 0 {
		errs = append(errs, errors.New("gateway: limits must not be negative"))
	}
	return errors.Join(errs...)
}

// Budgets configures spending limits.
type Budgets struct {
	// TimeZone is the zone of daily, weekly and monthly windows.
	TimeZone string        `yaml:"time_zone" env:"TIME_ZONE" default:"UTC" usage:"IANA time zone of calendar budget windows"`
	HoldTTL  time.Duration `yaml:"hold_ttl" env:"HOLD_TTL" default:"30m" usage:"how long an unfinished request holds budget"`
	Disabled bool          `yaml:"disabled" env:"DISABLED" usage:"enforce no budgets"`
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
	Buffer          int           `yaml:"buffer" env:"BUFFER" default:"10000" usage:"usage records that may wait to be written"`
	Batch           int           `yaml:"batch" env:"BATCH" default:"500" usage:"usage records per insert"`
	Interval        time.Duration `yaml:"interval" env:"INTERVAL" default:"1s" usage:"longest a usage record waits"`
	PartitionsAhead int           `yaml:"partitions_ahead" env:"PARTITIONS_AHEAD" default:"2" usage:"monthly usage partitions created in advance"`
	// Retention is how long usage records are kept: a monthly partition is
	// dropped once all of it is older. Zero keeps them forever.
	Retention time.Duration `yaml:"retention" env:"RETENTION" usage:"how long usage records are kept, such as 2160h; zero keeps them"`
}

// Validate checks the retention.
func (u Usage) Validate() error {
	if u.Retention < 0 {
		return fmt.Errorf("usage.retention: must not be negative, got %s", u.Retention)
	}
	return nil
}

// Pricing names the price lists. It reloads.
type Pricing struct {
	// CatalogFile is a JSON array of toll.Entry values.
	CatalogFile string `yaml:"catalog_file" env:"CATALOG_FILE" usage:"JSON price catalog"`
	// LiteLLMFile is a copy of LiteLLM's model_prices_and_context_window.json.
	LiteLLMFile string `yaml:"litellm_file" env:"LITELLM_FILE" usage:"LiteLLM price list"`
	// Fallback prices the models no source prices. Without it a model with
	// no price is refused to keys under a budget.
	Fallback *Price `yaml:"fallback"`
}

// Price is a flat price: USD per million of each meter, such as
// input_tokens: 3.
type Price struct {
	Rates map[toll.Meter]toll.Rate `yaml:"rates"`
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

// Decode decodes a YAML configuration file.
func Decode(data []byte, v any) error { return yaml.Unmarshal(data, v) }

// TrustedWard checks an association preverified by the deployment operator.
func (c *Config) TrustedWard(issuer, id string) bool {
	return issuer != "" && id != "" && issuer == c.WardIssuer && slices.Contains(c.WardApps, id)
}
