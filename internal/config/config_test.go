package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll"
)

func TestDecode(t *testing.T) {
	var c Config
	err := Decode([]byte(`
listen = ":9000"
database.url = "postgres://weir@db/weir"
gateway.max_attempts = 2
budgets.time_zone = "Asia/Shanghai"
pricing.fallback.rates = { input_tokens = "3", output_tokens = "15" }
pricing.cny_per_usd = 6.9
`), &c)
	if err != nil || c.Listen != ":9000" || c.Database.URL != "postgres://weir@db/weir" || c.Gateway.MaxAttempts != 2 {
		t.Errorf("%+v %v", c, err)
	}
	if c.Pricing.Fallback == nil || c.Pricing.Fallback.Rates["output_tokens"] != 15*toll.DollarPerMillion {
		t.Errorf("fallback = %+v", c.Pricing.Fallback)
	}
	if err := c.Pricing.Validate(); err != nil {
		t.Error(err)
	}
	// A price is a decimal string: a bare number would be read as micro-dollars.
	if err := Decode([]byte("pricing.fallback.rates = { input_tokens = 3 }\n"), new(Config)); err == nil {
		t.Error("an integer price was accepted")
	}
	if err := (Pricing{Fallback: &Price{Rates: map[toll.Meter]toll.Rate{"input_tokens": -1}}}).Validate(); err == nil {
		t.Error("negative fallback accepted")
	}
	if c.Pricing.CNYPerUSD != 6.9 {
		t.Errorf("cny_per_usd = %v", c.Pricing.CNYPerUSD)
	}
	if err := (Pricing{CNYPerUSD: -1}).Validate(); err == nil {
		t.Error("negative yuan rate accepted")
	}
	loc, err := c.Budgets.Location()
	if err != nil || loc.String() != "Asia/Shanghai" {
		t.Errorf("%v %v", loc, err)
	}
}

