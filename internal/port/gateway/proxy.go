package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/lane"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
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

func (g *Gateway) generate(c clientAPI, m *mode) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { g.serve(w, r, c, m, "", false) }
}

// gemini serves POST /v1beta/models/{model}:{method}.
func (g *Gateway) gemini(w http.ResponseWriter, r *http.Request) {
	model, method, _ := strings.Cut(r.PathValue("call"), ":")
	switch method {
	case "generateContent":
		g.serve(w, r, clientGemini, &poolMode, model, false)
	case "streamGenerateContent":
		g.serve(w, r, clientGemini, &poolMode, model, true)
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

// readBody reads the request body, or writes the error and returns the
// status it answered; the status is zero when the body was read.
func (g *Gateway) readBody(w http.ResponseWriter, r *http.Request, d translate.Dialect) ([]byte, int) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.o.MaxBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, g.fail(w, d, translate.KindTooLarge, http.StatusRequestEntityTooLarge, "request body too large", 0)
		}
		return nil, g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "cannot read the request body", 0)
	}
	return body, 0
}

const contentRestricted = "content_restricted"

// failure is the last upstream error of a request, to send the client
// when no target answers.
type failure struct {
	restricted bool
	status     int
	body       []byte
	dialect    translate.Dialect
	kind       translate.Kind
	// message says why weir did not send the request, when no upstream
	// answered it.
	message string
	// retryAfter is the upstream's Retry-After header.
	retryAfter string
}

