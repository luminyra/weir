package deploy

import (
	"encoding/json/v2"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/luminyra/codec/yaml"
)

// metrics are the Prometheus names of weir's metrics, as /metrics shows
// them; the app's integration test checks them against a running weir.
var metrics = []string{
	"weir_requests_total",
	"weir_upstream_errors_total",
	"weir_request_duration_seconds_bucket",
	"weir_time_to_first_byte_seconds_bucket",
	"weir_tokens_total",
	"weir_cost_usd_total",
	"weir_cooldowns_total",
	"weir_provider_disables_total",
	"weir_credential_disables_total",
	"weir_credentials_disabled",
	"weir_targets_cooling",
	"weir_providers_disabled",
	"weir_probes_total",
	"weir_target_ttft_seconds",
	"weir_target_output_tokens_per_second",
	"weir_quota_window_used_ratio",
	"weir_quota_window_resets_in_seconds",
	"weir_quota_balance",
	"weir_quota_balance_low",
	"weir_quota_exhausted",
	"weir_quota_read_failing",
	"weir_quota_read_age_seconds",
}

var metricName = regexp.MustCompile(`\bweir_[A-Za-z_]+`)

func checkExpr(t *testing.T, where, expr string) {
	t.Helper()
	names := metricName.FindAllString(expr, -1)
	if len(names) == 0 && where != "WeirDown" {
		t.Errorf("%s: no weir metric in %q", where, expr)
	}
	for _, n := range names {
		if !slices.Contains(metrics, n) {
			t.Errorf("%s: unknown metric %s", where, n)
		}
	}
}

func TestDashboard(t *testing.T) {
	data, err := os.ReadFile("grafana/weir-dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		UID    string `json:"uid"`
		Title  string `json:"title"`
		Panels []struct {
			ID      int    `json:"id"`
			Type    string `json:"type"`
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
		Templating struct {
			List []struct {
				Name string `json:"name"`
			} `json:"list"`
		} `json:"templating"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	if d.UID == "" || d.Title == "" || len(d.Panels) < 10 || len(d.Templating.List) != 4 {
		t.Errorf("dashboard %s %q: %d panels, %d variables", d.UID, d.Title, len(d.Panels), len(d.Templating.List))
	}
	ids := map[int]bool{}
	used := map[string]bool{}
	for _, p := range d.Panels {
		if ids[p.ID] {
			t.Errorf("duplicate panel id %d", p.ID)
		}
		ids[p.ID] = true
		if p.Type != "row" && len(p.Targets) == 0 {
			t.Errorf("panel %q has no query", p.Title)
		}
		for _, q := range p.Targets {
			checkExpr(t, p.Title, q.Expr)
			for _, n := range metricName.FindAllString(q.Expr, -1) {
				used[n] = true
			}
		}
	}
	for _, m := range metrics {
		if !used[m] {
			t.Errorf("the dashboard does not show %s", m)
		}
	}
}

func TestAlertRules(t *testing.T) {
	data, err := os.ReadFile("prometheus/weir-alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Groups []struct {
			Name  string `yaml:"name"`
			Rules []struct {
				Alert       string            `yaml:"alert"`
				Expr        string            `yaml:"expr"`
				For         string            `yaml:"for"`
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Groups) != 1 || len(doc.Groups[0].Rules) < 5 {
		t.Fatalf("rules %+v", doc)
	}
	seen := map[string]bool{}
	for _, r := range doc.Groups[0].Rules {
		if r.Alert == "" || seen[r.Alert] || r.Expr == "" || r.Annotations["summary"] == "" {
			t.Errorf("rule %+v", r)
		}
		seen[r.Alert] = true
		if s := r.Labels["severity"]; s != "critical" && s != "warning" && s != "info" {
			t.Errorf("%s: severity %q", r.Alert, s)
		}
		checkExpr(t, r.Alert, r.Expr)
	}
}
