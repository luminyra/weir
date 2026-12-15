// Package admin serves weir's management API under /weir/v1: members,
// projects, keys, providers, routes, model prices, budgets, usage and the
// audit log for admin keys, and a member's own keys, usage and budgets for
// every key. Each change is audited and makes every instance reload.
package admin

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/errs"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/trans"
	"github.com/luminyra/weir/internal/adapter/catalog"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/application/alerting"
	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/budgets"
	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/port/gateway"
)

// Prefix is the path prefix of the API.
const Prefix = "/weir/v1/"

// API serves the management API.
type API struct {
	private     *PrivateControl
	appKeys     apps.Keys
	appCommands apps.Commands
	appQueries  apps.Queries
	store       *store.Store
	changes     *changes.Service
	members     *members.Service
	providers   *providers.Service
	routes      *routes.Service
	budgets     *budgets.Service
	gw          *gateway.Gateway
	tracker     *budget.Tracker
	reload      func(context.Context) error
	logger      *slog.Logger
	now         func() time.Time
	mux         *http.ServeMux
	client      *http.Client
	alerts      *alerting.Endpoints
	prices      *pricing.Prices
	catalog     *catalog.Catalog
	// syncCatalogFn syncs the catalogs at once; nil when there is none.
	syncCatalogFn func(context.Context) ([]catalog.Report, error)
	readQuota     func(ctx context.Context, provider string) []upstream.Quota
}

// Alerts queues alerts and tests alert endpoints. *alerts.Notifier
// implements it.
type Alerts interface {
	Emit(ctx context.Context, e alert.Event) error
	SendTest(ctx context.Context, ep alert.Endpoint) error
}

// PrivateControl authorizes only the local operator and limits the available
// management resources to the capabilities of a private workspace.
type PrivateControl struct {
	Authorize    func(*http.Request) bool
	Owner        access.Member
	BootstrapKey string
}

// Options configure an [API].
type Options struct {
	Private     *PrivateControl
	TrustedWard func(string, string) bool
	Store       *store.Store
	Gateway     *gateway.Gateway
	// Tracker reads spending for budget endpoints; nil when budgets are
	// off.
	Tracker *budget.Tracker
	// Reload applies the database configuration in this process after a
	// change; other processes reload on the notification.
	Reload func(context.Context) error
	Logger *slog.Logger
	// Client sends provider tests; nil uses each provider's client.
	Client *http.Client
	// Alerts sends alerts; nil when alerts are off.
	Alerts Alerts
	// Prices and Catalog show what weir knows of a model; either may be
	// nil.
	Prices  *pricing.Prices
	Catalog *catalog.Catalog
	// Routes runs the route, model and catalog use cases; nil builds one
	// from the store, the gateway, Prices, Catalog and SyncCatalog.
	Routes *routes.Service
	// SyncCatalog syncs the model catalogs at once.
	SyncCatalog func(context.Context) ([]catalog.Report, error)
	// ReadQuota reads a provider's quotas at once; nil refuses.
	ReadQuota func(ctx context.Context, provider string) []upstream.Quota
}