// serve handles one generation request in a mode.
func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, c clientAPI, m *mode, pathModel string, pathStream bool) {
	start, begin := g.o.now(), time.Now()
	reqID := requestID(r)
	w.Header().Set("X-Request-Id", reqID)
	rec := &usage.Record{
		ID: uuid.NewV7(), CreatedAt: start, RequestID: reqID, ClientDialect: c.name,
		ClientIP: clientIP(r), UserAgent: truncate(r.UserAgent(), 256), Session: session(r),
	}
	ctx, span := g.startRequest(r.Context(), w.Header(), rec)
	var p *Principal
	defer func() { endRequest(span, rec, p) }()
	r = r.WithContext(ctx)
	p, ok := g.authenticate(w, r, c.dialect)
	if !ok {
		return // not recorded: the caller is unknown
	}
	call := inference.Begin(p, rec)
	var metricRoute *routing.Route
	w, cut := g.hold(ctx, w, c.dialect, call)
	defer cut()
	defer func() { g.finish(ctx, call, metricRoute) }()
	if rec.Status, ok = m.enabled(g, w, c.dialect); !ok {
		return
	}
	if m.ownLogin && !g.requireCodexLogin(w, r) {
		rec.Status, rec.ErrorKind = http.StatusUnauthorized, "codex_login"
		return
	}

	body, status := g.readBody(w, r, c.dialect)
	if status != 0 {
		rec.Status = status
		return
	}
	info, err := translate.Peek(body)
	if err != nil {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not valid JSON", 0)
		return
	}
	if !g.nameEndUser(w, r, c.dialect, call, func() string { return bodyEndUser(c.name, body) }) {
		return
	}
	model, stream := info.Model, info.Stream
	if m.streamOnly && !stream {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, m.name+" requires stream=true", 0)
		return
	}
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
	// Direct routes synthesize their names from untrusted input.
	metricRoute, _ = st.Route(model, false)
	if metricRoute == nil {
		metricRoute = &routing.Route{}
	}
	rt, ok = st.SelectAccount(rt, r.Header.Get("X-Weir-Account"))
	if !ok {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, accountRequired, 0)
		return
	}
	if !p.AllowsRoute(st, rt) {
		rec.ErrorKind = "provider_scope"
		rec.Status = g.fail(w, c.dialect, translate.KindPermission, http.StatusForbidden, "this application may not use any upstream for model "+strconvQuote(model), 0)
		return
	}
	if !g.limit(ctx, p.Key) {
		rec.Status = g.fail(w, c.dialect, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
		rec.ErrorKind = "key_rate_limit"
		return
	}
	if ok, wait := g.admitTokens(ctx, p.Key); !ok {
		rec.Status = g.fail(w, c.dialect, translate.KindRateLimit, http.StatusTooManyRequests, "this key's token rate limit is exceeded", wait)
		rec.ErrorKind = "key_token_limit"
		return
	}
	ask, body, err := websearch.Detect(body, c.dialect)
	if err != nil {
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, err.Error(), 0)
		return
	}
	if ask != nil {
		ask.Raw = ask.Raw || rawRequested(r)
	}
	policies, ok := g.contentPolicies(w, c.dialect, st, p, rt, rec)
	if !ok {
		return
	}
	if body, ok = policies.checkBody(ctx, w, c.dialect, body); !ok {
		return
	}
	gen := &generation{r: r, caller: p, client: c.name, stateful: info.Stateful, stream: stream, ask: ask}
	cands := m.candidates(st, rt, gen)
	if m.linked {
		if cands, ok = selectLinkedAccount(cands, r.Header.Get("X-Weir-Account")); !ok {
			rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest,
				"select a linked provider:label with X-Weir-Account", 0)
			return
		}
	}
	plans := gen.plans
	resolved(span, rt.Name, len(cands))
	if len(cands) == 0 && len(gen.refused) > 0 {
		rec.Status, rec.ErrorKind = g.refuseSearch(w, c.dialect, model, gen.refused)
		return
	}
	if len(cands) == 0 {
		msg := "no provider of model " + strconvQuote(model) + " is configured"
		if info.Stateful {
			msg = "a request that continues a stored response needs a provider that speaks the Responses API"
		}
		rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, msg, 0)
		return
	}

	// A limit beyond any model's is as good as MaxInt32, which adds up
	// without overflowing; upstreams still get the client's own.
	info.MaxTokens = min(info.MaxTokens, math.MaxInt32)
	input := estimateTokens(body)
	g.router.Limits(st, cands)
	if fit, largest := inference.Fitting(cands, input, info.MaxTokens); len(fit) == 0 {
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
		prefer = g.router.Affinity().Get(ctx, stuck.key, start)
	}

	if cands = g.router.Priced(g.o.Budget != nil && !call.Durable(g.o.Ledger), call.Budgets, cands, start); len(cands) == 0 {
		g.unpriced(w, c.dialect, rec, model)
		return
	}
	named := func(c inference.Candidate) string {
		// The response names the model the client asked for; an alias
		// equal to the upstream model needs no rewrite.
		if model == c.Target.Model {
			return ""
		}
		return model
	}
	x := &exchange{g: g, w: w, r: r, span: span, call: call, st: st, route: rt, start: start, begin: begin, model: model,
		dialect: c.dialect, op: upstream.OpGenerate, opName: operation(c.name), stream: stream,
		cands: cands, strategy: rt.Strategy, seed: stuck.seed, prefer: prefer, input: input, maxOutput: info.MaxTokens, reasoning: asksToReason(body),
		ownAccount: m.ownLogin || m.linked,
		estimate: func(c inference.Candidate, price toll.Price, found bool, d demand) toll.Amount {
			searches := searchEstimate(ask)
			if searchModel(c) {
				searches = max(searches, 1)
			}
			return inference.Estimate(price, found, usage.Tokens{Input: int64(input), Output: g.outputLimit(c, d, input), WebSearches: int64(searches)}, d.tier)
		},
		limitAt: func(cand inference.Candidate) string {
			dialect := cand.Endpoint.Dialect
			if pl := plans.of(cand); pl != nil && pl.ad != nil {
				if at := pl.ad.LimitAt(cand.Target.Model); at != "" {
					return at
				}
				dialect = pl.ad.Wire
			}
			return limitMember(dialect, cand.Endpoint.Compat)
		},
		errorDialect: func(cand inference.Candidate) translate.Dialect {
			if pl := plans.of(cand); pl != nil && pl.ad != nil {
				return translate.For(pl.ad.Wire, cand.Endpoint.Compat)
			}
			return translate.For(cand.Endpoint.Dialect, cand.Endpoint.Compat)
		},
		onAttempt: func(at *attempt) {
			if info.MaxTokens > 0 {
				at.span.SetAttributes(attrMaxTokens.Int(info.MaxTokens))
			}
		},
		send: func(ctx context.Context, cand inference.Candidate, rw rewritten) (*http.Request, error) {
			return m.request(ctx, g, gen, cand, rw)
		},
	}
	x.narrow = func(cand inference.Candidate) bool {
		pl := plans.of(cand)
		return searchModel(cand) || ask != nil && (pl == nil || pl.route.Mode != upstream.WebSearchOff)
	}
	x.body = func(cand inference.Candidate) ([]byte, error) {
		upD := translate.For(cand.Endpoint.Dialect, cand.Endpoint.Compat)
		var upBody []byte
		var err error
		if pl := plans.of(cand); pl != nil {
			upBody, err = pl.body(body, c.dialect, cand, g.maxTokens(cand, info.MaxTokens, input), stream)
		} else {
			upBody, err = translate.Request(body, c.dialect, upD, cand.Target.Model, g.maxTokens(cand, info.MaxTokens, input), stream, cand.Endpoint.Passthrough)
		}
		if err != nil && translate.IsMalformed(err) {
			rec.Status = g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request body does not fit the "+c.name+" API: "+err.Error(), 0)
			return nil, errAnswered
		}
		return upBody, err
	}
	x.larger = func(cand inference.Candidate) []inference.Candidate {
		// A target with a larger window may take what this one could not;
		// the estimate stands for a window unknown.
		limit := cand.Window
		if limit == 0 {
			limit = input + info.MaxTokens
		}
		return g.health.Larger(x.cands, x.tried, limit)
	}
	x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
		guard := policies.answer()
		if pl := plans.of(s.cand); pl != nil && pl.ad != nil {
			sr := &searchRelay{g: g, pl: pl, client: c.dialect, clientModel: named(s.cand), stream: stream, includeUsage: info.IncludeUsage, admin: p.IsAdmin(),
				guard: guard, input: input, left: x.left}
			return sr.relay(w, a, s)
		}
		if m.turnState {
			if state := a.Response.Header.Get("X-Codex-Turn-State"); state != "" {
				w.Header().Set("X-Codex-Turn-State", state)
			}
			copyCodexHeaders(w.Header(), a.Response.Header)
		}
		if m.planLimits {
			g.observePlan(s.ctx, s.cand, p, r.Header.Get("ChatGPT-Account-ID"), a.Response.Header)
		}
		from := s.errorDialect
		if !stream {
			data, err := s.readResponse(a.Response.Body)
			if err != nil {
				return err
			}
			if g.zhipuRejection(s, a.Response.StatusCode, data) {
				return writeRestricted(w, s, c.dialect)
			}
			out, usage, err := translate.Response(data, from, c.dialect, named(s.cand))
			s.answered(data, from, usage, input, err)
			if err != nil {
				s.broke = "upstream_response"
				if _, reported := translate.UpstreamErrorOf(err); reported {
					s.failed = data
					return err
				}
				g.o.Logger.WarnContext(s.ctx, "upstream response cannot be translated", slog.Any("error", err))
				return err
			}
			out, ok, err := guard.body(w, s, c.dialect, out)
			if !ok {
				return err
			}
			s.status = http.StatusOK
			writeJSON(w, http.StatusOK, out)
			return nil
		}
		events := g.o.Wire.Events(s.cand.Endpoint, a.Response.Body)
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		s.status = http.StatusOK
		relay := &streamRelay{src: events, streamWriter: newStreamWriter(w, g.o.StreamIdleTimeout), attempt: a}
		used, err := translate.Stream(s.ctx, relay, from, guard.dialect(c.dialect), relay, named(s.cand), info.IncludeUsage)
		s.settle(used, input)
		if err = guard.ended(s, err); err != nil {
			s.broke = "stream"
		}
		return err
	}
	x.forward()
	if rec.ErrorKind == "" && stuck.key != "" && rec.Status == http.StatusOK && x.answered != nil {
		g.router.Affinity().Set(ctx, stuck.key, x.answered.ID(), g.o.now(), stuck.ttl)
	}
}

