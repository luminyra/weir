package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
`), &c)
	if err != nil || c.Listen != ":9000" || c.Database.URL != "postgres://weir@db/weir" || c.Gateway.MaxAttempts != 2 {
		t.Errorf("%+v %v", c, err)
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
	for _, bad := range []Gateway{{MaxAttempts: 3}, {MaxBodyBytes: 1, MaxAttempts: 0}, {MaxBodyBytes: 1, MaxAttempts: 11}, {MaxBodyBytes: 1, MaxAttempts: 1, DefaultRPM: -1}} {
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
