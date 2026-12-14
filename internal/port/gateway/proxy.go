package gateway

import (
	"bytes"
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

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/cloud"
	"github.com/luminyra/weir/internal/domain/core"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/pricing"
	"github.com/luminyra/weir/internal/provider"
	"github.com/luminyra/weir/internal/translate"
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
	clientOpenAI    = clientAPI{core.DialectOpenAI, translate.For(core.DialectOpenAI, false)}
	clientResponses = clientAPI{core.DialectResponses, translate.For(core.DialectResponses, false)}
	clientAnthropic = clientAPI{core.DialectAnthropic, translate.For(core.DialectAnthropic, false)}
	clientGemini    = clientAPI{core.DialectGemini, translate.For(core.DialectGemini, false)}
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
	start := g.o.now()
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
	if c.name == core.DialectGemini {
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
	rt, ok := st.RouteFor(model, g.o.AllowDirect || p.IsAdmin(), core.KindChat)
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
	tried := map[string]bool{}
	var last *failure
	var why unavailable
	g.retries.Deposit()
	for attempt := 0; attempt < g.o.MaxAttempts; attempt++ {
		cand, ok, reason := g.health.pick(cands, rt.Strategy, tried, stuck.seed, prefer, g.o.rnd)
		if !ok {
			why = reason
			break
		}
		if attempt > 0 && !g.retries.Withdraw() {
			break
		}
		tried[cand.id()] = true
		rec.Attempts = attempt + 1
		rec.Provider, rec.Credential, rec.UpstreamModel, rec.UpstreamDialect = cand.up.Name, cand.label(), cand.target.Model, cand.endpoint.Dialect
		upD := translate.For(cand.endpoint.Dialect, cand.endpoint.Compat)
		price, found, fallback := g.o.Prices.Resolve(cand.target.Model, cand.up.Preset, start)

		if !call.Reserved() && g.o.Budget != nil {
			if !g.reserve(ctx, w, c.dialect, call, st, pricing.Estimate(price, found, input, maxTokens)) {
				return
			}
		}

		limit := g.maxTokens(cand, info.MaxTokens, input)
		upBody, err := translate.Request(body, c.dialect, upD, cand.target.Model, limit, stream)
		if err != nil {
			if translate.IsMalformed(err) {
				rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request body does not fit the "+c.name+" API: "+err.Error(), 0)
				return
			}
			// This target's dialect cannot take the request; another may.
			last = &failure{status: http.StatusBadRequest, kind: translate.KindInvalidRequest}
			skipped(span, cand, "untranslatable")
			g.o.Logger.InfoContext(ctx, "request cannot be translated for a target", slog.String("target", cand.targetID()), slog.Any("error", err))
			continue
		}
		actx, at := g.startAttempt(ctx, operation(c.name), cand, attempt+1, stream)
		if info.MaxTokens > 0 {
			at.span.SetAttributes(attrMaxTokens.Int(info.MaxTokens))
		}
		sent := g.o.now()
		resp, err := g.send(actx, r, cand, upBody, stream)
		if err != nil {
			if ctx.Err() != nil {
				at.canceled()
				rec.Status, rec.ErrorKind = 499, "canceled"
				return
			}
			g.health.failure(cand)
			g.o.Metrics.upstreamError(actx, cand, 0, "connection")
			last = &failure{kind: translate.KindServer}
			g.o.Logger.WarnContext(actx, "upstream request failed", slog.String("target", cand.targetID()),
				slog.String("credential", cand.label()), slog.Any("error", err))
			if !definitelyUnsent(err) {
				at.fail(outcomeFailed, "uncertain")
				rec.ErrorKind = "uncertain"
				rec.Status = g.fail(w, c.dialect, translate.KindServer, http.StatusBadGateway, "upstream outcome unknown", 0)
				return
			}
			at.fail(outcomeFailover, "connection")
			continue
		}
		if resp.StatusCode/100 != 2 {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
			resp.Body.Close()
			kind, msg, retry := g.judge(actx, cand, upD, resp, data)
			g.o.Metrics.upstreamError(actx, cand, resp.StatusCode, kindName(kind))
			last = &failure{status: resp.StatusCode, body: data, dialect: upD, kind: kind, retryAfter: resp.Header.Get("Retry-After")}
			if retry {
				at.fail(outcomeFailover, kindName(kind))
				continue
			}
			if tooLong(resp.StatusCode, msg) {
				// A target with a larger window may take what this one
				// could not; the estimate stands for a window unknown.
				limit := cand.window
				if limit == 0 {
					limit = input + info.MaxTokens
				}
				if more := g.health.larger(cands, tried, limit); more != nil {
					g.o.Logger.InfoContext(actx, "request too long for a target; trying a larger window", slog.String("target", cand.targetID()))
					at.fail(outcomeFailover, "context_window")
					cands = more
					continue
				}
			}
			at.fail(outcomeFailed, kindName(kind))
			break
		}
		g.health.success(cand)
		// The response names the model the client asked for; an alias equal to
		// the upstream model needs no rewrite.
		named := model
		if named == cand.target.Model {
			named = ""
		}
		usage, first := g.relay(actx, w, resp, upD, c.dialect, named, stream, info.IncludeUsage, rec, start)
		rec.InputTokens, rec.CacheReadTokens, rec.CacheWrite5m, rec.CacheWrite1h = usage.Input, usage.CacheRead, usage.CacheWrite5m, usage.CacheWrite1h
		rec.OutputTokens, rec.ReasoningTokens = usage.Output, usage.Reasoning
		rec.Cost, rec.Unpriced = pricing.Cost(price, found, usage)
		rec.Unpriced = rec.Unpriced || fallback
		if stream && !first.IsZero() {
			firstChunk(span, at.span, start, first)
		}
		at.succeed(rec)
		g.measure(cand, rec, start, sent, usage.Output, stream)
		if stuck.key != "" && rec.Status == http.StatusOK {
			g.affinity.set(ctx, stuck.key, cand.id(), g.o.now(), stuck.ttl)
		}
		return
	}
	g.giveUp(w, c.dialect, rec, model, last, why, false)
}

// measure records how fast c answered a request that succeeded, which
// it sent at sent: the time to the first byte the client got, and for a
// stream the output speed after it.
func (g *Gateway) measure(c candidate, rec *usage.Record, start, sent time.Time, output int64, stream bool) {
	if rec.Status != http.StatusOK || rec.ErrorKind != "" {
		return
	}
	end := g.o.now()
	first := start.Add(time.Duration(rec.TTFTMillis) * time.Millisecond)
	if first.Before(sent) {
		first = sent
	}
	gen := time.Duration(0)
	if stream {
		gen = end.Sub(first)
	}
	g.health.speeds.observe(c, end, first.Sub(sent), output, gen)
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
		case core.SubjectMember:
			if u, err := uuid.Parse(id); err == nil {
				if m, ok := st.Member(u); ok {
					who = "member " + m.Name
				}
			}
		case core.SubjectProject:
			if u, err := uuid.Parse(id); err == nil {
				if p, ok := st.Project(u); ok {
					who = "project " + p.Name
				}
			}
		case core.SubjectKey:
			who = "this key"
		}
	}
	return fmt.Sprintf("the %s spending limit of %s ($%s) is reached", e.Limit.Window, who, e.Limit.Max)
}