func TestValidate(t *testing.T) {
	g := Gateway{MaxBodyBytes: 1, MaxAttempts: 3}
	if err := g.Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range []Gateway{{MaxAttempts: 3}, {MaxBodyBytes: 1, MaxAttempts: 0}, {MaxBodyBytes: 1, MaxAttempts: 11}, {MaxBodyBytes: 1, MaxAttempts: 1, DefaultRPM: -1},
		{MaxBodyBytes: 1, MaxAttempts: 1, CacheTTL: 25 * time.Hour}, {MaxBodyBytes: 1, MaxAttempts: 1, MaxSessions: -1}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := (Budgets{TimeZone: "Mars/Olympus"}).Validate(); err == nil {
		t.Error("bad zone accepted")
	}
	if err := (Budgets{TimeZone: "UTC"}).Validate(); err != nil {
		t.Error(err)
	}
	p := Probe{Interval: time.Second, MinBackoff: time.Minute, MaxBackoff: time.Hour, Timeout: time.Second}
	if err := p.Validate(); err != nil {
		t.Error(err)
	}
	c := Catalog{Interval: time.Hour, Timeout: time.Second, MaxBytes: 1, ModelsDevURL: "https://x"}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range []Catalog{{}, {Interval: 1, Timeout: 1, MaxBytes: 1, LiteLLMURL: "file:///etc/passwd"}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := (Quota{Interval: time.Minute, Refresh: time.Minute, Timeout: time.Second}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (Admin{CORSOrigins: []string{"https://console.example.com", "http://localhost:5173"}}).Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range [][]string{{"*"}, {"https://console.example.com/path"}} {
		if err := (Admin{CORSOrigins: bad}).Validate(); err == nil {
			t.Errorf("cors_origins %q accepted", bad)
		}
	}
	if err := (Proxy{CheckInterval: 30 * time.Second}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (Proxy{CheckInterval: time.Second}).Validate(); err == nil {
		t.Error("a 1s proxy check interval accepted")
	}
	m := Moderation{Enabled: true, URL: "https://moderation.example.com/v1/moderations", Timeout: time.Second, OnFailure: FailClosed}
	if err := m.Validate(); err != nil {
		t.Error(err)
	}
	if err := (Moderation{URL: "nonsense"}).Validate(); err != nil {
		t.Errorf("moderation that is off is checked: %v", err)
	}
	for name, change := range map[string]func(*Moderation){
		"url":        func(m *Moderation) { m.URL = "file:///x" },
		"user":       func(m *Moderation) { m.URL = "https://u:p@example.com" },
		"timeout":    func(m *Moderation) { m.Timeout = 0 },
		"on_failure": func(m *Moderation) { m.OnFailure = "" },
	} {
		bad := m
		change(&bad)
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "safety.moderation") {
			t.Errorf("moderation %s: %v", name, err)
		}
	}
	gw := MCP{Enabled: true, Timeout: time.Minute, MaxResultBytes: 1 << 20, ToolsTTL: time.Minute}
	if err := errors.Join(gw.Validate(), (MCP{Timeout: -1}).Validate()); err != nil {
		t.Error(err)
	}
	for name, change := range map[string]func(*MCP){
		"timeout":          func(m *MCP) { m.Timeout = time.Hour },
		"max_result_bytes": func(m *MCP) { m.MaxResultBytes = 0 },
		"tools_ttl":        func(m *MCP) { m.ToolsTTL = 0 },
		"log_retention":    func(m *MCP) { m.LogRetention = -1 },
	} {
		bad := gw
		change(&bad)
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "mcp."+name) {
			t.Errorf("mcp %s: %v", name, err)
		}
	}
	if err := (Quota{}).Validate(); err == nil {
		t.Error("empty quota settings accepted")
	}
	if err := (Alerts{QuotaThreshold: 101}).Validate(); err == nil {
		t.Error("quota threshold 101 accepted")
	}
	for _, bad := range []Probe{{}, {Interval: 1, MinBackoff: 2, MaxBackoff: 1, Timeout: 1}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestKeyring(t *testing.T) {
	k1, k2 := safe.GenerateKey(), safe.GenerateKey()
	ring, err := Secrets{Key: k1, KeyID: "2", Previous: map[string]string{"1": k2, "2": k2}}.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	if v := ring.SealString("x", "o"); !strings.HasPrefix(v, "wenc1:2:") {
		t.Errorf("sealed with %q", v)
	}
	file := filepath.Join(t.TempDir(), "key")
	_ = os.WriteFile(file, []byte(k1+"\n"), 0o600)
	if _, err := (Secrets{KeyFile: file, KeyID: "1"}).Keyring(); err != nil {
		t.Errorf("key file: %v", err)
	}
	for name, s := range map[string]Secrets{
		"none":     {KeyID: "1"},
		"bad":      {Key: "short", KeyID: "1"},
		"file":     {KeyFile: filepath.Join(t.TempDir(), "missing"), KeyID: "1"},
		"previous": {Key: k1, KeyID: "1", Previous: map[string]string{"0": "bad"}},
	} {
		if _, err := s.Keyring(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestSealedVectors opens values that weir's own AES-GCM sealing wrote
// before it moved to seal/safe, so that credentials in existing databases
// still open.
func TestSealedVectors(t *testing.T) {
	cur := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	old := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	ring, err := Secrets{Key: cur, KeyID: "1", Previous: map[string]string{"old": old}}.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ sealed, owner, plain string }{
		{"wenc1:1:KXVmR-FfAUON8Vb7CxfPg0YG1STNyIDlf-2XfjfyYm6zEROooYbmKqGWzc4S", "0193b1a2-0000-7000-8000-000000000001", "sk-ant-api03-weir"},
		{"wenc1:old:cQrqVG0_ImSUvwjHjtnJn6XSh489m5fi2Hk4zaj-sURRPMB8IQ8qmoBUaoysFIlbruFsKJI", "alert-owner", "https://hooks.example/abc"},
	} {
		got, err := ring.OpenString(v.sealed, v.owner)
		if err != nil || got != v.plain {
			t.Errorf("open %s = %q, %v", v.sealed, got, err)
		}
		if _, err := ring.OpenString(v.sealed, "other"); err == nil {
			t.Errorf("%s opened for another owner", v.sealed)
		}
	}
	if !ring.StaleString("wenc1:old:x") || ring.StaleString("wenc1:1:x") || !ring.StaleString("plain") || ring.StaleString("") {
		t.Error("stale")
	}
	if s := ring.SealString("x", "o"); !strings.HasPrefix(s, "wenc1:1:") {
		t.Errorf("sealed as %q", s)
	}
	if ring.SealString("", "o") != "" {
		t.Error("empty secret sealed")
	}
}

func TestCatalog(t *testing.T) {
	if e, err := (Pricing{}).Catalog(); e != nil || err != nil {
		t.Errorf("%v %v", e, err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "c.json")
	_ = os.WriteFile(file, []byte(`[{"model":"m","price":{"rates":{"input_tokens":"3"}}}]`), 0o600)
	e, err := Pricing{CatalogFile: file}.Catalog()
	if err != nil || len(e) != 1 || e[0].Model != "m" {
		t.Errorf("%v %v", e, err)
	}
	_ = os.WriteFile(file, []byte(`{`), 0o600)
	if _, err := (Pricing{CatalogFile: file}).Catalog(); err == nil {
		t.Error("bad catalog accepted")
	}
	if _, err := (Pricing{CatalogFile: filepath.Join(dir, "none")}).Catalog(); err == nil {
		t.Error("missing catalog accepted")
	}
}

func TestAlerts(t *testing.T) {
	var c Config
	err := Decode([]byte(`
[alerts]
enabled = true
thresholds = [50, 90]

[[alerts.endpoints]]
enabled = true
name = "ops"
url = "https://hooks.slack.com/services/x"
format = "slack"
events = ["provider.*"]

[[alerts.endpoints]]
name = "stale"
url = "nope"
secret = "short"
`), &c)
	if err != nil || c.Alerts.Validate() != nil {
		t.Fatalf("%+v %v", c.Alerts, err)
	}
	if !c.Alerts.Enabled || !c.Alerts.Endpoints[0].Enabled || c.Alerts.Endpoints[1].Enabled || c.Alerts.Endpoints[1].Endpoint().Enabled {
		t.Errorf("enabled switches %+v", c.Alerts)
	}
	if got := c.Alerts.Levels(); len(got) != 2 || got[0] != 90 {
		t.Errorf("levels %v", got)
	}
	if got := (Alerts{}).Levels(); len(got) != 2 || got[0] != 100 || got[1] != 80 {
		t.Errorf("default levels %v", got)
	}
	if ep := (AlertEndpoint{Name: "a", URL: "https://x.example.com"}).Endpoint(); ep.Format != "standard" {
		t.Errorf("default format %s", ep.Format)
	}
	for _, bad := range []Alerts{
		{Thresholds: []int{0}},
		{KeyExpiryWarning: -1},
		{Enabled: true, Endpoints: []AlertEndpoint{{Enabled: true, Name: "a", URL: "nope", Format: "slack"}}},
		{Enabled: true, Endpoints: []AlertEndpoint{{Enabled: true, Name: "a", URL: "https://x.example.com"}}},
		{Enabled: true, Endpoints: []AlertEndpoint{{Enabled: true, Name: "a", URL: "https://x.example.com", Secret: "whsec_c2hvcnQ="}}},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	// A disabled endpoint, or any endpoint while alerts are off, is not
	// checked: a half-filled one never blocks startup.
	for _, ok := range []Alerts{
		{Enabled: true, Endpoints: []AlertEndpoint{{Name: "a", URL: "nope", Secret: "nope"}}},
		{Endpoints: []AlertEndpoint{{Enabled: true, Name: "a", URL: "https://x.example.com", Secret: "nope"}}},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v refused: %v", ok, err)
		}
	}
	for _, u := range []Usage{{LingerTimeout: -1}, {LingerLimit: -1}, {LingerLimitPerUser: -1}, {DurableConnections: -1}, {UnseenTokensPerSecond: -1}, {UnseenTokenLimit: -1}} {
		if u.Validate() == nil {
			t.Errorf("accepted %+v", u)
		}
	}
	if err := (Usage{Retention: -1}).Validate(); err == nil {
		t.Error("negative retention accepted")
	}
}

func TestWard(t *testing.T) {
	ok := Ward{Issuer: "https://ward.example", Apps: []string{"tools"}, AdminRoles: []string{"weir.admin"}, Webhook: WardWebhook{Path: "/hooks/ward"},
		Events: WardEvents{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "weir"}}
	if err := ok.Validate(); err != nil || !ok.Enabled() {
		t.Fatal(err)
	}
	two := ok
	two.Apps = []string{"tools", "console"}
	if got := two.SignInApp(); got != "tools" {
		t.Errorf("console app: %q", got)
	}
	two.ConsoleApp = "console"
	if err := two.Validate(); err != nil || two.SignInApp() != "console" {
		t.Errorf("console app: %q, %v", two.SignInApp(), err)
	}
	two.AdminOnlyApps, two.SelfServiceApps = []string{"console"}, []string{"tools"}
	two.CheckInterval = 10 * time.Second
	if err := two.Validate(); err != nil {
		t.Errorf("admin-only and self-service app: %v", err)
	}
	local := ok
	local.Issuer = "http://127.0.0.1:8080"
	local.Address, local.SecretKeys = "127.0.0.1:9090", map[string]string{"tools": "rk_x"}
	local.Events.URL = "nats://127.0.0.1:4222"
	local.Webhook.AppSecrets = map[string][]string{"tools": {"whsec_x"}}
	local.JWKSURL = "http://localhost:8080/.well-known/jwks.json"
	if err := local.Validate(); err != nil || !local.Webhook.Configured() {
		t.Fatal(err)
	}
	for _, key := range []string{"sk_hunter2", "hunter2", ""} {
		full := local
		full.SecretKeys = map[string]string{"good": "rk_x", "tools": key}
		if err := full.Validate(); err == nil || !strings.Contains(err.Error(), `"tools"`) || !strings.Contains(err.Error(), "rk_") || strings.Contains(err.Error(), "good") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the ward key %q: %v", key, err)
		}
	}
	sub := ok
	sub.Issuer = "http://auth.localhost:8080"
	if err := sub.Validate(); err != nil {
		t.Errorf("an issuer on a subdomain of localhost: %v", err)
	}
	sub.Issuer = "http://auth.localhost.example:8080"
	if err := sub.Validate(); err == nil {
		t.Error("plain http issuer outside loopback accepted")
	}
	cluster := ok
	cluster.JWKSURL = "http://ward.ward.svc:8080/.well-known/jwks.json"
	cluster.JWKS.AllowHTTP = true
	if err := cluster.Validate(); err != nil {
		t.Errorf("plain http jwks_url with allow_http: %v", err)
	}
	cluster.JWKSURL = "https://ward.internal/keys"
	cluster.JWKS.AllowHTTP = false
	if err := cluster.Validate(); err != nil {
		t.Errorf("https jwks_url: %v", err)
	}
	if err := (Ward{JWKSURL: "https://ward.internal/keys", Webhook: WardWebhook{Path: "/hooks/ward"}}).Validate(); err == nil {
		t.Error("jwks_url without issuer accepted")
	}
	if err := (Ward{AdminOnlyApps: []string{"tools"}, Webhook: WardWebhook{Path: "/hooks/ward"}}).Validate(); err == nil {
		t.Error("admin_only_apps without issuer accepted")
	}
	if err := (Ward{Webhook: WardWebhook{Path: "/hooks/ward"}}).Validate(); err != nil {
		t.Errorf("standalone: %v", err)
	}
	for name, edit := range map[string]func(*Ward){
		"no issuer":         func(w *Ward) { w.Issuer = "" },
		"plain http":        func(w *Ward) { w.Issuer = "http://ward.example" },
		"no apps":           func(w *Ward) { w.Apps = nil },
		"jwks_url http":     func(w *Ward) { w.JWKSURL = "http://ward.internal/keys" },
		"jwks_url scheme":   func(w *Ward) { w.JWKSURL = "ftp://ward.internal/keys" },
		"jwks_url host":     func(w *Ward) { w.JWKSURL = "https:///keys" },
		"console app":       func(w *Ward) { w.ConsoleApp = "other" },
		"admin-only app":    func(w *Ward) { w.AdminOnlyApps = []string{"tools", "other"} },
		"self-service app":  func(w *Ward) { w.SelfServiceApps = []string{"tools", "other"} },
		"check interval":    func(w *Ward) { w.CheckInterval = time.Second },
		"negative interval": func(w *Ward) { w.CheckInterval = -time.Minute },
		"no admin roles":    func(w *Ward) { w.AdminRoles = nil },
		"negative leeway":   func(w *Ward) { w.Leeway = -1 },
		"address alone":     func(w *Ward) { w.Address = "ward:9090" },
		"relative path":     func(w *Ward) { w.Webhook.Path = "hooks" },
		"wildcard prefix":   func(w *Ward) { w.Events.URL, w.Events.SubjectPrefix = "nats://x", "ward.*" },
	} {
		w := ok
		edit(&w)
		if err := w.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAlertSecrets(t *testing.T) {
	for _, key := range []string{"URL", "Secret"} {
		f, _ := reflect.TypeFor[AlertEndpoint]().FieldByName(key)
		if f.Tag.Get("secret") != "true" {
			t.Error(key)
		}
	}
}

func TestIdentity(t *testing.T) {
	var c Config
	if err := Decode([]byte(`
[identity]
enabled = true
cert_file = "/certs/weir.pem"
key_file = "/certs/weir-key.pem"
ca_file = "/certs/ca.pem"
callers = ["quay"]
trust_domain = "luminyra.internal"
`), &c); err != nil || !c.Identity.Enabled || c.Identity.Callers[0] != "quay" {
		t.Fatal(c.Identity, err)
	}
	if err := c.Identity.Validate(); err != nil {
		t.Fatal(err)
	}
}
