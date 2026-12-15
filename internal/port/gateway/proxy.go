package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/lane"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/adapter/cloud"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/translate"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/usage"
	"go.opentelemetry.io/otel/trace"
)

// maxErrorBody caps the upstream error body weir reads, and maxResponse a
// non-streamed response.
const (
	accountRequired = "select an eligible provider:profile with X-Weir-Account, or explicitly allow pool routing with X-Weir-Account: pool"
	maxErrorBody    = 1 << 20
	maxResponse     = 64 << 20
)

// clientAPI is the API a client called.
type clientAPI struct {
	name    string
	dialect translate.Dialect
}

var (
	clientOpenAI    = clientAPI{upstream.DialectOpenAI, translate.For(upstream.DialectOpenAI, false)}
	clientResponses = clientAPI{upstream.DialectResponses, translate.For(upstream.DialectResponses, false)}
	clientAnthropic = clientAPI{upstream.DialectAnthropic, translate.For(upstream.DialectAnthropic, false)}
	clientGemini    = clientAPI{upstream.DialectGemini, translate.For(upstream.DialectGemini, false)}
)

func (g *Gateway) generate(c clientAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { g.serve(w, r, c, "", false) }
}

// gemini serves POST /v1beta/models/{model}:{method}.
func (g *Gateway) gemini(w http.ResponseWriter, r *http.Request) {
	model, method, _ := strings.Cut(r.PathValue("call"), ":")
	switch method {
	case "generateContent":
		g.serve(w, r, clientGemini, model, false)
	case "streamGenerateContent":
		g.serve(w, r, clientGemini, model, true)
	case "countTokens":
		g.count(w, r, clientGemini, model)
	default:
		g.fail(w, clientGemini.dialect, translate.KindNotFound, http.StatusNotFound, "unknown method "+strconvQuote(method), 0)
	}
}

// fail writes weir's own error in the client's dialect.
func (g *Gateway) fail(w http.ResponseWriter, d translate.Dialect, kind translate.Kind, status int, msg string, retryAfter time.Duration) int {
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((retryAfter+time.Second-1)/time.Second)))
	}
	status, body := translate.Error(d, kind, status, msg)
	writeJSON(w, status, body)
	return status
}

func writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// authenticate checks the caller or writes the error.
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request, d translate.Dialect) (*Principal, bool) {
	p, err := g.Authenticate(r)
	switch {
	case errors.Is(err, ErrUnavailable):
		g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, "keys cannot be checked right now", time.Second)
		return nil, false
	case err != nil:
		g.fail(w, d, translate.KindAuthentication, http.StatusUnauthorized, "invalid API key", 0)
		return nil, false
	}
	return p, true
}

// readBody reads the request body or writes the error.
func (g *Gateway) readBody(w http.ResponseWriter, r *http.Request, d translate.Dialect) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.o.MaxBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			g.fail(w, d, translate.KindTooLarge, http.StatusRequestEntityTooLarge, "request body too large", 0)
		} else {
			g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "cannot read the request body", 0)
		}
		return nil, false
	}
	return body, true
}

// failure is the last upstream error of a request, to send the client
// when no target answers.
type failure struct {
	status  int
	body    []byte
	dialect translate.Dialect
	kind    translate.Kind
	// retryAfter is the upstream's Retry-After header.
	retryAfter string
}