// measure records how fast its target answered a request that succeeded: the time
// from sending it to the first byte the client got, and for a stream the
// output speed after it.
func (g *Gateway) measure(s *attemptState, rec *usage.Record, a *lane.Attempt, stream bool) {
	if rec.Status != http.StatusOK || rec.ErrorKind != "" || !a.Written() {
		return
	}
	gen, output := time.Duration(0), s.usage.Output
	if stream {
		gen = a.Ended.Sub(a.FirstByte)
		if s.usage.Reasoning > 0 && !s.tally.ThinkingShown && !s.tally.Spoke.IsZero() {
			// Reasoning that is not shown is mostly over at the first
			// byte: the words alone say how fast the model writes.
			gen, output = a.Ended.Sub(s.tally.Spoke), output-s.usage.Reasoning
		}
	}
	g.health.Observe(s.cand, g.o.now(), max(a.FirstByte.Sub(a.Sent), 0), output, gen)
}

// providerRejected is what a member who is no admin reads instead of a
// provider's own message, which can name the account weir calls it with.
const providerRejected = "the provider rejected the request"

// giveUp answers a request no target served: with the last upstream
// error, in the client's dialect or with raw as the upstream sent it, or
// else weir's own.
func (g *Gateway) giveUp(w http.ResponseWriter, d translate.Dialect, rec *usage.Record, model string, last *failure, why inference.Unavailable, raw bool) {
	switch {
	case last != nil && last.status > 0 && last.dialect != nil:
		status, data := last.status, last.body
		if last.restricted {
			status, data = restrictedError(d)
		} else if data == nil {
			_, data = translate.Error(d, last.kind, status, providerRejected)
		} else if !raw {
			status, data = translate.UpstreamError(last.status, last.body, last.dialect, d)
		}
		if last.retryAfter != "" {
			w.Header().Set("Retry-After", last.retryAfter)
		}
		writeJSON(w, status, data)
		rec.Status, rec.ErrorKind = status, kindName(last.kind)
		if last.status == http.StatusPaymentRequired {
			rec.ErrorKind = inference.OutOfCredit
		}
	case last != nil && last.message != "":
		rec.Status = g.fail(w, d, last.kind, last.status, last.message, 0)
		rec.ErrorKind = unpricedFeature
	case last != nil && last.status > 0:
		rec.Status = g.fail(w, d, last.kind, last.status, "no provider of model "+strconvQuote(model)+" can take this request", 0)
		rec.ErrorKind = kindName(last.kind)
	case why.Unpaid:
		// What the vendor answers, and no Retry-After: waiting pays nothing.
		// The dialects know no 402 and would write a 403.
		_, data := translate.Error(d, translate.KindPermission, http.StatusPaymentRequired,
			"every provider of model "+strconvQuote(model)+" is out of credit")
		writeJSON(w, http.StatusPaymentRequired, data)
		rec.Status, rec.ErrorKind = http.StatusPaymentRequired, inference.OutOfCredit
	case why.RateLimit:
		rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests,
			"every provider of model "+strconvQuote(model)+" is rate limited", why.RetryAt.Sub(g.o.now()))
		rec.ErrorKind = "rate_limit"
	default:
		rec.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable,
			"no provider of model "+strconvQuote(model)+" is available", max(time.Second, why.RetryAt.Sub(g.o.now())))
		rec.ErrorKind = "unavailable"
	}
}

