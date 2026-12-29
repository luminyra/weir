// Package admin serves weir's management API under /weir/v1: members,
// projects, keys, providers, routes, model prices, budgets, usage and the
// audit log for admin keys, and a member's own keys, usage and budgets for
// every key. Its handlers decode a request, call an application service
// and reply; the services audit each change and make every instance
// reload.
package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/alerting"
	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/budgets"
	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/application/safety"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Prefix is the path prefix of the API.
const Prefix = "/weir/v1/"

// API serves the management API.
type API struct {
	mode    string
	claude  ClaudeFlow
	chatGPT ChatGPTFlow
	grok    GrokFlow
	ward    *WardSignIn
	svc     Services
	auth    Authenticator
	tokens  Tokens
	now     func() time.Time
	mux     *http.ServeMux
}

// Authenticator checks the key a request carries. It returns
// [inference.ErrUnavailable] when keys cannot be checked.
// *gateway.Gateway implements it.
type Authenticator interface {
	Authenticate(r *http.Request) (*inference.Principal, error)
}

// Tokens signs in the users of ward access tokens. *identity.Service
// implements it.
type Tokens interface {
	// Authenticate returns the principal of a token. Its errors match
	// seal.ErrUnauthenticated, identity.ErrForbidden or
	// inference.ErrUnavailable.
	Authenticate(ctx context.Context, token string) (*inference.Principal, error)
}

// Services are the application services the API calls.
type Services struct {
	Gateways    *gateways.Service
	AppCommands *apps.Commands
	AppQueries  apps.Queries
	Keys        *apps.Keys
	Members     *members.Service
	Providers   *providers.Service
	Routes      *routes.Service
	Budgets     *budgets.Service
	Alerts      *alerting.Endpoints
	Safety      *safety.Policies
	MCP         *mcp.Servers
	Reports     *reports.Service
}

// Options configure an [API].
type Options struct {
	Mode string
	Services
	Auth Authenticator
	// Tokens, when set, takes ward access tokens besides keys.
	Tokens Tokens
	// Ward is where the console signs members in, when Tokens is set.
	Ward    *WardSignIn
	Claude  ClaudeFlow
	ChatGPT ChatGPTFlow
	Grok    GrokFlow
}

// WardSignIn is where the console sends members to sign in: ward's issuer
// and the console's app there, an OpenID Connect public client.
type WardSignIn struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
}

type ClaudeFlow interface {
	Begin(context.Context, uuid.UUID, uuid.UUID, string) (string, error)
	Complete(context.Context, uuid.UUID, uuid.UUID, string) (upstream.OAuthGrant, error)
}

// GrokFlow links Grok subscriptions by device authorization, through the
// named provider's egress.
type GrokFlow interface {
	Begin(ctx context.Context, owner, provider uuid.UUID, name string) (upstream.DeviceAuthorization, error)
	Complete(ctx context.Context, owner, provider uuid.UUID, name string) (upstream.OAuthGrant, error)
}

type ChatGPTFlow interface {
	Begin(owner, provider uuid.UUID) (string, error)
	Complete(ctx context.Context, owner, provider uuid.UUID, callback string) (upstream.OAuthGrant, error)
}

