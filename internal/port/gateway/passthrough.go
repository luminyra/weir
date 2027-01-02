package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"net/http"
	"time"
	"uuid"

	"github.com/luminyra/lane"
	"github.com/luminyra/toll"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// passAPI is an API that weir passes through to providers that speak it,
// changing only the model: embeddings, rerank and decisions.
type passAPI struct {
	// kind is the kind of route the API serves.
	kind string
	// endpoint is the endpoint dialect that serves it.
	endpoint string
	op       upstream.Op
	// name is the client API in the usage record and the operation.
	name string
	// usage reads the tokens an answer used; false leaves them estimated.
	usage func([]byte) (translate.Usage, bool)
}

var (
	embeddingsAPI = passAPI{routing.KindEmbedding, upstream.DialectOpenAI, upstream.OpEmbed, routing.KindEmbedding, inputUsage}
	rerankAPI     = passAPI{routing.KindRerank, upstream.EndpointRerank, upstream.OpRerank, routing.KindRerank, inputUsage}
	// decisionsAPI is OpenAI's Decisions API. It has no route kind of its
	// own: chat routes serve it, through the targets whose provider has a
	// decisions endpoint.
	decisionsAPI = passAPI{routing.KindChat, upstream.EndpointDecisions, upstream.OpDecide, "decisions", decisionsUsage}
)

// errorDialect is the dialect weir's own errors, and the upstream errors
// it classifies, take on the passthrough APIs.
var errorDialect = translate.For(upstream.DialectOpenAI, true)

// passCandidates lists the targets of a route whose provider has an
// endpoint that can do an operation, each with every credential of its
// provider.
func (g *Gateway) passCandidates(st *inference.State, rt *routing.Route, endpoint string, op upstream.Op) []inference.Candidate {
	return inference.Expand(st, rt, func(up *inference.Upstream, t routing.Target) (upstream.Endpoint, bool) {
		e, ok := up.Endpoints[endpoint]
		return e, ok && g.o.Wire.URL(e, op, t.Model, false) != ""
	})
}

// admission is a request of an API with routes of its own kind, admitted
// to a route: the snapshot, the route and the targets that can serve it.
type admission struct {
	st    *inference.State
	rt    *routing.Route
	cands []inference.Candidate
}

// admitRoute admits a request for model to a route of a kind, as the
// generation APIs do: the key's grants, the route, the account the
// client selects, the key's rate limits, the targets whose provider has
// an endpoint for the operation and, under a budget, a price. It answers
// the client when it does not admit the request, and sets metricRoute to
// the route the metrics name.
func (g *Gateway) admitRoute(ctx context.Context, w http.ResponseWriter, r *http.Request, d translate.Dialect, call *inference.Call, span trace.Span,
	model, kind, endpoint string, op upstream.Op, metricRoute **routing.Route) (admission, bool) {
	p, rec := call.Caller, call.Record
	if model == "" {
		rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "model is required", 0)
		return admission{}, false
	}
	st := g.State()
	if !p.Allows(model) {
		rec.Status = g.fail(w, d, translate.KindPermission, http.StatusForbidden, "this key may not use model "+strconvQuote(model), 0)
		return admission{}, false
	}
	rt, ok := st.RouteFor(model, g.o.AllowDirect || p.IsAdmin(), kind)
	if !ok {
		rec.Status = g.fail(w, d, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return admission{}, false
	}
	// Direct routes synthesize their names from untrusted input.
	*metricRoute, _ = st.Route(model, false)
	if *metricRoute == nil {
		*metricRoute = &routing.Route{}
	}
	rt, ok = st.SelectAccount(rt, r.Header.Get("X-Weir-Account"))
	if !ok {
		rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, accountRequired, 0)
		return admission{}, false
	}
	if !p.AllowsRoute(st, rt) {
		rec.ErrorKind = "provider_scope"
		rec.Status = g.fail(w, d, translate.KindPermission, http.StatusForbidden, "this application may not use any upstream for model "+strconvQuote(model), 0)
		return admission{}, false
	}
	if !g.limit(ctx, p.Key) {
		rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
		rec.ErrorKind = "key_rate_limit"
		return admission{}, false
	}
	if ok, wait := g.admitTokens(ctx, p.Key); !ok {
		rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests, "this key's token rate limit is exceeded", wait)
		rec.ErrorKind = "key_token_limit"
		return admission{}, false
	}
	cands := p.FilterProviders(g.passCandidates(st, rt, endpoint, op))
	resolved(span, rt.Name, len(cands))
	if len(cands) == 0 {
		what := kind
		switch op {
		case upstream.OpDecide:
			what = "decision"
		case upstream.OpTranslate:
			what = "translation"
		case upstream.OpImageEdit:
			what = "multipart image edit"
		case upstream.OpImageEditJSON:
			what = "JSON image edit"
		}
		rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
			"no provider of model "+strconvQuote(model)+" serves "+what+" requests", 0)
		return admission{}, false
	}
	if cands = g.router.Priced(g.o.Budget != nil && !call.Durable(g.o.Ledger), call.Budgets, cands, rec.CreatedAt); len(cands) == 0 {
		g.unpriced(w, d, rec, model)
		return admission{}, false
	}
	return admission{st: st, rt: rt, cands: cands}, true
}