// serve handles one generation request.
func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, c clientAPI, pathModel string, pathStream bool) {
	start, begin := g.o.now(), time.Now()
	reqID := requestID(r)
	w.Header().Set("X-Request-Id", reqID)
	rec := &usage.Record{
		ID: uuid.NewV7(), CreatedAt: start, RequestID: reqID, ClientDialect: c.name,
		ClientIP: clientIP(r), UserAgent: truncate(r.UserAgent(), 256), Session: session(r),
	}
	ctx, span := g.startRequest(r.Context(), rec)
	var p *Principal
	defer func() { endRequest(span, rec, p) }()
	r = r.WithContext(ctx)
	p, ok := g.authenticate(w, r, c.dialect)
	if !ok {
		return // not recorded: the caller is unknown
	}
	call := inference.Begin(p, rec)
	defer g.finish(ctx, call)

	body, ok := g.readBody(w, r, c.dialect)
	if !ok {
		rec.Status = http.StatusBadRequest
		return
	}
	info, err := translate.Peek(body)
	if err != nil {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not valid JSON", 0)
		return
	}
	model, stream := info.Model, info.Stream
	if c.name == upstream.DialectGemini {
		model, stream = pathModel, pathStream
	}
	rec.Route, rec.Stream = model, stream
	if model == "" {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "model is required", 0)
		return
	}
	st := g.State()
	if !p.Allows(model) {
		rec.Status = g.fail(w, c.dialect, translate.KindPermission, http.StatusForbidden, "this key may not use model "+strconvQuote(model), 0)
		return
	}
	rt, ok := st.RouteFor(model, g.o.AllowDirect || p.IsAdmin(), routing.KindChat)
	if !ok {
		rec.Status = g.fail(w, c.dialect, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return
	}
	rt, ok = st.selectAccount(rt, r.Header.Get("X-Weir-Account"))
	if !ok {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, accountRequired, 0)
		return
	}
	if !g.limit(ctx, p.Key) {
		rec.Status = g.fail(w, c.dialect, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
		rec.ErrorKind = "key_rate_limit"
		return
	}
	cands := candidates(st, rt, c.name, info.Stateful)
	resolved(span, rt.Name, len(cands))
	if len(cands) == 0 {
		msg := "no provider of model " + strconvQuote(model) + " is configured"
		if info.Stateful {
			msg = "a request that continues a stored response needs a provider that speaks the Responses API"
		}
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, msg, 0)
		return
	}

	// The budget reserves the request's output limit, or the default.
	maxTokens := info.MaxTokens
	if maxTokens == 0 {
		maxTokens = g.o.DefaultMaxTokens
	}
	input := estimateTokens(body)
	g.limits(st, cands)
	if fit, largest := fitting(cands, input, info.MaxTokens); len(fit) == 0 {
		rec.ErrorKind = "context_window"
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest,
			contextMessage(model, input, info.MaxTokens, largest), 0)
		return
	} else {
		cands = fit
	}
	stuck := g.sticky(rt, p, r, body, true)
	prefer := ""
	if stuck.key != "" {
		prefer = g.affinity.get(ctx, stuck.key, start)
	}

	if cands = g.priced(call.Budgets, cands, start); len(cands) == 0 {
		g.unpriced(w, c.dialect, rec, model)
		return
	}
	named := func(c candidate) string {
		// The response names the model the client asked for; an alias
		// equal to the upstream model needs no rewrite.
		if model == c.target.Model {
			return ""
		}
		return model
	}
	x := &exchange{g: g, w: w, r: r, span: span, call: call, st: st, start: start, begin: begin, model: model,
		dialect: c.dialect, op: provider.OpGenerate, opName: operation(c.name), stream: stream,
		cands: cands, strategy: rt.Strategy, seed: stuck.seed, prefer: prefer,
		estimate: func(price toll.Price, found bool) toll.Amount {
			return pricing.Estimate(price, found, input, maxTokens)
		},
		errorDialect: func(cand candidate) translate.Dialect {
			return translate.For(cand.endpoint.Dialect, cand.endpoint.Compat)
		},
		onAttempt: func(at *attempt) {
			if info.MaxTokens > 0 {
				at.span.SetAttributes(attrMaxTokens.Int(info.MaxTokens))
			}
		},
	}
	x.body = func(cand candidate) ([]byte, error) {
		upD := translate.For(cand.endpoint.Dialect, cand.endpoint.Compat)
		upBody, err := translate.Request(body, c.dialect, upD, cand.target.Model, g.maxTokens(cand, info.MaxTokens, input), stream)
		if err != nil && translate.IsMalformed(err) {
			rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request body does not fit the "+c.name+" API: "+err.Error(), 0)
			return nil, errAnswered
		}
		return upBody, err
	}
	x.larger = func(cand candidate) []candidate {
		// A target with a larger window may take what this one could not;
		// the estimate stands for a window unknown.
		limit := cand.window
		if limit == 0 {
			limit = input + info.MaxTokens
		}
		return g.health.larger(x.cands, x.tried, limit)
	}
	x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
		from := s.errorDialect
		if !stream {
			data, err := io.ReadAll(io.LimitReader(a.Response.Body, maxResponse))
			if err != nil {
				s.broke = "upstream_read"
				return err
			}
			out, usage, err := translate.Response(data, from, c.dialect, named(s.cand))
			s.usage = usage
			if err != nil {
				s.broke = "upstream_response"
				g.o.Logger.WarnContext(s.ctx, "upstream response cannot be translated", slog.Any("error", err))
				return err
			}
			s.status = http.StatusOK
			writeJSON(w, http.StatusOK, out)
			return nil
		}
		events := a.Response.Body
		if s.cand.endpoint.Platform == upstream.PlatformBedrock {
			events = cloud.BedrockSSE(events)
		}
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		s.status = http.StatusOK
		usage, err := translate.Stream(s.ctx, events, from, c.dialect, w, named(s.cand), info.IncludeUsage)
		s.usage = usage
		if err != nil {
			s.broke = "upstream_read"
		}
		return err
	}
	x.forward()
	if stuck.key != "" && rec.Status == http.StatusOK && x.answered != nil {
		g.affinity.set(ctx, stuck.key, x.answered.id(), g.o.now(), stuck.ttl)
	}
}