// send makes the upstream request.
func (g *Gateway) send(ctx context.Context, client *http.Request, c candidate, body []byte, stream bool) (*http.Response, error) {
	resp, err := g.call(ctx, client, c, provider.OpGenerate, body, stream)
	if ce, ok := errors.AsType[*credentialError](err); ok {
		g.disable(ctx, c, "the credential cannot be used: "+truncate(ce.Error(), 200))
	}
	if err == nil && stream && c.endpoint.Platform == core.PlatformBedrock && resp.StatusCode/100 == 2 {
		resp.Body = cloud.BedrockSSE(resp.Body)
	}
	return resp, err
}

// call sends one upstream request of an operation, shaped and authorized
// for the endpoint's platform.
func (g *Gateway) call(ctx context.Context, client *http.Request, c candidate, op provider.Op, body []byte, stream bool) (*http.Response, error) {
	u := c.endpoint.URL(op, c.target.Model, stream)
	if u == "" {
		return nil, errors.New("the endpoint cannot do this operation")
	}
	var beta []string
	if client.Header.Get("Anthropic-Version") != "" {
		beta = client.Header.Values("Anthropic-Beta")
	}
	body, err := c.endpoint.Shape(op, body, beta)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	g.headers(req, client, c, stream)
	if err := g.authorize(ctx, req, c.up, c.endpoint, c.secret(), body); err != nil {
		return nil, err
	}
	return c.up.Client.Do(req)
}