// pass serves POST /v1/embeddings, POST /v1/rerank and POST
// /v1/decisions: it routes the request like a generation, with the same
// keys, budgets and failover, sends it with the target's model and
// returns the provider's answer as it is. Only input tokens are priced.
func (g *Gateway) pass(api passAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := clientOpenAI.dialect
		start, begin := g.o.now(), time.Now()
		reqID := requestID(r)
		w.Header().Set("X-Request-Id", reqID)
		rec := &usage.Record{
			ID: uuid.NewV7(), CreatedAt: start, RequestID: reqID, ClientDialect: api.name,
			ClientIP: clientIP(r), UserAgent: truncate(r.UserAgent(), 256), Session: session(r),
		}
		ctx, span := g.startRequest(r.Context(), w.Header(), rec)
		var p *Principal
		defer func() { endRequest(span, rec, p) }()
		r = r.WithContext(ctx)
		p, ok := g.authenticate(w, r, d)
		if !ok {
			return
		}
		call := inference.Begin(p, rec)
		var metricRoute *routing.Route
		w, cut := g.hold(ctx, w, d, call)
		defer cut()
		defer func() { g.finish(ctx, call, metricRoute) }()

		body, status := g.readBody(w, r, d)
		if status != 0 {
			rec.Status = status
			return
		}
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(body, &fields); err != nil {
			rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not a JSON object", 0)
			return
		}
		var model string
		_ = json.Unmarshal(fields["model"], &model)
		rec.Route = model
		if !g.nameEndUser(w, r, d, call, func() string { return fieldsEndUser(fields) }) {
			return
		}
		adm, ok := g.admitRoute(ctx, w, r, d, call, span, model, api.kind, api.endpoint, api.op, &metricRoute)
		if !ok {
			return
		}
		st, rt, cands := adm.st, adm.rt, adm.cands
		policies, ok := g.contentPolicies(w, d, st, p, rt, rec)
		if !ok {
			return
		}
		if policies != nil {
			if body, ok = policies.checkBody(ctx, w, d, body); !ok {
				return
			}
			fields = nil
			_ = json.Unmarshal(body, &fields) // checked above
		}
		input := estimateTokens(body)
		// Only session stickiness applies: weir keeps no cache affinity
		// for embeddings, rerank or decisions.
		stuck := g.sticky(rt, p, r, body, false)
		x := &exchange{g: g, w: w, r: r, span: span, call: call, st: st, route: rt, start: start, begin: begin, model: model,
			dialect: d, raw: true, op: api.op, opName: operation(api.name),
			cands: cands, strategy: rt.Strategy, seed: stuck.seed, input: input,
			estimate: func(_ inference.Candidate, price toll.Price, found bool, d demand) toll.Amount {
				return inference.Estimate(price, found, usage.Tokens{Input: int64(input)}, d.tier)
			},
			errorDialect: func(inference.Candidate) translate.Dialect { return errorDialect },
		}
		x.body = func(cand inference.Candidate) ([]byte, error) {
			upBody, err := passBody(fields, cand.Target.Model, api.kind == routing.KindRerank && cand.Up.Preset == "voyage")
			if err != nil {
				rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body cannot be sent: "+err.Error(), 0)
				return nil, errAnswered
			}
			return upBody, nil
		}
		x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
			data, err := s.readResponse(a.Response.Body)
			if err != nil {
				return err
			}
			u, ok := api.usage(data)
			if !ok {
				u = translate.Usage{Input: int64(input)}
			}
			s.usage, s.estimated = u, !ok
			if ct := a.Response.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			s.status = a.Response.StatusCode
			w.WriteHeader(a.Response.StatusCode)
			_, err = w.Write(data)
			return err
		}
		x.forward()
	}
}