// New returns the API.
func New(o Options) *API {
	a := &API{
		private:     o.Private,
		appCommands: apps.Commands{Repository: o.Store, TrustedWard: o.TrustedWard},
		appQueries:  apps.Queries{Reader: o.Store},
		changes:     &changes.Service{Store: o.Store, Reload: o.Reload, Logger: o.Logger},
		store:       o.Store, gw: o.Gateway, tracker: o.Tracker, reload: o.Reload, logger: o.Logger, now: time.Now, client: o.Client,
		prices: o.Prices, catalog: o.Catalog, syncCatalogFn: o.SyncCatalog, readQuota: o.ReadQuota}
	if a.logger == nil {
		a.logger = slog.Default()
	}
	a.members = &members.Service{Repo: o.Store, Keys: o.Gateway, Changes: a.changes}
	sender := &alerting.Sender{Notifier: o.Alerts, Logger: a.logger}
	a.alerts = &alerting.Endpoints{Repo: o.Store, Sender: sender, Changes: a.changes}
	a.providers = &providers.Service{Repo: o.Store, Endpoints: provider.Resolver{}, Runtime: o.Gateway, Alerts: sender,
		Changes: a.changes, Client: o.Client}
	if o.ReadQuota != nil {
		a.providers.Quota = quotaReader(o.ReadQuota)
	}
	a.routes = o.Routes
	if a.routes == nil {
		a.routes = a.newRoutes(o)
	}
	a.budgets = &budgets.Service{Repo: o.Store, Directory: a.members, Changes: a.changes}
	if o.Tracker != nil {
		a.budgets.Tracker = o.Tracker
	}
	a.appKeys = apps.Keys{Repository: o.Store, Directory: a.members, Cache: o.Gateway, Prefix: gateway.KeyPrefix}
	m := http.NewServeMux()
	a.mux = m
	admin := func(pattern string, h handler) { m.Handle(pattern, a.wrap(h, true)) }
	self := func(pattern string, h handler) { m.Handle(pattern, a.wrap(h, false)) }

	self("GET /weir/v1/me", a.me)
	self("GET /weir/v1/me/keys", a.myKeys)
	self("GET /weir/v1/me/usage", a.myUsage)
	self("GET /weir/v1/me/budgets", a.myBudgets)

	for _, method := range []string{"GET", "POST"} {
		admin(method+" /weir/v1/admin/apps", a.applications)
	}
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		admin(method+" /weir/v1/admin/apps/{id}", a.applications)
	}
	admin("GET /weir/v1/admin/status", a.status)
	admin("GET /weir/v1/admin/keys", a.listKeys)
	admin("POST /weir/v1/admin/keys", a.createKey)
	admin("GET /weir/v1/admin/keys/{id}", a.getKey)
	admin("PATCH /weir/v1/admin/keys/{id}", a.updateKey)
	admin("DELETE /weir/v1/admin/keys/{id}", a.deleteKey)

	admin("GET /weir/v1/admin/usage", a.usageSummary)
	admin("GET /weir/v1/admin/usage/recent", a.recentUsage)
	admin("GET /weir/v1/admin/audit", a.auditLog)
	if o.Private != nil {
		return a
	}
	admin("GET /weir/v1/admin/presets", a.presets)

	admin("GET /weir/v1/admin/members", a.listMembers)
	admin("POST /weir/v1/admin/members", a.createMember)
	admin("GET /weir/v1/admin/members/{id}", a.getMember)
	admin("PATCH /weir/v1/admin/members/{id}", a.updateMember)
	admin("DELETE /weir/v1/admin/members/{id}", a.deleteMember)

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
	admin("GET /weir/v1/admin/providers/{id}/quota", a.providerQuota)
	admin("POST /weir/v1/admin/providers/{id}/quota/refresh", a.refreshQuota)
	admin("GET /weir/v1/admin/quota", a.allQuotas)
	admin("GET /weir/v1/admin/providers/{id}/credentials", a.listCredentials)
	admin("POST /weir/v1/admin/providers/{id}/credentials", a.createCredential)
	admin("GET /weir/v1/admin/providers/{id}/credentials/{cred}", a.getCredential)
	admin("PATCH /weir/v1/admin/providers/{id}/credentials/{cred}", a.updateCredential)
	admin("DELETE /weir/v1/admin/providers/{id}/credentials/{cred}", a.deleteCredential)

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

	return a
}

// quotaReader reads quotas with a function.
type quotaReader func(ctx context.Context, provider string) []upstream.Quota

func (f quotaReader) ReadProvider(ctx context.Context, provider string) []upstream.Quota {
	return f(ctx, provider)
}

func (a *API) newRoutes(o Options) *routes.Service {
	r := &routes.Service{Repo: o.Store, Endpoints: provider.Resolver{}, Runtime: o.Gateway, Alerts: a.providers.Alerts, Changes: a.changes, Logger: a.logger}
	if o.Catalog != nil {
		r.Catalog = o.Catalog
	}
	if o.Prices != nil {
		r.Prices = o.Prices
	}
	if o.SyncCatalog != nil {
		r.Syncer = syncFunc(o.SyncCatalog)
	}
	return r
}

// syncFunc syncs the catalogs with a function.
type syncFunc func(context.Context) ([]catalog.Report, error)

func (f syncFunc) Sync(ctx context.Context, _ bool) ([]routes.SyncReport, error) { return f(ctx) }

// ServeHTTP serves the API.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.mux.ServeHTTP(w, r) }

