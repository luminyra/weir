package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/secret"
)

func TestDecode(t *testing.T) {
	var c Config
	err := Decode([]byte(`
listen: ":9000"
database:
  url: postgres://weir@db/weir
gateway:
  max_attempts: 2
budgets:
  time_zone: Asia/Shanghai
pricing:
  fallback:
    rates:
      input_tokens: 3
      output_tokens: 15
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
	if err := (Pricing{Fallback: &Price{Rates: map[toll.Meter]toll.Rate{"input_tokens": -1}}}).Validate(); err == nil {
		t.Error("negative fallback accepted")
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
	k1, k2 := secret.NewKey(), secret.NewKey()
	ring, err := Secrets{Key: k1, KeyID: "2", Previous: map[string]string{"1": k2, "2": k2}}.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	if v := ring.Seal("x", "o"); !strings.HasPrefix(v, "wenc1:2:") {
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
alerts:
  thresholds: [50, 90]
  endpoints:
    - name: ops
      url: https://hooks.slack.com/services/x
      format: slack
      events: ["provider.*"]
`), &c)
	if err != nil || c.Alerts.Validate() != nil {
		t.Fatalf("%+v %v", c.Alerts, err)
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
		{Endpoints: []AlertEndpoint{{Name: "a", URL: "nope", Format: "slack"}}},
		{Endpoints: []AlertEndpoint{{Name: "a", URL: "https://x.example.com"}}},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := (Usage{Retention: -1}).Validate(); err == nil {
		t.Error("negative retention accepted")
	}
}