// unpriced refuses a request under a budget that no target can price.
func (g *Gateway) unpriced(w http.ResponseWriter, d translate.Dialect, rec *usage.Record, model string) {
	rec.ErrorKind = "unpriced"
	rec.Status = g.fail(w, d, translate.KindPermission, http.StatusForbidden,
		"model "+strconvQuote(model)+" has no price, and this key is under a spending limit; an admin can price it with weir admin models set, or configure pricing.fallback", 0)
}

// reserve holds an estimate on the budgets, or writes the error.
func (g *Gateway) reserve(ctx context.Context, w http.ResponseWriter, d translate.Dialect, call *inference.Call, st *inference.State, estimate toll.Amount) bool {
	rec := call.Record
	err := call.Reserve(ctx, g.o.Budget, estimate)
	if exceeded, ok := errors.AsType[*budget.Exceeded](err); ok {
		g.overBudget(w, d, rec, st, exceeded)
		return false
	}
	if err != nil {
		g.budgetUnavailable(ctx, w, d, rec, err)
		return false
	}
	budgetReserved(ctx, estimate)
	return true
}

// budgetUnavailable refuses a request whose budgets cannot be checked.
func (g *Gateway) budgetUnavailable(ctx context.Context, w http.ResponseWriter, d translate.Dialect, rec *usage.Record, err error) {
	g.o.Logger.ErrorContext(ctx, "budget reservation failed", slog.Any("error", err), slog.String("request_id", rec.RequestID))
	rec.ErrorKind = "budget_unavailable"
	rec.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, "budgets cannot be checked right now", time.Second)
}