type handler func(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error

func (a *API) wrap(h handler, adminOnly bool) http.Handler {
	return trans.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		// The server span and its metrics take the pattern's route.
		_, route, _ := strings.Cut(r.Pattern, " ")
		telemetry.SetHTTPRoute(r, route)
		if adminOnly && a.private != nil {
			if !a.private.Authorize(r) {
				return errs.New("invalid control key", trans.Status(trans.Unauthenticated), errs.Public.Attr("invalid control key"))
			}
			return h(w, r, &gateway.Principal{Member: a.private.Owner, Key: &access.Key{ID: "personal-control", MemberID: a.private.Owner.ID, ApplicationID: app.DefaultID}})
		}
		p, err := a.gw.Authenticate(r)
		switch {
		case errors.Is(err, gateway.ErrUnavailable):
			return errs.Wrap(err, "authenticate", trans.Status(trans.Unavailable), errs.Public.Attr("keys cannot be checked right now"))
		case err != nil:
			w.Header().Set("WWW-Authenticate", "Bearer")
			return errs.Wrap(seal.ErrUnauthenticated, "authenticate", trans.Status(trans.Unauthenticated), errs.Public.Attr("invalid API key"))
		case adminOnly && !p.IsAdmin():
			return errs.New("not an admin key", trans.Status(trans.PermissionDenied), errs.Public.Attr("this key may not use the admin API"))
		}
		return h(w, r, p)
	})
}

// fail maps domain errors to API errors.
func fail(err error) error {
	var fe *domain.FieldError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &fe):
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

func badRequest(msg string) error {
	return errs.New(msg, trans.Status(trans.InvalidArgument), errs.Public.Attr(msg))
}

const maxBody = 1 << 20

// readBody reads a JSON request body.
func readBody(r *http.Request) ([]byte, error) {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		return nil, errs.New("not JSON", trans.Status(trans.InvalidArgument), errs.Public.Attr("send application/json"))
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, badRequest("cannot read the request body")
	}
	if len(data) > maxBody {
		return nil, badRequest("request body too large")
	}
	if !jsontext.Value(data).IsValid() {
		return nil, badRequest("request body is not valid JSON")
	}
	return data, nil
}

// decode reads a JSON body into v; for PATCH, v holds the current record
// and the body's members replace its fields.
func decode(r *http.Request, v any) error {
	data, err := readBody(r)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	return nil
}

// jsonMembers lists the top-level members of a JSON object body.
func jsonMembers(data []byte) map[string]bool {
	var m map[string]jsontext.Value
	_ = json.Unmarshal(data, &m)
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// bodyPatch is a partial change in a JSON request body, read when it is
// first needed.
type bodyPatch struct {
	r    *http.Request
	data []byte
	err  error
	read bool
}

func (p *bodyPatch) body() ([]byte, error) {
	if !p.read {
		p.data, p.err = readBody(p.r)
		p.read = true
	}
	return p.data, p.err
}

// Fields lists the top-level members of the body.
func (p *bodyPatch) Fields() (map[string]bool, error) {
	data, err := p.body()
	if err != nil {
		return nil, err
	}
	return jsonMembers(data), nil
}

// Apply sets the body's members on v.
func (p *bodyPatch) Apply(v any) error {
	data, err := p.body()
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	return nil
}

func reply(w http.ResponseWriter, status int, v any) error { return trans.WriteJSON(w, status, v) }

// changed audits a change and makes every instance reload.
func (a *API) changed(ctx context.Context, p *gateway.Principal, action, resource, id string, detail map[string]any) {
	a.changes.Record(ctx, actorOf(p), action, resource, id, detail)
}

func parseID(s string) (uuid.UUID, bool) {
	id, err := uuid.Parse(s)
	return id, err == nil
}

// pageQuery reads limit and after, the cursor of the previous page.
func pageQuery(r *http.Request) (page.Query, error) {
	q := page.Query{After: r.URL.Query().Get("after")}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return q, badRequest("limit must be a positive number")
		}
		q.Limit = min(n, page.Max)
	}
	return q, nil
}

// replyPage writes a page as {name: items, "next": cursor}, without next
// on the last page.
func replyPage[T any](w http.ResponseWriter, name string, p page.Page[T]) error {
	body := map[string]any{name: p.Items}
	if p.Next != "" {
		body["next"] = p.Next
	}
	return reply(w, http.StatusOK, body)
}

// timeRange reads from and to, RFC 3339 or YYYY-MM-DD; the default is the
// last 30 days.
func (a *API) timeRange(r *http.Request) (time.Time, time.Time, error) {
	now := a.now()
	from, to := now.AddDate(0, 0, -30), now.Add(time.Minute)
	parse := func(name string, dst *time.Time) error {
		v := r.URL.Query().Get(name)
		if v == "" {
			return nil
		}
		for _, layout := range []string{time.RFC3339, time.DateOnly} {
			if t, err := time.Parse(layout, v); err == nil {
				*dst = t
				return nil
			}
		}
		return badRequest(name + " must be RFC 3339 or YYYY-MM-DD")
	}
	if err := parse("from", &from); err != nil {
		return from, to, err
	}
	if err := parse("to", &to); err != nil {
		return from, to, err
	}
	return from, to, nil
}