// New returns the API.
func New(o Options) *API {
	a := &API{mode: o.Mode, svc: o.Services, auth: o.Auth, tokens: o.Tokens, now: time.Now, claude: o.Claude, chatGPT: o.ChatGPT, grok: o.Grok, ward: o.Ward}
	m := http.NewServeMux()
	a.mux = m
	admin := func(pattern string, h handler) { m.Handle(pattern, a.wrap(h, asAdmin)) }
	self := func(pattern string, h handler) { m.Handle(pattern, a.wrap(h, asMember)) }

	m.Handle("GET /weir/v1/auth/methods", trans.HandlerFunc(a.signInMethods))
	self("GET /weir/v1/me", a.me)
	self("PATCH /weir/v1/me", a.updateMe)
	self("GET /weir/v1/me/keys", a.myKeys)
	self("POST /weir/v1/me/keys", a.createMyKey)
	self("GET /weir/v1/me/key-options", a.myKeyOptions)
	self("DELETE /weir/v1/me/keys/{id}", a.revokeMyKey)
	self("GET /weir/v1/me/usage", a.myUsage)
	self("GET /weir/v1/me/end-users/usage", a.endUserUsage)
	self("GET /weir/v1/me/budgets", a.myBudgets)

	m.Handle("GET /weir/v1/app/usage", a.wrap(a.appUsage, asUsageReader))
	m.Handle("GET /weir/v1/app/costs/{trace_id}", a.wrap(a.appCosts, asUsageReader))

	for _, method := range []string{"GET", "POST"} {
		admin(method+" /weir/v1/admin/apps", a.applications)
	}
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		admin(method+" /weir/v1/admin/apps/{id}", a.applications)
	}
	admin("GET /weir/v1/admin/status", a.status)
	admin("GET /weir/v1/admin/gateways", a.gatewayStatus)
	admin("POST /weir/v1/admin/gateways/publish", a.publishGateway)
	admin("POST /weir/v1/admin/gateways/rollback", a.rollbackGateway)
	admin("POST /weir/v1/admin/gateways/drain", a.drainGateway)
	admin("GET /weir/v1/admin/keys", a.listKeys)
	admin("POST /weir/v1/admin/keys", a.createKey)
	admin("GET /weir/v1/admin/keys/{id}", a.getKey)
	admin("PATCH /weir/v1/admin/keys/{id}", a.updateKey)
	admin("DELETE /weir/v1/admin/keys/{id}", a.deleteKey)

	admin("GET /weir/v1/admin/usage", a.usageSummary)
	admin("GET /weir/v1/admin/usage/recent", a.recentUsage)
	admin("GET /weir/v1/admin/audit", a.auditLog)
	admin("GET /weir/v1/admin/capacity", a.capacity)
	admin("GET /weir/v1/admin/routing/recent", a.recentRouting)
	admin("GET /weir/v1/admin/presets", a.presets)
	admin("GET /weir/v1/admin/presets/models", a.presetModels)
	admin("POST /weir/v1/admin/presets/routes", a.applyPresets)

	admin("GET /weir/v1/admin/members", a.listMembers)
	admin("POST /weir/v1/admin/members", a.createMember)
	admin("GET /weir/v1/admin/members/{id}", a.getMember)
	admin("PATCH /weir/v1/admin/members/{id}", a.updateMember)
	admin("DELETE /weir/v1/admin/members/{id}", a.deleteMember)
	admin("POST /weir/v1/admin/members/{id}/readmit", a.readmitMember)

	admin("GET /weir/v1/admin/projects", a.listProjects)
	admin("POST /weir/v1/admin/projects", a.createProject)
	admin("GET /weir/v1/admin/projects/{id}", a.getProject)
	admin("PATCH /weir/v1/admin/projects/{id}", a.updateProject)
	admin("DELETE /weir/v1/admin/projects/{id}", a.deleteProject)

	admin("GET /weir/v1/admin/providers", a.listProviders)
	admin("POST /weir/v1/admin/providers", a.createProvider)
	admin("GET /weir/v1/admin/providers/{id}", a.getProvider)
	admin("PATCH /weir/v1/admin/providers/{id}", a.updateProvider)
	admin("DELETE /weir/v1/admin/providers/{id}", a.deleteProvider)
	admin("POST /weir/v1/admin/providers/{id}/test", a.testProvider)
	admin("GET /weir/v1/admin/providers/{id}/models/upstream", a.upstreamModels)
	admin("GET /weir/v1/admin/providers/{id}/quota", a.providerQuota)
	admin("POST /weir/v1/admin/providers/{id}/quota/refresh", a.refreshQuota)
	admin("GET /weir/v1/admin/quota", a.allQuotas)
	admin("GET /weir/v1/admin/providers/{id}/credentials", a.listCredentials)
	admin("POST /weir/v1/admin/providers/{id}/credentials", a.createCredential)
	admin("POST /weir/v1/admin/providers/{id}/oauth/start", a.startOAuth)
	admin("POST /weir/v1/admin/providers/{id}/oauth/complete", a.completeOAuth)
	admin("GET /weir/v1/admin/providers/{id}/credentials/{cred}", a.getCredential)
	admin("PATCH /weir/v1/admin/providers/{id}/credentials/{cred}", a.updateCredential)
	admin("DELETE /weir/v1/admin/providers/{id}/credentials/{cred}", a.deleteCredential)

	admin("GET /weir/v1/admin/proxies", a.listProxies)
	admin("POST /weir/v1/admin/proxies", a.createProxy)
	admin("POST /weir/v1/admin/proxies/test", a.testNewProxy)
	admin("GET /weir/v1/admin/proxies/{id}", a.getProxy)
	admin("PATCH /weir/v1/admin/proxies/{id}", a.updateProxy)
	admin("DELETE /weir/v1/admin/proxies/{id}", a.deleteProxy)
	admin("POST /weir/v1/admin/proxies/{id}/test", a.testProxy)

	admin("GET /weir/v1/admin/routes", a.listRoutes)
	admin("POST /weir/v1/admin/routes", a.createRoute)
	admin("GET /weir/v1/admin/routes/{id}", a.getRoute)
	admin("GET /weir/v1/admin/routes/{id}/status", a.routeStatus)
	admin("PATCH /weir/v1/admin/routes/{id}", a.updateRoute)
	admin("DELETE /weir/v1/admin/routes/{id}", a.deleteRoute)

	admin("GET /weir/v1/admin/models", a.listModels)
	admin("GET /weir/v1/admin/models/unpriced", a.unpricedModels)
	admin("PUT /weir/v1/admin/models/{name}", a.putModel)
	admin("PATCH /weir/v1/admin/models/{name}", a.patchModel)
	admin("DELETE /weir/v1/admin/models/{name}", a.deleteModel)

	admin("GET /weir/v1/admin/catalog", a.catalogStatus)
	admin("POST /weir/v1/admin/catalog/sync", a.syncCatalog)
	admin("GET /weir/v1/admin/catalog/models/{name}", a.catalogModel)

	admin("GET /weir/v1/admin/budgets", a.listBudgets)
	admin("GET /weir/v1/admin/budgets/{subject}", a.getBudget)
	admin("PUT /weir/v1/admin/budgets/{subject}", a.putBudget)
	admin("DELETE /weir/v1/admin/budgets/{subject}", a.deleteBudget)

	admin("GET /weir/v1/admin/alerts", a.listAlerts)
	admin("POST /weir/v1/admin/alerts", a.createAlert)
	admin("GET /weir/v1/admin/alerts/{id}", a.getAlert)
	admin("PATCH /weir/v1/admin/alerts/{id}", a.updateAlert)
	admin("DELETE /weir/v1/admin/alerts/{id}", a.deleteAlert)
	admin("POST /weir/v1/admin/alerts/{id}/test", a.testAlert)

	admin("GET /weir/v1/admin/safety-policies", a.listPolicies)
	admin("POST /weir/v1/admin/safety-policies", a.createPolicy)
	admin("GET /weir/v1/admin/safety-policies/{id}", a.getPolicy)
	admin("PATCH /weir/v1/admin/safety-policies/{id}", a.updatePolicy)
	admin("DELETE /weir/v1/admin/safety-policies/{id}", a.deletePolicy)
	admin("POST /weir/v1/admin/safety-policies/{id}/test", a.testPolicy)

	admin("GET /weir/v1/admin/mcp-servers", a.listMCPServers)
	admin("POST /weir/v1/admin/mcp-servers", a.createMCPServer)
	admin("GET /weir/v1/admin/mcp-servers/{id}", a.getMCPServer)
	admin("PATCH /weir/v1/admin/mcp-servers/{id}", a.updateMCPServer)
	admin("DELETE /weir/v1/admin/mcp-servers/{id}", a.deleteMCPServer)
	admin("GET /weir/v1/admin/mcp-servers/{id}/tools", a.mcpTools)
	admin("POST /weir/v1/admin/mcp-servers/{id}/refresh", a.mcpTools)
	admin("GET /weir/v1/admin/mcp-servers/{id}/grants", a.listMCPGrants)
	admin("PUT /weir/v1/admin/mcp-servers/{id}/grants/{app}", a.putMCPGrant)
	admin("DELETE /weir/v1/admin/mcp-servers/{id}/grants/{app}", a.deleteMCPGrant)
	admin("GET /weir/v1/admin/mcp-calls", a.listMCPCalls)

	return a
}

