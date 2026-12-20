//go:build integration

package admin_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/application/inference"
)

func TestProviderModelsAndSpendCaps(t *testing.T) {
	h := newHarness(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("Authorization") != "Bearer sk-test":
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key"}}`)
		case r.URL.Path == "/v1/models":
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"m-b"},{"id":"m-a"},{"id":"m-b"}]}`)
		default:
			_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
		}
	}))
	t.Cleanup(up.Close)
	body := fmt.Sprintf(`{"name":"pool","preset":"openai-compatible","endpoints":{"openai":%q},"models":[" x ","y","x"],
		"credentials":[{"label":"bad","secret":"sk-bad"},{"label":"good","secret":"sk-test","price_rate":"0.50","spend_cap":{"amount":"2","window":"day"}}]}`, up.URL+"/v1")
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", body))
	if ms, _ := r.v["models"].([]any); len(ms) != 2 || ms[0] != "x" || ms[1] != "y" {
		t.Errorf("models %s", r.body)
	}
	cs := list(r.v, "credentials")
	if len(cs) != 2 || str(cs[1], "price_rate") != "0.5" || str(cs[1], "spend_cap", "amount") != "2.00" ||
		str(cs[1], "spend_cap", "window") != "day" || str(cs[1], "spent") != "0.00" || cs[1].(map[string]any)["capped_until"] != nil {
		t.Errorf("credentials %s", r.body)
	}

	// The upstream's list, with a named credential, saves nothing.
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/models/upstream?credential=good", ""))
	if ms := list(r.v, "models"); len(ms) != 2 || str(ms[0], "id") != "m-a" || str(ms[1], "id") != "m-b" {
		t.Errorf("upstream models %s", r.body)
	}
	r = h.must(502, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/models/upstream", ""))
	if !strings.Contains(r.body, "401") {
		t.Errorf("upstream failure %s", r.body)
	}
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/models/upstream?credential=ghost", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/providers/ghost/models/upstream", ""))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"br","preset":"bedrock","options":{"region":"us-west-2"},"credential":"AKIA:x"}`))
	r = h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/providers/br/models/upstream", ""))
	if !strings.Contains(r.body, "lists no models") {
		t.Errorf("bedrock %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool", ""))
	if ms, _ := r.v["models"].([]any); len(ms) != 2 {
		t.Errorf("listing changed the provider %s", r.body)
	}
	h.must(401, h.call("", "GET", "/weir/v1/admin/providers/pool/models/upstream", ""))

	// PATCH replaces the list, and [] clears it.
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"models":["m-a"]}`))
	if ms, _ := r.v["models"].([]any); len(ms) != 1 {
		t.Errorf("replace %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"models":[]}`))
	if _, ok := r.v["models"]; ok {
		t.Errorf("clear %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", fmt.Sprintf(`{"models":[%q]}`, strings.Repeat("m", 300))))

	// Credential writes validate and clear.
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/good", `{"price_rate":"0"}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/good", `{"price_rate":"1.2345"}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/good", `{"spend_cap":{"amount":"0","window":"day"}}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/good", `{"spend_cap":{"amount":"1","window":"year"}}`))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/credentials", `{"label":"third","secret":"sk-test","price_rate":"1.2","spend_cap":{"amount":"5","window":"5h"}}`))
	if str(r.v, "price_rate") != "1.2" || str(r.v, "spend_cap", "window") != "5h" {
		t.Errorf("create %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/third", `{"price_rate":"","spend_cap":null}`))
	if _, ok := r.v["price_rate"]; ok || r.v["spend_cap"] != nil || r.v["spent"] != nil {
		t.Errorf("cleared %s", r.body)
	}

	// Spending past the cap, summed from the usage log, rests the
	// credential and shows until when.
	ctx := t.Context()
	now := time.Now()
	if err := h.st.InsertUsage(ctx, []persistence.Usage{{ID: uuid.NewV7(), CreatedAt: now, Provider: "pool", Credential: "good", Cost: 2_500_000_000, Status: 200}}); err != nil {
		t.Fatal(err)
	}
	router := h.gw.Router()
	router.NewSpendCaps(inference.SpendCapOptions{Reader: h.st}).Round(ctx)
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials/good", ""))
	if str(r.v, "spent") != "2.50" || str(r.v, "capped_until") == "" {
		t.Errorf("capped %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials", ""))
	if !strings.Contains(r.body, `"capped_until"`) {
		t.Errorf("list %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100", ""))
	if !strings.Contains(r.body, "price_rate") || !strings.Contains(r.body, "spend_cap") {
		t.Errorf("audit lacks the new fields")
	}
}

func TestCredentialBalance(t *testing.T) {
	h := newHarness(t)
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers",
		`{"name":"oa","preset":"openai","credentials":[{"label":"team","secret":"sk-1","balance":{"amount":"120","currency":"usd","low":"20"}}]}`))
	r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/oa/credentials/team", ""))
	since := str(r.v, "balance", "since")
	if str(r.v, "balance", "amount") != "120.00" || str(r.v, "balance", "currency") != "USD" || str(r.v, "balance", "low") != "20.00" || since == "" {
		t.Fatalf("balance %s", r.body)
	}
	// Changing only the low mark keeps counting from the same moment;
	// a new amount starts again.
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/oa/credentials/team", `{"balance":{"amount":"120","currency":"USD","low":"5"}}`))
	if str(r.v, "balance", "since") != since || str(r.v, "balance", "low") != "5.00" {
		t.Errorf("low mark changed the start %s", r.body)
	}
	time.Sleep(10 * time.Millisecond)
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/oa/credentials/team", `{"balance":"80"}`))
	if str(r.v, "balance", "since") == since || str(r.v, "balance", "amount") != "80.00" || str(r.v, "balance", "currency") != "USD" {
		t.Errorf("new amount %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/oa/credentials/team", `{"balance":{"amount":"-1"}}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/oa/credentials/team", `{"balance":{"amount":"1","currency":"EUR"}}`))
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/oa/credentials/team", `{"balance":null}`))
	if _, ok := r.v["balance"]; ok {
		t.Errorf("balance not removed %s", r.body)
	}
}