// overBudget refuses a request that does not fit a budget.
func (g *Gateway) overBudget(w http.ResponseWriter, d translate.Dialect, rec *usage.Record, st *inference.State, e *budget.Exceeded) {
	rec.ErrorKind = "budget"
	rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests, budgetMessage(e, st), e.RetryAfter(g.o.now()))
}

func budgetReserved(ctx context.Context, estimate toll.Amount) {
	trace.SpanFromContext(ctx).AddEvent("budget reserved", trace.WithAttributes(attrBudgetEstimate.Float64(float64(estimate)/1e9)))
}

func budgetMessage(e *budget.Exceeded, st *inference.State) string {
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
		case spend.SubjectResources:
			who = "this resource"
		}
	}
	return fmt.Sprintf("the %s spending limit of %s ($%s) is reached", e.Limit.Window, who, e.Limit.Max)
}

// headers sets an upstream request's headers, except the credential.
func (g *Gateway) headers(req, client *http.Request, c inference.Candidate, stream bool) {
	h := req.Header
	h.Set("Content-Type", "application/json")
	switch {
	case stream && c.Endpoint.Platform == upstream.PlatformBedrock:
		h.Set("Accept", "application/vnd.amazon.eventstream")
	case stream:
		h.Set("Accept", "text/event-stream")
	default:
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "weir/"+g.o.Version)
	// Vertex AI and Bedrock take the version and beta flags in the body.
	if c.Endpoint.Dialect == upstream.DialectAnthropic && c.Endpoint.Platform == "" {
		version := "2023-06-01"
		if v := client.Header.Get("Anthropic-Version"); v != "" {
			version = v
		}
		h.Set("Anthropic-Version", version)
		if v := client.Header.Values("Anthropic-Beta"); len(v) > 0 && client.Header.Get("Anthropic-Version") != "" {
			h["Anthropic-Beta"] = v
		}
	}
	for k, v := range c.Up.Headers {
		h.Set(k, v)
	}
}