// signInMethods tells the console, before anyone has signed in, how weir
// signs members in besides keys. weir has no passwords; the standalone
// console offers a password form unless password is false.
func (a *API) signInMethods(w http.ResponseWriter, _ *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusOK, map[string]any{"password": false, "ward": a.ward})
}

// ServeHTTP serves the API.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.mux.ServeHTTP(w, r) }

type handler func(w http.ResponseWriter, r *http.Request, p *inference.Principal) error

// The rights a route asks for. Each returns why a principal lacks it, or
// nothing.
func asAdmin(p *inference.Principal) string {
	if !p.IsAdmin() {
		return "this key may not use the admin API"
	}
	return ""
}

func asMember(p *inference.Principal) string {
	if p.Member.ID == (uuid.UUID{}) {
		return "this token may only read the usage of its application"
	}
	return ""
}

func asUsageReader(p *inference.Principal) string {
	if !p.IsAdmin() && !p.ReadsUsage {
		return "this token may not read the usage of an application"
	}
	return ""
}

func (a *API) wrap(h handler, lacks func(*inference.Principal) string) http.Handler {
	return trans.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		// The server span and its metrics take the pattern's route.
		_, route, _ := strings.Cut(r.Pattern, " ")
		telemetry.SetHTTPRoute(r, route)
		p, err := a.authenticate(r)
		switch {
		case errors.Is(err, identity.ErrForbidden):
			return errs.Wrap(err, "authenticate", trans.Status(trans.PermissionDenied), errs.Public.Attr(err.Error()))
		case errors.Is(err, inference.ErrUnavailable):
			return errs.Wrap(err, "authenticate", trans.Status(trans.Unavailable), errs.Public.Attr("keys cannot be checked right now"))
		case err != nil:
			w.Header().Set("WWW-Authenticate", "Bearer")
			return errs.Wrap(seal.ErrUnauthenticated, "authenticate", trans.Status(trans.Unauthenticated), errs.Public.Attr("invalid API key or token"))
		}
		if why := lacks(p); why != "" {
			return errs.New("not allowed", trans.Status(trans.PermissionDenied), errs.Public.Attr(why))
		}
		return h(w, r, p)
	})
}