// measure records how fast c answered a request that succeeded: the time
// from sending it to the first byte the client got, and for a stream the
// output speed after it.
func (g *Gateway) measure(c candidate, rec *usage.Record, a *lane.Attempt, output int64, stream bool) {
	if rec.Status != http.StatusOK || rec.ErrorKind != "" || !a.Written() {
		return
	}
	gen := time.Duration(0)
	if stream {
		gen = a.Ended.Sub(a.FirstByte)
	}
	g.health.speeds.observe(c, g.o.now(), max(a.FirstByte.Sub(a.Sent), 0), output, gen)
}

// giveUp answers a request no target served: with the last upstream
// error, in the client's dialect or with raw as the upstream sent it, or
// else weir's own.
func (g *Gateway) giveUp(w http.ResponseWriter, d translate.Dialect, rec *usage.Record, model string, last *failure, why unavailable, raw bool) {
	switch {
	case last != nil && last.status > 0 && last.dialect != nil:
		status, data := last.status, last.body
		if !raw {
			status, data = translate.UpstreamError(last.status, last.body, last.dialect, d)
		}
		if last.retryAfter != "" {
			w.Header().Set("Retry-After", last.retryAfter)
		}
		writeJSON(w, status, data)
		rec.Status, rec.ErrorKind = status, kindName(last.kind)
	case last != nil && last.status > 0:
		rec.Status = g.fail(w, d, last.kind, last.status, "no provider of model "+strconvQuote(model)+" can take this request", 0)
		rec.ErrorKind = kindName(last.kind)
	case why.rateLimit:
		rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests,
			"every provider of model "+strconvQuote(model)+" is rate limited", why.retryAt.Sub(g.o.now()))
		rec.ErrorKind = "rate_limit"
	default:
		rec.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable,
			"no provider of model "+strconvQuote(model)+" is available", time.Second)
		rec.ErrorKind = "unavailable"
	}
}

// priced keeps the candidates a budget can hold: those with a price, when
// a budget limits the request.
func (g *Gateway) priced(budgets []budget.Budget, cands []candidate, at time.Time) []candidate {
	if g.o.Budget == nil || !slices.ContainsFunc(budgets, func(b budget.Budget) bool { return len(b.Limits) > 0 }) {
		return cands
	}
	return slices.DeleteFunc(cands, func(c candidate) bool {
		_, found, _ := g.o.Prices.Resolve(c.target.Model, c.up.Preset, at)
		return !found
	})
}

// unpriced refuses a request under a budget that no target can price.
func (g *Gateway) unpriced(w http.ResponseWriter, d translate.Dialect, rec *usage.Record, model string) {
	rec.ErrorKind = "unpriced"
	rec.Status = g.fail(w, d, translate.KindPermission, http.StatusForbidden,
		"model "+strconvQuote(model)+" has no price, and this key is under a spending limit; an admin can price it with weir admin models set, or configure pricing.fallback", 0)
}