// rateLimit cools the credential and returns a Retry-After value covering
// that wait, even on the first 429 or a later turn of a search loop.
func (g *Gateway) rateLimit(ctx context.Context, c inference.Candidate, headers http.Header) string {
	now := g.o.now()
	wait, ok := resetAfter(headers, now)
	if !ok {
		wait = g.o.RateLimitCooldown
	}
	wait = min(max(wait, time.Second), g.o.MaxCooldown)
	g.cooldown(ctx, c, wait, inference.Cooling{RateLimit: true}, false)
	g.o.Metrics.cooldown(ctx, c, "rate_limit")
	note(ctx, cooldownAttrs("rate_limit", wait)...)
	g.o.Logger.InfoContext(ctx, "upstream rate limit", slog.String("target", c.TargetID()),
		slog.String("credential", c.Label()), slog.Duration("cooldown", wait))
	if hint, valid := lane.RetryAfter(headers, now); valid && hint >= wait {
		return headers.Get("Retry-After")
	}
	return strconv.Itoa(int((wait + time.Second - 1) / time.Second))
}

// judge decides what an upstream error means for the target and its
// credential, and whether another target or credential may take the
// request, with the upstream's message. Rate limits, refusals and 403s
// belong to one credential, as do 402s; an overload to the target, whichever
// credential calls it.
func (g *Gateway) judge(ctx context.Context, c inference.Candidate, d translate.Dialect, resp *http.Response, body []byte) (translate.Kind, string, bool) {
	kind, msg := translate.Classify(resp.StatusCode, body, d)
	status := resp.StatusCode
	switch {
	case status == http.StatusTooManyRequests || kind == translate.KindRateLimit:
		if resp.Header == nil {
			resp.Header = make(http.Header)
		}
		resp.Header.Set("Retry-After", g.rateLimit(ctx, c, resp.Header))
		return translate.KindRateLimit, msg, true
	case status == 529 || status == http.StatusServiceUnavailable || kind == translate.KindOverloaded:
		g.cooldown(ctx, c, g.o.OverloadCooldown, inference.Cooling{}, true)
		g.o.Metrics.cooldown(ctx, c, "overload")
		note(ctx, cooldownAttrs("overload", g.o.OverloadCooldown)...)
		return translate.KindOverloaded, msg, true
	case status == http.StatusUnauthorized || (status == http.StatusForbidden && kind == translate.KindAuthentication):
		g.disable(ctx, c, fmt.Sprintf("upstream refused the credential with %d: %s", status, truncate(msg, 200)))
		return kind, msg, true
	case status == http.StatusPaymentRequired:
		// The account is out of credit, or has no billing for this model:
		// vendors sell some models one by one, so the credential keeps its
		// others. The prober ends it once the account is paid for.
		g.cooldown(ctx, c, g.o.MaxCooldown, inference.Cooling{Unpaid: true}, false)
		g.o.Metrics.cooldown(ctx, c, inference.OutOfCredit)
		note(ctx, cooldownAttrs(inference.OutOfCredit, g.o.MaxCooldown)...)
		g.outOfCredit(ctx, c, truncate(msg, 200))
		return kind, msg, true
	case status == http.StatusForbidden:
		// Often a model or region the account cannot use; try another.
		g.cooldown(ctx, c, g.o.MaxCooldown, inference.Cooling{}, false)
		g.o.Metrics.cooldown(ctx, c, "forbidden")
		note(ctx, cooldownAttrs("forbidden", g.o.MaxCooldown)...)
		return kind, msg, true
	case status == http.StatusNotFound:
		return kind, msg, true
	case status == http.StatusRequestTimeout || status >= 500:
		g.health.Failure(c)
		return kind, msg, true
	}
	return kind, msg, false
}

// cooldown keeps c's credential, or with wide its whole target, out for
// d, in this process at once and through the cooldown store in the
// others.
func (g *Gateway) cooldown(ctx context.Context, c inference.Candidate, d time.Duration, why inference.Cooling, wide bool) {
	id, until := g.health.Cooldown(c, d, why, wide)
	if g.o.Cooldowns == nil {
		return
	}
	cd := upstream.Cooldown{Target: id, Until: until, RateLimit: why.RateLimit, Unpaid: why.Unpaid}
	inference.Background(ctx, 5*time.Second, func(ctx context.Context) {
		if err := g.o.Cooldowns.SetCooldown(ctx, cd); err != nil {
			g.o.Logger.WarnContext(ctx, "cannot share a cooldown", slog.String("target", cd.Target), slog.Any("error", err))
		}
	})
}