// authenticate checks the request's key, or its ward access token when
// ward signs members in: a bearer token that is a JWT.
func (a *API) authenticate(r *http.Request) (*inference.Principal, error) {
	if a.tokens != nil {
		if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && strings.Count(token, ".") == 2 {
			return a.tokens.Authenticate(r.Context(), strings.TrimSpace(token))
		}
	}
	return a.auth.Authenticate(r)
}

// fail maps domain errors to API errors.
func fail(err error) error {
	fe, isField := errors.AsType[*domain.FieldError](err)
	switch {
	case err == nil:
		return nil
	case isField:
		return errs.Wrap(err, "invalid", trans.Status(trans.InvalidArgument), errs.Public.Attr(fe.Error()))
	case errors.Is(err, domain.ErrNotFound):
		return errs.Wrap(err, "not found", trans.Status(trans.NotFound), errs.Public.Attr("not found"))
	case errors.Is(err, domain.ErrConflict):
		return errs.Wrap(err, "conflict", trans.Status(trans.AlreadyExists), errs.Public.Attr("a record with that name already exists"))
	case errors.Is(err, domain.ErrInvalid):
		return errs.Wrap(err, "invalid", trans.Status(trans.InvalidArgument), errs.Public.Attr(err.Error()))
	}
	return err
}

// actorOf returns who acts with a principal.
func actorOf(p *inference.Principal) access.Actor {
	return access.Actor{Member: p.Member.ID, Name: p.Member.Name, Key: p.Key.ID, Application: p.Key.ApplicationID, Admin: p.IsAdmin()}
}