// reserve holds an estimate on the budgets, or writes the error.
func (g *Gateway) reserve(ctx context.Context, w http.ResponseWriter, d translate.Dialect, call *inference.Call, st *State, estimate toll.Amount) bool {
	rec := call.Record
	err := call.Reserve(ctx, g.o.Budget, estimate)
	var exceeded *budget.Exceeded
	switch {
	case errors.As(err, &exceeded):
		rec.ErrorKind = "budget"
		rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests,
			budgetMessage(exceeded, st), exceeded.RetryAfter(g.o.now()))
		return false
	case err != nil:
		g.o.Logger.ErrorContext(ctx, "budget reservation failed", slog.Any("error", err), slog.String("request_id", rec.RequestID))
		rec.ErrorKind = "budget_unavailable"
		rec.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, "budgets cannot be checked right now", time.Second)
		return false
	}
	trace.SpanFromContext(ctx).AddEvent("budget reserved", trace.WithAttributes(attrBudgetEstimate.Float64(float64(estimate)/1e9)))
	return true
}

func budgetMessage(e *budget.Exceeded, st *State) string {
	who := e.Subject
	if kind, id, ok := strings.Cut(e.Subject, ":"); ok {
		switch kind {
		case spend.SubjectMember:
			if u, err := uuid.Parse(id); err == nil {
				if m, ok := st.Member(u); ok {
					who = "member " + m.Name
				}
			}
		case spend.SubjectProject:
			if u, err := uuid.Parse(id); err == nil {
				if p, ok := st.Project(u); ok {
					who = "project " + p.Name
				}
			}
		case spend.SubjectKey:
			who = "this key"
		}
	}
	return fmt.Sprintf("the %s spending limit of %s ($%s) is reached", e.Limit.Window, who, e.Limit.Max)
}

// headers sets an upstream request's headers, except the credential.
func (g *Gateway) headers(req, client *http.Request, c candidate, stream bool) {
	h := req.Header
	h.Set("Content-Type", "application/json")
	switch {
	case stream && c.endpoint.Platform == upstream.PlatformBedrock:
		h.Set("Accept", "application/vnd.amazon.eventstream")
	case stream:
		h.Set("Accept", "text/event-stream")
	default:
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "weir/"+g.o.Version)
	// Vertex AI and Bedrock take the version and beta flags in the body.
	if c.endpoint.Dialect == upstream.DialectAnthropic && c.endpoint.Platform == "" {
		version := "2023-06-01"
		if v := client.Header.Get("Anthropic-Version"); v != "" {
			version = v
		}
		h.Set("Anthropic-Version", version)
		if v := client.Header.Values("Anthropic-Beta"); len(v) > 0 && client.Header.Get("Anthropic-Version") != "" {
			h["Anthropic-Beta"] = v
		}
	}
	for k, v := range c.up.Headers {
		h.Set(k, v)
	}
}

// judge decides what an upstream error means for the target and its
// credential, and whether another target or credential may take the
// request, with the upstream's message. Rate limits, refusals and 403s
// belong to one credential; an overload to the target, whichever
// credential calls it.
func (g *Gateway) judge(ctx context.Context, c candidate, d translate.Dialect, resp *http.Response, body []byte) (translate.Kind, string, bool) {
	kind, msg := translate.Classify(resp.StatusCode, body, d)
	status := resp.StatusCode
	switch {
	case status == http.StatusTooManyRequests || kind == translate.KindRateLimit:
		wait, ok := resetAfter(resp.Header, g.o.now())
		if !ok {
			wait = g.o.RateLimitCooldown
		}
		wait = min(max(wait, time.Second), g.o.MaxCooldown)
		g.cooldown(ctx, c, wait, true, false)
		g.o.Metrics.cooldown(ctx, c, "rate_limit")
		note(ctx, cooldownAttrs("rate_limit", wait)...)
		g.o.Logger.InfoContext(ctx, "upstream rate limit", slog.String("target", c.targetID()),
			slog.String("credential", c.label()), slog.Duration("cooldown", wait))
		return translate.KindRateLimit, msg, true
	case status == 529 || status == http.StatusServiceUnavailable || kind == translate.KindOverloaded:
		g.cooldown(ctx, c, g.o.OverloadCooldown, false, true)
		g.o.Metrics.cooldown(ctx, c, "overload")
		note(ctx, cooldownAttrs("overload", g.o.OverloadCooldown)...)
		return translate.KindOverloaded, msg, true
	case status == http.StatusUnauthorized || (status == http.StatusForbidden && kind == translate.KindAuthentication):
		g.disable(ctx, c, fmt.Sprintf("upstream refused the credential with %d: %s", status, truncate(msg, 200)))
		return kind, msg, true
	case status == http.StatusForbidden:
		// Often a model or region the account cannot use; try another.
		g.cooldown(ctx, c, g.o.MaxCooldown, false, false)
		g.o.Metrics.cooldown(ctx, c, "forbidden")
		note(ctx, cooldownAttrs("forbidden", g.o.MaxCooldown)...)
		return kind, msg, true
	case status == http.StatusNotFound:
		return kind, msg, true
	case status == http.StatusRequestTimeout || status >= 500:
		g.health.failure(c)
		return kind, msg, true
	}
	return kind, msg, false
}

