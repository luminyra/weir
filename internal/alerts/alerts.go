// Package alerts sends weir's alerts, such as a provider turned off or a
// budget nearly spent, to webhooks through hail's PostgreSQL queue: as
// Standard Webhooks JSON or as the text message of a Feishu, WeCom,
// DingTalk or Slack bot.
package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/trans"
	"github.com/luminyra/weir/internal/domain/core"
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
	// Text is a one-line summary for people, which the chat formats send.
	Text string
	// Data is the alert's detail, which the standard format sends.
	Data map[string]any
	// Once, when set, sends the alert only the first time an alert with
	// the same value is emitted, such as a budget threshold per window.
	Once string
}

// Store reads the alert endpoints and records the alerts sent once.
type Store interface {
	AlertEndpoints(ctx context.Context) ([]core.AlertEndpoint, error)
	AlertEndpoint(ctx context.Context, id uuid.UUID) (core.AlertEndpoint, error)
	ClaimAlert(ctx context.Context, key string) (bool, error)
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Config configures a [Notifier].
type Config struct {
	// Static are endpoints from the configuration file, in addition to
	// those in the database.
	Static []core.AlertEndpoint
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
	sender     *hail.Sender
	chat       *hail.Sender // sender with chatAccept, for Feishu, WeCom and DingTalk bots
	filler     hail.Secret  // signs chat bot requests, whose receivers ignore it
	seen       sync.Map     // tenant -> core.AlertEndpoint, from the last Resolve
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
	n := &Notifier{store: st, cfg: cfg, queue: q, filler: hail.NewSecret(), tracer: noop.NewTracerProvider().Tracer(""),
		sender: &hail.Sender{UserAgent: "weir", Client: cfg.Client}}
	if cfg.Client == nil {
		n.sender.Client = client(cfg.AllowPrivateNetworks)
		if ins := cfg.Telemetry; ins != nil {
			n.sender.Client.Transport = ins.HTTPTransport(n.sender.Client.Transport)
		}
	}
	if cfg.Telemetry != nil {
		n.tracer = cfg.Telemetry.TracerProvider().Tracer(instrumentation)
	}
	chat := *n.sender
	chat.Accept = chatAccept
	n.chat = &chat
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

func tenant(e core.AlertEndpoint) string {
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
		payload, err := Render(ep.Format, e, at)
		if err != nil {
			return err
		}
		events = append(events, hail.Event{Tenant: tenant(ep), Type: e.Type, Payload: payload})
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
func (n *Notifier) SendTest(ctx context.Context, ep core.AlertEndpoint) error {
	e := Event{Type: Test, Text: "weir test alert to " + ep.Name, Data: map[string]any{"endpoint": ep.Name}}
	payload, err := Render(ep.Format, e, n.cfg.now().UTC())
	if err != nil {
		return err
	}
	t := tenant(ep)
	n.seen.Store(t, ep)
	return n.send(ctx, hail.Delivery{
		Event:    hail.Event{ID: uuid.NewV7().String(), Tenant: t, Type: Test, Payload: payload},
		Endpoint: n.endpoint(ep), Attempt: 1,
	})
}

func accepts(patterns []string, t string) bool {
	return hail.Endpoint{Types: patterns}.Accepts(t)
}

// resolve finds a tenant's endpoint for the dispatcher.
func (n *Notifier) resolve(ctx context.Context, t string) (hail.Endpoint, error) {
	var ep core.AlertEndpoint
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
		if errors.Is(err, core.ErrNotFound) {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		if err != nil {
			return hail.Endpoint{}, err
		}
	}
	if ep.Disabled {
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	n.seen.Store(t, ep)
	return n.endpoint(ep), nil
}

func (n *Notifier) endpoint(ep core.AlertEndpoint) hail.Endpoint {
	out := hail.Endpoint{URL: ep.URL, Secrets: []hail.Secret{n.filler}}
	if ep.Format == core.FormatStandard {
		if s, err := hail.ParseSecret(ep.Secret); err == nil {
			out.Secrets = []hail.Secret{s}
		}
	}
	return out
}

// send signs a chat bot's request as the bot asks, at the time it is sent,
// and posts it.
func (n *Notifier) send(ctx context.Context, d hail.Delivery) (err error) {
	ctx, span := n.tracer.Start(ctx, "alert.deliver", trace.WithAttributes(
		attribute.String("weir.alert.type", d.Event.Type), attribute.String("weir.alert.endpoint", d.Event.Tenant)))
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()
	v, ok := n.seen.Load(d.Event.Tenant)
	if !ok {
		return n.sender.Send(ctx, d)
	}
	ep := v.(core.AlertEndpoint)
	now := n.cfg.now()
	if ep.Secret != "" {
		switch ep.Format {
		case core.FormatDingTalk:
			d.Endpoint.URL = signDingTalk(d.Endpoint.URL, ep.Secret, now)
		case core.FormatFeishu:
			payload, err := signFeishu(d.Event.Payload, ep.Secret, now)
			if err != nil {
				return err
			}
			d.Event.Payload = payload
		}
	}
	switch ep.Format {
	case core.FormatFeishu, core.FormatWeCom, core.FormatDingTalk:
		return n.chat.Send(ctx, d)
	}
	return n.sender.Send(ctx, d)
}

// chatAccept refuses a 200 from a Feishu, WeCom or DingTalk bot whose body
// carries an error code: Feishu answers {"code":N,"msg":...} (or the older
// {"StatusCode":N,"StatusMessage":...}), WeCom and DingTalk
// {"errcode":N,"errmsg":...}, with N zero on success. A body that is not
// such JSON is accepted.
func chatAccept(_ *http.Response, body []byte) error {
	var r struct {
		Code          *int64 `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    *int64 `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
		ErrCode       *int64 `json:"errcode"`
		ErrMsg        string `json:"errmsg"`
	}
	if json.Unmarshal(body, &r) != nil {
		return nil
	}
	for _, c := range []struct {
		code *int64
		msg  string
	}{{r.Code, r.Msg}, {r.StatusCode, r.StatusMessage}, {r.ErrCode, r.ErrMsg}} {
		if c.code != nil && *c.code != 0 {
			return fmt.Errorf("bot answered code %d: %s", *c.code, c.msg)
		}
	}
	return nil
}

// Render builds an alert's payload in a format.
func Render(f core.AlertFormat, e Event, at time.Time) ([]byte, error) {
	text := "[weir] " + e.Text
	var v any
	switch f {
	case core.FormatStandard:
		data := e.Data
		if data == nil {
			data = map[string]any{}
		}
		v = map[string]any{"type": e.Type, "timestamp": at.UTC().Format(time.RFC3339), "data": data}
	case core.FormatFeishu:
		v = map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
	case core.FormatWeCom, core.FormatDingTalk:
		v = map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}
	case core.FormatSlack:
		v = map[string]string{"text": text}
	default:
		return nil, fmt.Errorf("alerts: unknown format %q", f)
	}
	return json.Marshal(v, json.Deterministic(true))
}

// signDingTalk adds the timestamp and signature a DingTalk bot with a
// signing secret checks to its URL.
func signDingTalk(raw, secret string, now time.Time) string {
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "\n" + secret))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Set("timestamp", ts)
	q.Set("sign", sign)
	u.RawQuery = q.Encode()
	return u.String()
}

// signFeishu adds the timestamp and signature a Feishu bot with a signing
// secret checks to the message.
func signFeishu(payload []byte, secret string, now time.Time) ([]byte, error) {
	ts := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(ts+"\n"+secret))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	var m map[string]jsontext.Value
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, err
	}
	m["timestamp"], _ = json.Marshal(ts)
	m["sign"], _ = json.Marshal(sign)
	return json.Marshal(m, json.Deterministic(true))
}
