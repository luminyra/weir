// Package alerts sends weir's alerts, such as a provider turned off or a
// budget nearly spent, to webhooks through hail's PostgreSQL queue: as
// Standard Webhooks JSON or as the message of a Feishu, WeCom, DingTalk or
// Slack bot, which hail/bot renders, signs and checks.
package alerts

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/alert"

	"github.com/luminyra/hail"
	"github.com/luminyra/hail/bot"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/trans"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// Table is the hail queue table of the deliveries.
const Table = "alert_deliveries"

// The alert types.
const (
	ProviderDisabled  = "provider.disabled"
	ProviderRecovered = "provider.recovered"
	// CredentialDisabled and CredentialRecovered concern one credential
	// of a provider's key pool.
	CredentialDisabled  = "credential.disabled"
	CredentialRecovered = "credential.recovered"
	BudgetThreshold     = "budget.threshold"
	KeyExpiring         = "key.expiring"
	CatalogChanged      = "catalog.changed"
	QuotaLow            = "provider.quota_low"
	BalanceLow          = "provider.balance_low"
	Test                = "alert.test"
)

// Event is one alert.
type Event struct {
	// Type is one of the alert types.
	Type string
	// Title is the headline the chat formats show. Empty means the
	// type's title.
	Title string
	// Text is a one-line summary for people, which the chat formats send.
	Text string
	// Severity colors the chat message. Empty means warning.
	Severity bot.Severity
	// Resolved marks an alert that something is fine again.
	Resolved bool
	// Data is the alert's detail, which the standard format sends.
	Data map[string]any
	// Once, when set, sends the alert only the first time an alert with
	// the same value is emitted, such as a budget threshold per window.
	Once string
}

