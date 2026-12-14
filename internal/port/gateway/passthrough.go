package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/core"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/pricing"
	"github.com/luminyra/weir/internal/provider"
	"github.com/luminyra/weir/internal/translate"
)

// passAPI is an API that weir passes through to providers that speak it,
// changing only the model: embeddings and rerank.
type passAPI struct {
	// kind is the kind of route the API serves.
	kind string
	// endpoint is the endpoint dialect that serves it.
	endpoint string
	op       provider.Op
}

var (
	embeddingsAPI = passAPI{core.KindEmbedding, core.DialectOpenAI, provider.OpEmbed}
	rerankAPI     = passAPI{core.KindRerank, core.EndpointRerank, provider.OpRerank}
)

// errorDialect is the dialect weir's own errors, and the upstream errors
// it classifies, take on the passthrough APIs.
var errorDialect = translate.For(core.DialectOpenAI, true)

// passCandidates lists the targets of a route whose provider has the
// API's endpoint, each with every credential of its provider.
func passCandidates(st *State, rt *core.Route, api passAPI) []candidate {
	return expand(st, rt, func(up *Upstream, t core.Target) (provider.Endpoint, bool) {
		e, ok := up.Endpoints[api.endpoint]
		return e, ok && e.URL(api.op, t.Model, false) != ""
	})
}

// pass serves POST /v1/embeddings and POST /v1/rerank: it routes the
// request like a generation, with the same keys, budgets and failover,
// sends it with the target's model and returns the provider's answer as
// it is. Only input tokens are priced.
func (g *Gateway) pass(api passAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := clientOpenAI.dialect
		start := g.o.now()
		reqID := requestID(r)
		w.Header().Set("X-Request-Id", reqID)
		rec := &usage.Record{
			ID: uuid.NewV7(), CreatedAt: start, RequestID: reqID, ClientDialect: api.kind,
			ClientIP: clientIP(r), UserAgent: truncate(r.UserAgent(), 256), Session: session(r),
		}
		ctx, span := g.startRequest(r.Context(), rec)
		var p *Principal
		defer func() { endRequest(span, rec, p) }()
		r = r.WithContext(ctx)
		p, ok := g.authenticate(w, r, d)
		if !ok {
			return
		}
		call := inference.Begin(p, rec)
		defer g.finish(ctx, call)

		body, ok := g.readBody(w, r, d)
		if !ok {
			rec.Status = http.StatusBadRequest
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
		if model == "" {
			rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "model is required", 0)
			return
		}
		st := g.State()
		if !p.Allows(model) {
			rec.Status = g.fail(w, d, translate.KindPermission, http.StatusForbidden, "this key may not use model "+strconvQuote(model), 0)
			return
		}
		rt, ok := st.RouteFor(model, g.o.AllowDirect || p.IsAdmin(), api.kind)
		if !ok {
			rec.Status = g.fail(w, d, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
			return
		}
		rt, ok = st.selectAccount(rt, r.Header.Get("X-Weir-Account"))
		if !ok {
			rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, accountRequired, 0)
			return
		}
		if !g.limit(ctx, p.Key) {
			rec.Status = g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
			rec.ErrorKind = "key_rate_limit"
			return
		}
		cands := passCandidates(st, rt, api)
		resolved(span, rt.Name, len(cands))
		if len(cands) == 0 {
			rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
				"no provider of model "+strconvQuote(model)+" serves "+api.kind+" requests", 0)
			return
		}

		if cands = g.priced(call.Budgets, cands, start); len(cands) == 0 {
			g.unpriced(w, d, rec, model)
			return
		}
		input := estimateTokens(body)
		// Embeddings and rerank warm no prompt cache: only session
		// stickiness applies.
		stuck := g.sticky(rt, p, r, body, false)
		tried := map[string]bool{}
		var last *failure
		var why unavailable
		g.retries.Deposit()
		for attempt := 0; attempt < g.o.MaxAttempts; attempt++ {
			cand, ok, reason := g.health.pick(cands, rt.Strategy, tried, stuck.seed, "", g.o.rnd)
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
			price, found, fallback := g.o.Prices.Resolve(cand.target.Model, cand.up.Preset, start)
			if !call.Reserved() && g.o.Budget != nil {
				if !g.reserve(ctx, w, d, call, st, pricing.Estimate(price, found, input, 0)) {
					return
				}
			}
			upBody, err := passBody(fields, cand.target.Model, api.kind == core.KindRerank && cand.up.Preset == "voyage")
			if err != nil {
				rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body cannot be sent: "+err.Error(), 0)
				return
			}
			actx, at := g.startAttempt(ctx, operation(api.kind), cand, attempt+1, false)
			sent := g.o.now()
			resp, err := g.call(actx, r, cand, api.op, upBody, false)
			if ce, ok := errors.AsType[*credentialError](err); ok {
				g.disable(actx, cand, "the credential cannot be used: "+truncate(ce.Error(), 200))
			}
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
					rec.Status = g.fail(w, d, translate.KindServer, http.StatusBadGateway, "upstream outcome unknown", 0)
					return
				}
				at.fail(outcomeFailover, "connection")
				continue
			}
			if resp.StatusCode/100 != 2 {
				data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
				resp.Body.Close()
				kind, _, retry := g.judge(actx, cand, errorDialect, resp, data)
				g.o.Metrics.upstreamError(actx, cand, resp.StatusCode, kindName(kind))
				last = &failure{status: resp.StatusCode, body: data, dialect: errorDialect, kind: kind, retryAfter: resp.Header.Get("Retry-After")}
				if retry {
					at.fail(outcomeFailover, kindName(kind))
					continue
				}
				at.fail(outcomeFailed, kindName(kind))
				break
			}
			g.health.success(cand)
			data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
			resp.Body.Close()
			if err != nil {
				rec.ErrorKind = "upstream_read"
				if ctx.Err() != nil {
					at.canceled()
					rec.Status = 499
					return
				}
				at.fail(outcomeFailed, rec.ErrorKind)
				rec.Status = g.fail(w, d, translate.KindServer, http.StatusBadGateway, "the provider's response broke off", 0)
				return
			}
			rec.TTFTMillis = int(g.o.now().Sub(start) / time.Millisecond)
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(data)
			rec.Status = resp.StatusCode
			n, ok := inputTokens(data)
			if !ok {
				n = int64(input)
			}
			rec.InputTokens = n
			rec.Cost, rec.Unpriced = pricing.Cost(price, found, translate.Usage{Input: n})
			rec.Unpriced = rec.Unpriced || fallback
			at.succeed(rec)
			g.measure(cand, rec, start, sent, 0, false)
			return
		}
		g.giveUp(w, d, rec, model, last, why, true)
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