// headers sets an upstream request's headers, except the credential.
func (g *Gateway) headers(req, client *http.Request, c candidate, stream bool) {
	h := req.Header
	h.Set("Content-Type", "application/json")
	switch {
	case stream && c.endpoint.Platform == core.PlatformBedrock:
		h.Set("Accept", "application/vnd.amazon.eventstream")
	case stream:
		h.Set("Accept", "text/event-stream")
	default:
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "weir/"+g.o.Version)
	// Vertex AI and Bedrock take the version and beta flags in the body.
	if c.endpoint.Dialect == core.DialectAnthropic && c.endpoint.Platform == "" {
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
	cd := core.Cooldown{Target: id, Until: until, RateLimit: rateLimit}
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

// relay sends a successful upstream response to the client and returns its
// usage.
func (g *Gateway) relay(ctx context.Context, w http.ResponseWriter, resp *http.Response, from, to translate.Dialect,
	model string, stream, includeUsage bool, rec *usage.Record, start time.Time) (translate.Usage, time.Time) {
	defer resp.Body.Close()
	if !stream {
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
		if err != nil {
			rec.ErrorKind = "upstream_read"
			if ctx.Err() != nil {
				rec.Status = 499
				return translate.Usage{}, time.Time{}
			}
			rec.Status = g.fail(w, to, translate.KindServer, http.StatusBadGateway, "the provider's response broke off", 0)
			return translate.Usage{}, time.Time{}
		}
		out, usage, err := translate.Response(data, from, to, model)
		if err != nil {
			g.o.Logger.WarnContext(ctx, "upstream response cannot be translated", slog.Any("error", err))
			rec.Status, rec.ErrorKind = g.fail(w, to, translate.KindServer, http.StatusBadGateway, "the provider's response cannot be read", 0), "upstream_response"
			return usage, time.Time{}
		}
		first := g.o.now()
		rec.TTFTMillis = int(first.Sub(start) / time.Millisecond)
		writeJSON(w, http.StatusOK, out)
		rec.Status = http.StatusOK
		return usage, first
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rec.Status = http.StatusOK
	fw := &firstWrite{w: w, now: g.o.now}
	usage, err := translate.Stream(ctx, resp.Body, from, to, fw, model, includeUsage)
	if !fw.at.IsZero() {
		rec.TTFTMillis = int(fw.at.Sub(start) / time.Millisecond)
	}
	if err != nil {
		if ctx.Err() != nil {
			rec.Status, rec.ErrorKind = 499, "canceled"
		} else {
			rec.ErrorKind = "stream"
			g.o.Logger.WarnContext(ctx, "stream ended with an error", slog.Any("error", err))
		}
	}
	return usage, fw.at
}

// firstWrite notes when the first byte reaches the client and flushes.
type firstWrite struct {
	w   http.ResponseWriter
	at  time.Time
	now func() time.Time
}

func (f *firstWrite) Write(b []byte) (int, error) {
	if f.at.IsZero() && len(b) > 0 {
		f.at = f.now()
	}
	return f.w.Write(b)
}

func (f *firstWrite) Flush() { _ = http.NewResponseController(f.w).Flush() }

// Only retry transport failures known to precede upstream execution.
func definitelyUnsent(err error) bool {
	var op *net.OpError
	var ce *credentialError
	return errors.As(err, &ce) || (errors.As(err, &op) && op.Op == "dial")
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