// Store reads the alert endpoints and records the alerts sent once.
type Store interface {
	AlertEndpoints(ctx context.Context) ([]alert.Endpoint, error)
	AlertEndpoint(ctx context.Context, id uuid.UUID) (alert.Endpoint, error)
	ClaimAlert(ctx context.Context, key string) (bool, error)
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Config configures a [Notifier].
type Config struct {
	// Static are endpoints from the configuration file, in addition to
	// those in the database.
	Static []alert.Endpoint
	// AllowPrivateNetworks lets endpoints resolve to private, loopback and
	// link-local addresses, which are refused by default against
	// server-side request forgery.
	AllowPrivateNetworks bool
	// Lifetime is how long a failing delivery is retried. Zero means
	// hail's default, 72 hours.
	Lifetime time.Duration
	// TxOf finds the transaction a context carries.
	TxOf   func(context.Context) *sql.Tx
	Logger *slog.Logger
	// Client, when set, replaces the HTTP client; for tests.
	Client *http.Client
	// Telemetry, when set, traces each delivery in a trace of its own,
	// with a client span for its HTTP request.
	Telemetry *telemetry.Instruments
	now       func() time.Time
}

// Notifier renders alerts for each endpoint and queues them.
type Notifier struct {
	store      Store
	cfg        Config
	queue      *hail.Queue
	dispatcher *hail.Dispatcher
	sender     *bot.Sender
	tracer     trace.Tracer
}

// New returns a notifier that queues in db.
func New(db *sql.DB, st Store, cfg Config) (*Notifier, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	q, err := hail.NewQueue(db, hail.QueueConfig{Table: Table, TxOf: cfg.TxOf})
	if err != nil {
		return nil, err
	}
	n := &Notifier{store: st, cfg: cfg, queue: q, tracer: noop.NewTracerProvider().Tracer(""),
		sender: &bot.Sender{UserAgent: "weir", Client: cfg.Client, Now: cfg.now}}
	if cfg.Client == nil {
		n.sender.Client = client(cfg.AllowPrivateNetworks)
		if ins := cfg.Telemetry; ins != nil {
			n.sender.Client.Transport = ins.HTTPTransport(n.sender.Client.Transport)
		}
	}
	if cfg.Telemetry != nil {
		n.tracer = cfg.Telemetry.TracerProvider().Tracer(instrumentation)
	}
	n.dispatcher, err = hail.NewDispatcher(q, hail.ResolverFunc(n.resolve), hail.DispatcherConfig{
		Lifetime: cfg.Lifetime, Send: n.send, Logger: cfg.Logger,
		DeadLetter: func(ctx context.Context, e hail.Event, err error) error {
			cfg.Logger.WarnContext(ctx, "alert given up", slog.String("endpoint", e.Tenant), slog.String("type", e.Type), slog.Any("error", err))
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return n, nil
}

// instrumentation names the tracer of deliveries.
const instrumentation = "github.com/luminyra/weir"

// client is hail's own client: it follows no redirect and, unless private
// networks are allowed, refuses internal addresses.
func client(private bool) *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = hail.DefaultInFlight
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if private {
		return &http.Client{Transport: base, CheckRedirect: noRedirect}
	}
	guard, _ := trans.NewGuard(trans.GuardConfig{MaxRedirects: -1}) // a valid config
	return guard.Client(base)
}

// Migrate creates the queue's tables.
func Migrate(ctx context.Context, db *sql.DB) error {
	q, err := hail.NewQueue(db, hail.QueueConfig{Table: Table})
	if err != nil {
		return err
	}
	return q.CreateTables(ctx)
}

// Dispatcher delivers the queued alerts; run it as a srv component.
func (n *Notifier) Dispatcher() *hail.Dispatcher { return n.dispatcher }

// staticPrefix marks the tenants of configured endpoints.
const staticPrefix = "config:"

func tenant(e alert.Endpoint) string {
	if e.ID == (uuid.UUID{}) {
		return staticPrefix + strings.ToLower(e.Name)
	}
	return e.ID.String()
}

// Emit queues an alert for every enabled endpoint that takes its type. An
// alert with Once set is queued only the first time.
func (n *Notifier) Emit(ctx context.Context, e Event) error {
	stored, err := n.store.AlertEndpoints(ctx)
	if err != nil {
		return err
	}
	at := n.cfg.now().UTC()
	var events []hail.Event
	for _, ep := range append(n.cfg.Static, stored...) {
		if ep.Disabled || !accepts(ep.Events, e.Type) {
			continue
		}
		ev, err := bot.Event(tenant(ep), bot.Format(ep.Format), e.alert(at))
		if err != nil {
			return err
		}
		events = append(events, ev)
	}
	if len(events) == 0 {
		return nil
	}
	return n.store.Tx(ctx, func(ctx context.Context) error {
		if e.Once != "" {
			first, err := n.store.ClaimAlert(ctx, e.Once)
			if err != nil || !first {
				return err
			}
		}
		return n.queue.Enqueue(ctx, nil, events...)
	})
}

// SendTest delivers a test alert to one endpoint at once and returns what
// came of it.
func (n *Notifier) SendTest(ctx context.Context, ep alert.Endpoint) error {
	e := Event{Type: Test, Text: "weir test alert to " + ep.Name, Severity: bot.Info, Data: map[string]any{"endpoint": ep.Name}}
	ev, err := bot.Event(tenant(ep), bot.Format(ep.Format), e.alert(n.cfg.now().UTC()))
	if err != nil {
		return err
	}
	ev.ID = uuid.NewV7().String()
	target, err := n.endpoint(ep)
	if err != nil {
		return err
	}
	return n.send(ctx, hail.Delivery{Event: ev, Endpoint: target, Attempt: 1})
}

func accepts(patterns []string, t string) bool {
	return hail.Endpoint{Types: patterns}.Accepts(t)
}

// resolve finds a tenant's endpoint for the dispatcher.
func (n *Notifier) resolve(ctx context.Context, t string) (hail.Endpoint, error) {
	var ep alert.Endpoint
	if name, ok := strings.CutPrefix(t, staticPrefix); ok {
		found := false
		for _, s := range n.cfg.Static {
			if strings.EqualFold(s.Name, name) {
				ep, found = s, true
			}
		}
		if !found {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
	} else {
		id, err := uuid.Parse(t)
		if err != nil {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		ep, err = n.store.AlertEndpoint(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		if err != nil {
			return hail.Endpoint{}, err
		}
	}
	if ep.Disabled {
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	return n.endpoint(ep)
}

// endpoint is where an endpoint's alerts go, with the secret that signs
// them. An endpoint whose URL or secret is unusable, which validation keeps
// out, has its alerts dropped.
func (n *Notifier) endpoint(ep alert.Endpoint) (hail.Endpoint, error) {
	out, err := bot.Endpoint(ep.URL, bot.Format(ep.Format), ep.Secret)
	if err != nil {
		n.cfg.Logger.Warn("unusable alert endpoint", slog.String("endpoint", ep.Name), slog.String("url", bot.Redact(ep.URL)), slog.Any("error", err))
		return hail.Endpoint{}, errors.Join(hail.ErrNoEndpoint, err)
	}
	return out, nil
}

// send posts a delivery, signed as its bot asks at the time it is sent.
func (n *Notifier) send(ctx context.Context, d hail.Delivery) (err error) {
	ctx, span := n.tracer.Start(ctx, "alert.deliver", trace.WithAttributes(
		attribute.String("weir.alert.type", d.Event.Type), attribute.String("weir.alert.endpoint", d.Event.Tenant)))
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()
	return n.sender.Send(ctx, d)
}

// titles are the headlines of the alert types.
var titles = map[string]string{
	ProviderDisabled:    "Provider disabled",
	ProviderRecovered:   "Provider enabled again",
	CredentialDisabled:  "Credential disabled",
	CredentialRecovered: "Credential enabled again",
	BudgetThreshold:     "Budget threshold reached",
	KeyExpiring:         "Key expiring",
	CatalogChanged:      "Model catalog changed",
	QuotaLow:            "Allowance running low",
	BalanceLow:          "Balance low",
	Test:                "Test alert",
}

// alert is the event as hail/bot renders it, from weir, at a time.
func (e Event) alert(at time.Time) bot.Alert {
	title := e.Title
	if title == "" {
		title = titles[e.Type]
	}
	return bot.Alert{Type: e.Type, Source: "weir", Title: title, Text: e.Text, Severity: e.Severity,
		Resolved: e.Resolved, Time: at, Data: e.Data}
}
