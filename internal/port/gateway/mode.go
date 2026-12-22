package gateway

import (
	"context"
	"net/http"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// mode is a way to forward a generation: with whose credentials. Each path
// has one, so that a request of one mode never takes a candidate or a
// credential of another. Routing, budgets and billing are the same in all.
type mode struct {
	// private marks answers that no cache may store.
	private bool
	// token returns the source of a linked account's access tokens; the mode
	// is off without one. Nil means that the mode needs none.
	token func(*Options) tokenSource
	// name is what the mode is called in errors.
	name string
	// ownLogin requires the caller's own sign-in to the upstream.
	ownLogin bool
	// linked marks candidates that are accounts the caller linked, of which
	// X-Weir-Account names one.
	linked bool
	// streamOnly refuses requests that do not stream.
	streamOnly bool
	// planLimits marks answers that carry the limits of the caller's plan,
	// and turnState those whose Codex headers the client reads.
	planLimits, turnState bool
	// candidates returns the candidates of a route for a request.
	candidates func(*inference.State, *routing.Route, *generation) []inference.Candidate
	// request builds the upstream request of a candidate.
	request func(context.Context, *Gateway, *generation, inference.Candidate, rewritten) (*http.Request, error)
}

// tokenSource returns the current access token of a credential that a
// member linked.
type tokenSource func(ctx context.Context, credential, owner uuid.UUID) (string, error)

// generation is what the modes read of a request.
type generation struct {
	r        *http.Request
	caller   *Principal
	client   string // the client's dialect
	stateful bool
	stream   bool
	// ask is the web search the request asks for, if any. The candidates of
	// the pool come with plans for it and with the targets it refused.
	ask     *websearch.Ask
	plans   searchPlans
	refused []searchRefused
}

var (
	// poolMode sends requests with the providers' shared credentials.
	poolMode = mode{candidates: poolCandidates, request: poolRequest}
	// codexMode passes on the ChatGPT sign-in of the caller's Codex client.
	codexMode = mode{private: true, ownLogin: true, planLimits: true, turnState: true,
		candidates: func(st *inference.State, rt *routing.Route, gen *generation) []inference.Candidate {
			return codexCandidates(st, rt, gen.caller)
		},
		request: func(ctx context.Context, _ *Gateway, gen *generation, _ inference.Candidate, rw rewritten) (*http.Request, error) {
			return codexRequest(ctx, gen.r, http.MethodPost, "/responses", rw.body, gen.stream)
		}}
	// chatGPTMode spends the ChatGPT plan that the caller linked.
	chatGPTMode = mode{private: true, name: "ChatGPT Plan", linked: true, streamOnly: true, planLimits: true,
		token: func(o *Options) tokenSource { return o.ChatGPTToken },
		candidates: func(st *inference.State, rt *routing.Route, gen *generation) []inference.Candidate {
			return linkedCandidates(st, rt, gen.caller, upstream.PresetChatGPT, upstream.DialectResponses, chatGPTBase)
		},
		request: chatGPTRequest}
	// claudeMode bills the Claude organization that the caller linked.
	claudeMode = mode{private: true, name: "Claude OAuth", linked: true,
		token: func(o *Options) tokenSource { return o.ClaudeToken },
		candidates: func(st *inference.State, rt *routing.Route, gen *generation) []inference.Candidate {
			return linkedCandidates(st, rt, gen.caller, upstream.PresetClaude, upstream.DialectAnthropic, claudeBase)
		},
		request: claudeRequest}
)

// enabled reports whether the mode serves, or answers that it does not and
// returns the status.
func (m *mode) enabled(g *Gateway, w http.ResponseWriter, d translate.Dialect) (int, bool) {
	if m.private {
		w.Header().Set("Cache-Control", "no-store")
	}
	if m.token != nil && m.token(&g.o) == nil {
		return g.fail(w, d, translate.KindNotFound, http.StatusNotFound, m.name+" is not enabled", 0), false
	}
	return 0, true
}

func poolCandidates(st *inference.State, rt *routing.Route, gen *generation) []inference.Candidate {
	if gen.ask == nil {
		return gen.caller.FilterProviders(inference.Candidates(st, rt, gen.client, gen.stateful))
	}
	var cands []inference.Candidate
	cands, gen.plans, gen.refused = searchCandidates(st, rt, gen.client, gen.ask)
	return gen.caller.FilterProviders(cands)
}

func poolRequest(ctx context.Context, g *Gateway, gen *generation, cand inference.Candidate, rw rewritten) (*http.Request, error) {
	if pl := gen.plans.of(cand); pl != nil && pl.ad != nil {
		return g.searchRequest(ctx, gen.r, cand, pl, rw.body, gen.stream, rw.headers)
	}
	return g.request(ctx, gen.r, cand, upstream.OpGenerate, rw.body, gen.stream, rw.headers)
}