// outOfCredit logs and tells that a vendor wants c's account paid for.
func (g *Gateway) outOfCredit(ctx context.Context, c inference.Candidate, reason string) {
	g.o.Logger.WarnContext(ctx, "upstream account out of credit", slog.String("target", c.TargetID()),
		slog.String("credential", c.Label()), slog.String("reason", reason))
	if g.o.OutOfCredit == nil {
		return
	}
	inference.Background(ctx, 10*time.Second, func(ctx context.Context) {
		g.o.OutOfCredit(ctx, c.Up.Name, c.Label(), c.Target.Model, reason)
	})
}

// disable turns off c's credential, or the provider when it has none, in
// this process at once and in the database for the others.
func (g *Gateway) disable(ctx context.Context, c inference.Candidate, reason string) {
	if c.Cred != nil {
		note(ctx, attrDisabled.String("credential"))
		g.health.DisableCred(c.Cred.ID)
		g.shared.forget(c.Cred.ID)
		g.o.Metrics.disableCredential(ctx, c.Up.Name, c.Cred.Label)
		g.o.Logger.WarnContext(ctx, "credential disabled", slog.String("provider", c.Up.Name),
			slog.String("credential", c.Cred.Label), slog.String("reason", reason))
	} else {
		note(ctx, attrDisabled.String("provider"))
		g.health.Disable(c.Up.Name)
		g.o.Metrics.disable(ctx, c.Up.Name)
		g.o.Logger.WarnContext(ctx, "provider disabled", slog.String("provider", c.Up.Name), slog.String("reason", reason))
	}
	if g.o.Disabler == nil {
		return
	}
	inference.Background(ctx, 10*time.Second, func(ctx context.Context) {
		var err error
		if c.Cred != nil {
			_, err = g.o.Disabler.DisableCredential(ctx, c.Up.ID, c.Cred.ID, reason)
		} else {
			_, err = g.o.Disabler.DisableProvider(ctx, c.Up.ID, reason)
		}
		if err != nil {
			g.o.Logger.ErrorContext(ctx, "cannot record that a credential is disabled", slog.String("provider", c.Up.Name),
				slog.String("credential", c.Label()), slog.Any("error", err))
		}
	})
}

func (g *Gateway) finish(ctx context.Context, call *inference.Call, metricRoute *routing.Route) {
	g.countTokens(ctx, call)
	event, err := call.Finish(ctx, g.o.now(), g.o.Recorder, g.o.OnSpend)
	if err != nil {
		g.o.Logger.ErrorContext(ctx, "cannot settle a budget hold", slog.String("request_id", call.Record.RequestID), slog.Any("error", err))
	} else if event != "" {
		trace.SpanFromContext(ctx).AddEvent(event)
	}
	if rec := call.Record; rec.Cost > 0 && rec.Credential != "" {
		g.router.AddSpend(rec.Provider, rec.Credential, rec.CreatedAt, rec.Cost)
	}
	labels := *call.Record
	switch {
	case metricRoute == nil:
		labels.Route = "unknown"
	case metricRoute.Name == "":
		labels.Route, labels.UpstreamModel = "direct", "direct"
	default:
		labels.Route = metricRoute.Name
	}
	g.o.Metrics.request(ctx, &labels, call.Caller.Member.Name)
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

// truncate cuts s to at most n bytes of valid UTF-8, never inside a
// character: PostgreSQL refuses text that is not valid UTF-8.
func truncate(s string, n int) string {
	return strings.ToValidUTF8(s[:min(len(s), n)], "")
}

func strconvQuote(s string) string { return strconv.Quote(truncate(s, 200)) }