// passBody is the request with the target's model. Rerank requests name
// the number of results top_n, as Cohere, Jina and most others do; with
// topK, as Voyage does, top_k.
func passBody(fields map[string]jsontext.Value, model string, topK bool) ([]byte, error) {
	out := maps.Clone(fields)
	m, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	out["model"] = m
	from, to := "top_k", "top_n"
	if topK {
		from, to = to, from
	}
	if v, ok := out[from]; ok {
		if _, set := out[to]; !set {
			out[to] = v
		}
		delete(out, from)
	}
	return json.Marshal(out, json.Deterministic(true))
}

// inputUsage is the usage of an embeddings or rerank answer: its input
// tokens.
func inputUsage(data []byte) (translate.Usage, bool) {
	n, ok := inputTokens(data)
	return translate.Usage{Input: n}, ok
}

// decisionsUsage is the usage of a Decisions API answer. Its input_tokens
// include the cache reads and writes, which weir counts apart; the 30
// minute writes OpenAI prices as its other models' cache writes count as
// five-minute ones, as on its other APIs. It has no output tokens.
func decisionsUsage(data []byte) (translate.Usage, bool) {
	var a struct {
		Usage *struct {
			InputTokens        int64 `json:"input_tokens"`
			InputTokensDetails struct {
				CachedTokens     int64 `json:"cached_tokens"`
				CacheWriteTokens int64 `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &a) != nil || a.Usage == nil || a.Usage.InputTokens <= 0 {
		return translate.Usage{}, false
	}
	d := a.Usage.InputTokensDetails
	read, write := max(0, d.CachedTokens), max(0, d.CacheWriteTokens)
	return translate.Usage{
		Input:        max(0, a.Usage.InputTokens-read-write),
		CacheRead:    read,
		CacheWrite5m: write,
	}, true
}

// inputTokens reads the input tokens from an embeddings or rerank
// answer, wherever its vendor puts them.
func inputTokens(data []byte) (int64, bool) {
	var a struct {
		Usage struct {
			PromptTokens *int64 `json:"prompt_tokens"`
			TotalTokens  *int64 `json:"total_tokens"`
		} `json:"usage"`
		Meta struct {
			Tokens struct {
				InputTokens *int64 `json:"input_tokens"`
			} `json:"tokens"`
			BilledUnits struct {
				InputTokens *int64 `json:"input_tokens"`
			} `json:"billed_units"`
		} `json:"meta"`
		Tokens struct {
			InputTokens *int64 `json:"input_tokens"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &a) != nil {
		return 0, false
	}
	for _, n := range []*int64{a.Usage.PromptTokens, a.Usage.TotalTokens, a.Meta.Tokens.InputTokens, a.Meta.BilledUnits.InputTokens, a.Tokens.InputTokens} {
		if n != nil && *n > 0 {
			return *n, true
		}
	}
	return 0, false
}
