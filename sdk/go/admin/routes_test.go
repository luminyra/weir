package admin_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	weir "github.com/luminyra/weir/sdk/go"
	"github.com/luminyra/weir/sdk/go/admin"
)

type token struct{}

func (token) Token(context.Context) (string, error) { return "admin-test", nil }

type exchange func(r *http.Request) (int, string)

func (f exchange) RoundTrip(r *http.Request) (*http.Response, error) {
	code, data := f(r)
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data)), Request: r}, nil
}

func client(t *testing.T, f exchange) *admin.Client {
	t.Helper()
	c, err := admin.New(weir.ClientConfig{URL: "https://example.test", Tokens: token{}, HTTP: &http.Client{Transport: f}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func read(t *testing.T, r *http.Request) string {
	t.Helper()
	if r.Body == nil {
		return ""
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAdminRoutes(t *testing.T) {
	ctx := t.Context()
	expect := func(route string, status int, response string, hasBody bool) *admin.Client {
		t.Helper()
		calls := 0
		t.Cleanup(func() {
			if calls != 1 {
				t.Errorf("%s: %d calls", route, calls)
			}
		})
		return client(t, func(r *http.Request) (int, string) {
			calls++
			if got := r.Method + " " + strings.TrimPrefix(r.URL.RequestURI(), "/weir/v1/admin/"); got != route {
				t.Errorf("got %s, want %s", got, route)
			}
			if r.Header.Get("Authorization") != "Bearer admin-test" || r.Header.Get("Accept") != "application/json" {
				t.Errorf("%s: missing session or JSON accept", route)
			}
			if (read(t, r) != "") != hasBody || (r.Header.Get("Content-Type") == "application/json") != hasBody {
				t.Errorf("%s: wrong request body or content type", route)
			}
			return status, response
		})
	}
	ok := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(expect("GET apps", 200, `{"apps":[]}`, false).ListApplications(ctx, admin.PageQuery{}))
	ok(expect("GET apps/id", 200, `{"ok":true,"id":"result"}`, false).GetApplication(ctx, "id"))
	ok(expect("POST apps", 201, `{"ok":true,"id":"result"}`, true).CreateApplication(ctx, admin.ApplicationChange{}))
	ok(expect("PATCH apps/id", 200, `{"ok":true,"id":"result"}`, true).UpdateApplication(ctx, "id", admin.ApplicationChange{}))
	ok(nil, expect("DELETE apps/id", 204, ``, false).DeleteApplication(ctx, "id"))
	ok(expect("GET projects", 200, `{"projects":[]}`, false).ListProjects(ctx, admin.PageQuery{}))
	ok(expect("GET projects/id", 200, `{"ok":true,"id":"result"}`, false).GetProject(ctx, "id"))
	ok(expect("POST projects", 201, `{"ok":true,"id":"result"}`, true).CreateProject(ctx, admin.CreateProjectRequest{}))
	ok(expect("PATCH projects/id", 200, `{"ok":true,"id":"result"}`, true).UpdateProject(ctx, "id", admin.ProjectPatch{}))
	ok(nil, expect("DELETE projects/id", 204, ``, false).DeleteProject(ctx, "id"))
	ok(expect("GET keys", 200, `{"keys":[]}`, false).ListKeys(ctx, admin.KeyQuery{}))
	ok(expect("GET keys/id", 200, `{"ok":true,"id":"result"}`, false).GetKey(ctx, "id"))
	ok(expect("POST keys", 201, `{"key":"one-time","record":{"id":"result"}}`, true).CreateKey(ctx, admin.CreateKeyRequest{}))
	ok(expect("PATCH keys/id", 200, `{"ok":true,"id":"result"}`, true).UpdateKey(ctx, "id", admin.KeyPatch{}))
	ok(nil, expect("DELETE keys/id", 204, ``, false).DeleteKey(ctx, "id"))
	ok(expect("GET members", 200, `{"members":[]}`, false).ListMembers(ctx, admin.PageQuery{}))
	ok(expect("GET members/id", 200, `{"ok":true,"id":"result"}`, false).GetMember(ctx, "id"))
	ok(expect("POST members", 201, `{"ok":true,"id":"result"}`, true).CreateMember(ctx, admin.CreateMemberRequest{}))
	ok(expect("PATCH members/id", 200, `{"ok":true,"id":"result"}`, true).UpdateMember(ctx, "id", admin.MemberPatch{}))
	ok(nil, expect("DELETE members/id", 204, ``, false).DeleteMember(ctx, "id"))
	ok(expect("GET providers", 200, `{"providers":[]}`, false).ListProviders(ctx, admin.PageQuery{}))
	ok(expect("GET providers/id", 200, `{"ok":true,"id":"result"}`, false).GetProvider(ctx, "id"))
	ok(expect("POST providers", 201, `{"ok":true,"id":"result"}`, true).CreateProvider(ctx, admin.CreateProviderRequest{}))
	ok(expect("PATCH providers/id", 200, `{"ok":true,"id":"result"}`, true).UpdateProvider(ctx, "id", admin.ProviderPatch{}))
	ok(nil, expect("DELETE providers/id", 204, ``, false).DeleteProvider(ctx, "id"))
	ok(expect("GET proxies", 200, `{"proxies":[]}`, false).ListProxies(ctx))
	ok(expect("GET proxies/id", 200, `{"ok":true,"id":"result"}`, false).GetProxy(ctx, "id"))
	ok(expect("POST proxies", 201, `{"ok":true,"id":"result"}`, true).CreateProxy(ctx, admin.CreateProxyRequest{}))
	ok(expect("PATCH proxies/id", 200, `{"ok":true,"id":"result"}`, true).UpdateProxy(ctx, "id", admin.ProxyPatch{}))
	ok(nil, expect("DELETE proxies/id", 204, ``, false).DeleteProxy(ctx, "id"))
	ok(expect("GET providers/provider/credentials", 200, `{"credentials":[]}`, false).ListCredentials(ctx, "provider"))
	ok(expect("GET providers/provider/credentials/id", 200, `{"ok":true,"id":"result"}`, false).GetCredential(ctx, "provider", "id"))
	ok(expect("POST providers/provider/credentials", 201, `{"ok":true,"id":"result"}`, true).CreateCredential(ctx, "provider", admin.CredentialChange{}))
	ok(expect("PATCH providers/provider/credentials/id", 200, `{"ok":true,"id":"result"}`, true).UpdateCredential(ctx, "provider", "id", admin.CredentialChange{}))
	ok(nil, expect("DELETE providers/provider/credentials/id", 204, ``, false).DeleteCredential(ctx, "provider", "id"))
	ok(expect("GET routes", 200, `{"routes":[]}`, false).ListRoutes(ctx, admin.PageQuery{}))
	ok(expect("GET routes/id", 200, `{"ok":true,"id":"result"}`, false).GetRoute(ctx, "id"))
	ok(expect("POST routes", 201, `{"ok":true,"id":"result"}`, true).CreateRoute(ctx, admin.CreateRouteRequest{}))
	ok(expect("PATCH routes/id", 200, `{"ok":true,"id":"result"}`, true).UpdateRoute(ctx, "id", admin.RoutePatch{}))
	ok(nil, expect("DELETE routes/id", 204, ``, false).DeleteRoute(ctx, "id"))
	ok(expect("GET safety-policies", 200, `{"policies":[]}`, false).ListPolicies(ctx, admin.PageQuery{}))
	ok(expect("GET safety-policies/id", 200, `{"ok":true,"id":"result"}`, false).GetPolicy(ctx, "id"))
	ok(expect("POST safety-policies", 201, `{"ok":true,"id":"result"}`, true).CreatePolicy(ctx, admin.CreatePolicyRequest{}))
	ok(expect("PATCH safety-policies/id", 200, `{"ok":true,"id":"result"}`, true).UpdatePolicy(ctx, "id", admin.PolicyPatch{}))
	ok(nil, expect("DELETE safety-policies/id", 204, ``, false).DeletePolicy(ctx, "id"))
	ok(expect("GET alerts", 200, `{"endpoints":[]}`, false).ListAlerts(ctx, admin.PageQuery{}))
	ok(expect("GET alerts/id", 200, `{"ok":true,"id":"result"}`, false).GetAlert(ctx, "id"))
	ok(expect("POST alerts", 201, `{"ok":true,"id":"result"}`, true).CreateAlert(ctx, admin.CreateAlertRequest{}))
	ok(expect("PATCH alerts/id", 200, `{"ok":true,"id":"result"}`, true).UpdateAlert(ctx, "id", admin.AlertPatch{}))
	ok(nil, expect("DELETE alerts/id", 204, ``, false).DeleteAlert(ctx, "id"))
	ok(expect("GET mcp-servers", 200, `{"servers":[]}`, false).ListMCPServers(ctx, admin.PageQuery{}))
	ok(expect("GET mcp-servers/id", 200, `{"ok":true,"id":"result"}`, false).GetMCPServer(ctx, "id"))
	ok(expect("POST mcp-servers", 201, `{"ok":true,"id":"result"}`, true).CreateMCPServer(ctx, admin.CreateMCPServerRequest{}))
	ok(expect("PATCH mcp-servers/id", 200, `{"ok":true,"id":"result"}`, true).UpdateMCPServer(ctx, "id", admin.MCPServerPatch{}))
	ok(nil, expect("DELETE mcp-servers/id", 204, ``, false).DeleteMCPServer(ctx, "id"))
	ok(expect("POST members/id/readmit", 200, `{"ok":true,"id":"result"}`, true).ReadmitMember(ctx, "id"))
	ok(expect("GET budgets", 200, `{"budgets":[]}`, false).ListBudgets(ctx, admin.PageQuery{}))
	ok(expect("GET budgets/subject", 200, `{"ok":true,"id":"result"}`, false).GetBudget(ctx, "subject"))
	ok(expect("PUT budgets/subject", 200, `{"ok":true,"id":"result"}`, true).PutBudget(ctx, "subject", admin.BudgetRequest{}))
	ok(nil, expect("DELETE budgets/subject", 204, ``, false).DeleteBudget(ctx, "subject"))
	ok(expect("POST providers/id/test", 200, `{"results":[]}`, true).TestProvider(ctx, "id", admin.ProviderTest{}))
	ok(expect("GET providers/id/models/upstream?credential=credential", 200, `{"models":[]}`, false).UpstreamModels(ctx, "id", "credential"))
	ok(expect("GET providers/id/quota", 200, `{"quotas":[]}`, false).ProviderQuota(ctx, "id"))
	ok(expect("POST providers/id/quota/refresh", 200, `{"quotas":[]}`, false).RefreshQuota(ctx, "id"))
	ok(expect("GET quota", 200, `{"quotas":[]}`, false).AllQuotas(ctx))
	ok(expect("POST proxies/test", 200, `{"ok":true,"id":"result"}`, true).TestNewProxy(ctx, admin.CreateProxyRequest{}))
	ok(expect("POST proxies/id/test", 200, `{"ok":true,"id":"result"}`, false).TestProxy(ctx, "id"))
	ok(expect("POST providers/id/oauth/start", 200, `{"ok":true,"id":"result"}`, true).StartOAuth(ctx, "id", admin.OAuthStart{}))
	ok(expect("POST providers/id/oauth/complete", 201, `{"ok":true,"id":"result"}`, true).CompleteOAuth(ctx, "id", admin.OAuthComplete{}))
	ok(expect("GET presets", 200, `{"presets":[]}`, false).ListPresets(ctx))
	ok(expect("GET presets/models?preset=preset", 200, `{"models":[]}`, false).PresetModels(ctx, "preset"))
	ok(expect("POST presets/routes", 200, `{"ok":true,"id":"result"}`, true).ApplyPresets(ctx, admin.ApplyPresetsRequest{}))
	ok(expect("GET routes/id/status", 200, `{"ok":true,"id":"result"}`, false).RouteStatus(ctx, "id"))
	ok(expect("GET models", 200, `{"models":[]}`, false).ListModels(ctx, admin.PageQuery{}))
	ok(expect("GET models/unpriced", 200, `{"targets":[]}`, false).UnpricedModels(ctx))
	ok(expect("PUT models/name", 200, `{"ok":true,"id":"result"}`, true).PutModel(ctx, "name", admin.ModelSettings{}))
	ok(expect("PATCH models/name", 200, `{"ok":true,"id":"result"}`, true).UpdateModel(ctx, "name", admin.ModelPatch{}))
	ok(nil, expect("DELETE models/name", 204, ``, false).DeleteModel(ctx, "name"))
	ok(expect("GET catalog", 200, `{"ok":true,"id":"result"}`, false).CatalogStatus(ctx))
	ok(expect("POST catalog/sync", 200, `{"sources":[]}`, false).SyncCatalog(ctx))
	ok(expect("GET catalog/models/name", 200, `{"ok":true,"id":"result"}`, false).CatalogModel(ctx, "name"))
	ok(expect("POST alerts/id/test", 200, `{"ok":true,"id":"result"}`, false).TestAlert(ctx, "id"))
	ok(expect("POST safety-policies/id/test", 200, `{"ok":true,"id":"result"}`, true).TestPolicy(ctx, "id", admin.PolicyTest{}))
	ok(expect("GET mcp-servers/id/tools", 200, `{"ok":true,"id":"result"}`, false).MCPTools(ctx, "id"))
	ok(expect("POST mcp-servers/id/refresh", 200, `{"ok":true,"id":"result"}`, false).RefreshMCPTools(ctx, "id"))
	ok(expect("GET mcp-servers/id/grants", 200, `{"grants":[]}`, false).ListMCPGrants(ctx, "id"))
	ok(expect("PUT mcp-servers/id/grants/app", 200, `{"ok":true,"id":"result"}`, true).PutMCPGrant(ctx, "id", "app", admin.MCPGrantRequest{}))
	ok(nil, expect("DELETE mcp-servers/id/grants/app", 204, ``, false).DeleteMCPGrant(ctx, "id", "app"))
	ok(expect("GET mcp-calls", 200, `{"calls":[]}`, false).ListMCPCalls(ctx, admin.MCPCallQuery{}))
	ok(expect("GET status", 200, `{"ok":true,"id":"result"}`, false).Status(ctx))
	ok(expect("GET gateways", 200, `{"ok":true,"id":"result"}`, false).GatewayStatus(ctx))
	ok(nil, expect("POST gateways/publish", 200, `{"ok":true,"id":"result"}`, true).PublishGateway(ctx, admin.PublishRequest{}))
	ok(nil, expect("POST gateways/rollback", 200, `{"ok":true,"id":"result"}`, true).RollbackGateway(ctx, admin.RollbackRequest{}))
	ok(nil, expect("POST gateways/drain", 200, `{"ok":true,"id":"result"}`, true).DrainGateway(ctx, admin.DrainRequest{}))
	ok(expect("GET usage", 200, `{"ok":true,"id":"result"}`, false).Usage(ctx, admin.UsageQuery{}))
	ok(expect("GET usage/recent", 200, `{"requests":[]}`, false).RecentUsage(ctx, admin.RecentUsageQuery{}))
	ok(expect("GET audit", 200, `{"entries":[]}`, false).AuditLog(ctx, admin.AuditQuery{}))
	ok(expect("GET capacity", 200, `{"ok":true,"id":"result"}`, false).Capacity(ctx))
	ok(expect("GET routing/recent?route=route", 200, `{"ok":true,"id":"result"}`, false).RecentRouting(ctx, "route"))
}