// cooldown keeps c's credential, or with wide its whole target, out for
// d, in this process at once and through the cooldown store in the
// others.
func (g *Gateway) cooldown(ctx context.Context, c candidate, d time.Duration, rateLimit, wide bool) {
	id, until := g.health.cooldown(c, d, rateLimit, wide)
	if g.o.Cooldowns == nil {
		return
	}
	cd := upstream.Cooldown{Target: id, Until: until, RateLimit: rateLimit}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := g.o.Cooldowns.SetCooldown(ctx, cd); err != nil {
			g.o.Logger.WarnContext(ctx, "cannot share a cooldown", slog.String("target", cd.Target), slog.Any("error", err))
		}
	}()
}

// disable turns off c's credential, or the provider when it has none, in
// this process at once and in the database for the others.
func (g *Gateway) disable(ctx context.Context, c candidate, reason string) {
	if c.cred != nil {
		note(ctx, attrDisabled.String("credential"))
		g.health.disableCred(c.cred.ID)
		g.o.Metrics.disableCredential(ctx, c.up.Name, c.cred.Label)
		g.o.Logger.WarnContext(ctx, "credential disabled", slog.String("provider", c.up.Name),
			slog.String("credential", c.cred.Label), slog.String("reason", reason))
	} else {
		note(ctx, attrDisabled.String("provider"))
		g.health.disable(c.up.Name)
		g.o.Metrics.disable(ctx, c.up.Name)
		g.o.Logger.WarnContext(ctx, "provider disabled", slog.String("provider", c.up.Name), slog.String("reason", reason))
	}
	if g.o.Disabler == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		var err error
		if c.cred != nil {
			_, err = g.o.Disabler.DisableCredential(ctx, c.up.ID, c.cred.ID, reason)
		} else {
			_, err = g.o.Disabler.DisableProvider(ctx, c.up.ID, reason)
		}
		if err != nil {
			g.o.Logger.ErrorContext(ctx, "cannot record that a credential is disabled", slog.String("provider", c.up.Name),
				slog.String("credential", c.label()), slog.Any("error", err))
		}
	}()
}

func (g *Gateway) finish(ctx context.Context, call *inference.Call) {
	event, err := call.Finish(ctx, g.o.now(), g.o.Recorder, g.o.OnSpend)
	if err != nil {
		g.o.Logger.ErrorContext(ctx, "cannot settle a budget hold", slog.String("request_id", call.Record.RequestID), slog.Any("error", err))
	} else if event != "" {
		trace.SpanFromContext(ctx).AddEvent(event)
	}
	g.o.Metrics.request(ctx, call.Record, call.Caller.Member.Name)
}

func kindName(k translate.Kind) string { return strings.ReplaceAll(k.String(), " ", "_") }

func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-Id"); id != "" && len(id) <= 128 {
		return id
	}
	return uuid.NewV7().String()
}

func session(r *http.Request) string {
	for _, h := range []string{"X-Session-Id", "Session_id", "X-Claude-Code-Session-Id"} {
		if v := r.Header.Get(h); v != "" {
			return truncate(v, 128)
		}
	}
	return ""
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func strconvQuote(s string) string { return strconv.Quote(truncate(s, 200)) }
