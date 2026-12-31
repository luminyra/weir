package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/luminyra/lane"
	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// searchPlan is how one target serves a request that asks to search the
// web.
type searchPlan struct {
	ask   *websearch.Ask
	route upstream.SearchRoute
	// ad is the native adapter; nil when the target searches as the
	// request is translated, or not at all.
	ad   *websearch.Adapter
	opts map[string]jsontext.Value
}

// searchPlans are the plans of a request's targets, by target ID.
type searchPlans map[string]*searchPlan

func (p searchPlans) of(c inference.Candidate) *searchPlan {
	if p == nil {
		return nil
	}
	return p[c.TargetID()]
}

// searchRefused is a target left out of a request that asks to search,
// with its reason, one of upstream's Search* codes.
type searchRefused struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Reason   string `json:"reason"`
}

// searchCandidates lists the targets of a route that can serve a request
// that asks to search, each on the endpoint of its search mechanism, with
// the targets left out and why.
func searchCandidates(st *inference.State, rt *routing.Route, client string, ask *websearch.Ask) ([]inference.Candidate, searchPlans, []searchRefused) {
	plans := searchPlans{}
	var refused []searchRefused
	refuse := func(up *inference.Upstream, t routing.Target, why string) (upstream.Endpoint, bool) {
		r := searchRefused{Provider: up.Name, Model: t.Model, Reason: why}
		if !slices.Contains(refused, r) {
			refused = append(refused, r)
		}
		return upstream.Endpoint{}, false
	}
	cands := inference.Expand(st, rt, func(up *inference.Upstream, t routing.Target) (upstream.Endpoint, bool) {
		if up.Preset == upstream.PresetCodex || upstream.BrowserLinked(up.Preset) {
			return upstream.Endpoint{}, false
		}
		route, why := upstream.ResolveWebSearch(&up.Provider, up.Endpoints, client, t.Model, rt.WebSearch, ask.Stateful, ask.Extension)
		if ask.Vendor && why != upstream.SearchRejected && route.Mode != upstream.WebSearchOff {
			// The request already searches as its vendor does, and goes as it
			// came to the endpoint it would go to anyway.
			e, ok := upstream.Choose(up.Endpoints, client, t.Model, ask.Stateful)
			if !ok {
				return refuse(up, t, upstream.SearchNoAdapter)
			}
			route, why = upstream.SearchRoute{Endpoint: e}, ""
		}
		switch {
		case why != "":
			return refuse(up, t, why)
		case route.Mode == "" && ask.Extension:
			// weir_web_search asks for a vendor's own search, never a
			// translation that may lose it.
			return refuse(up, t, upstream.SearchNoNative)
		case route.Mode == upstream.WebSearchOff && ask.Extension && ask.Search.Required:
			return refuse(up, t, upstream.SearchNoForce)
		}
		pl := &searchPlan{ask: ask, route: route}
		if route.Mode == upstream.WebSearchNative {
			ad, ok := websearch.Lookup(route.Adapter)
			if !ok {
				return refuse(up, t, upstream.SearchNoNative)
			}
			pl.ad = ad
			if up.WebSearch != nil {
				pl.opts = up.WebSearch.Options
			}
		}
		plans[strings.ToLower(up.Name)+"|"+t.Model] = pl
		return route.Endpoint, true
	})
	slices.SortFunc(refused, func(a, b searchRefused) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Reason, b.Reason))
	})
	return cands, plans, refused
}

// searchError is the weir_web_search member of the error object of a
// request weir refused or answered without the search it required: the
// code, as in error.code, and the targets left out, each with its reason.
type searchError struct {
	Code    string          `json:"code"`
	Adapter string          `json:"adapter,omitempty"`
	Targets []searchRefused `json:"targets,omitempty"`
}

// searchRefusal is the message of a request no target can search for.
func searchRefusal(model string, refused []searchRefused) string {
	msg := "no provider of model " + strconvQuote(model) + " can search the web natively for this request"
	if len(refused) > 0 {
		why := make([]string, len(refused))
		for i, r := range refused {
			why[i] = r.Provider + "/" + r.Model + ": " + r.Reason
		}
		msg += " (" + truncate(strings.Join(why, "; "), 600) + ")"
	}
	return msg
}

// searchKind is the code of a refusal, from its reasons: the first of
// rejected, off, stateful and no endpoint that a target gave, else
// unsupported.
func searchKind(refused []searchRefused) string {
	for _, why := range []string{upstream.SearchRejected, upstream.SearchNoForce, upstream.SearchStateful, upstream.SearchNoAdapter} {
		for _, r := range refused {
			if r.Reason == why {
				return why
			}
		}
	}
	return upstream.SearchNoNative
}

// withSearchError writes e as the weir_web_search member of an error
// body's error object, leaving the other members' bytes as they are.
func withSearchError(body []byte, e searchError) []byte {
	obj, err := rewrite.Members(body)
	if err != nil || obj == nil {
		return body
	}
	inner, ok := obj.Get("error")
	if !ok {
		return body
	}
	eo, err := rewrite.Members(inner)
	if err != nil || eo == nil {
		return body
	}
	b, err := json.Marshal(e, json.Deterministic(true))
	if err != nil {
		return body
	}
	eo.Set(websearch.Member, b)
	obj.Set("error", eo.Encode())
	return obj.Encode()
}

// refuseSearch answers a request no target can search for: 400 with the
// code of the refusal and each target's reason.
func (g *Gateway) refuseSearch(w http.ResponseWriter, d translate.Dialect, model string, refused []searchRefused) (int, string) {
	code := searchKind(refused)
	status, body := translate.CodedError(d, translate.KindInvalidRequest, http.StatusBadRequest, searchRefusal(model, refused), code)
	writeJSON(w, status, withSearchError(body, searchError{Code: code, Targets: refused}))
	return status, code
}

// body builds a target's upstream body: translated to the adapter's
// dialect and given the vendor's search, translated without the search
// when it is off, or translated as it is.
func (pl *searchPlan) body(body []byte, client translate.Dialect, cand inference.Candidate, maxTokens int, stream bool) ([]byte, error) {
	wire := translate.For(cand.Endpoint.Dialect, cand.Endpoint.Compat)
	if pl.ad != nil {
		wire = translate.For(pl.ad.Wire, cand.Endpoint.Compat)
	}
	up, err := translate.Request(body, client, wire, cand.Target.Model, maxTokens, stream, cand.Endpoint.Passthrough)
	if err != nil {
		return nil, err
	}
	switch {
	case pl.route.Mode == upstream.WebSearchOff:
		return websearch.Strip(up, wire.Name())
	case pl.ad != nil && pl.ad.Kind == websearch.Native && wire.Name() == client.Name() && !pl.ask.Extension && len(pl.opts) == 0:
		// The client already speaks the vendor's API and its tool:
		// the body passes through as it came.
		return up, nil
	case pl.ad != nil:
		return pl.ad.Prepare(up, pl.ask, pl.opts, cand.Target.Model)
	}
	return up, nil
}

// upstreamStream reports whether the vendor is asked for an event stream.
func (pl *searchPlan) upstreamStream(client bool) bool {
	if pl.ad == nil || pl.ad.Kind == websearch.Native {
		return client
	}
	return pl.ad.Streams(pl.opts)
}

// searchRequest builds the upstream request of a target with a native
// adapter: at the adapter's URL, when it has one, with its headers.
func (g *Gateway) searchRequest(ctx context.Context, client *http.Request, c inference.Candidate, pl *searchPlan, body []byte, stream bool, extra []rewrite.Header) (*http.Request, error) {
	up := pl.upstreamStream(stream)
	u := pl.ad.URL(c.Endpoint.Base, pl.opts)
	if u == "" {
		u = g.o.Wire.URL(c.Endpoint, upstream.OpGenerate, c.Target.Model, up)
	}
	req, err := g.requestAt(ctx, client, c, upstream.OpGenerate, u, body, up, extra)
	if err != nil {
		return nil, err
	}
	for k, v := range pl.ad.Header() {
		req.Header.Set(k, v)
	}
	return req, nil
}

// searchRelay answers a client from a target with a native adapter.
type searchRelay struct {
	g            *Gateway
	pl           *searchPlan
	client       translate.Dialect
	clientModel  string
	stream       bool
	includeUsage bool
	// admin says that the caller may read a provider's own error messages.
	admin bool
	// guard checks the answer; input is the request's estimated tokens.
	guard *answerGuard
	input int
	// left reports that weir reads on without the client.
	left func() bool
}

// wantReport reports a request whose answer carries weir_web_search.
func (sr *searchRelay) wantReport() bool { return sr.pl.ask.Extension || sr.pl.ask.Raw }

func (sr *searchRelay) relay(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
	switch sr.pl.ad.Kind {
	case websearch.Native:
		return sr.native(w, a, s)
	case websearch.Loop:
		return sr.loop(w, a, s)
	}
	data, err := s.readResponse(a.Response.Body)
	if err != nil {
		return err
	}
	if sr.g.zhipuRejection(s, a.Response.StatusCode, data) {
		return writeRestricted(w, s, sr.client)
	}
	ans, err := sr.pl.ad.Decode(data)
	if err != nil {
		s.broke = "upstream_response"
		return err
	}
	var rep *websearch.Report
	if ans.Response != nil && sr.wantReport() {
		rep = websearch.NewReport(sr.pl.ad.Name, s.cand.Target.Model, ans.Response)
		if sr.pl.ask.Raw {
			rep.AddRaw(data)
		}
	}
	return sr.deliver(w, s, ans, rep, a.Response.Header)
}

// native relays the answer of a vendor that takes the standard tool, as
// loom translates it, with the report when the client asked for it.
func (sr *searchRelay) native(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
	from := s.errorDialect
	if !sr.stream {
		data, err := s.readResponse(a.Response.Body)
		if err != nil {
			return err
		}
		out, u, err := translate.Response(data, from, sr.client, sr.clientModel)
		s.answered(data, from, u, sr.input, err)
		sr.searched(s)
		if err != nil {
			s.broke = "upstream_response"
			if _, reported := translate.UpstreamErrorOf(err); reported {
				s.failed = data
			}
			return err
		}
		var rep *websearch.Report
		if sr.wantReport() {
			if r, err := translate.Decode(data, from); err == nil {
				rep = websearch.NewReport(sr.pl.ad.Name, s.cand.Target.Model, r)
				if sr.pl.ask.Raw {
					rep.AddRaw(data)
				}
			}
			if sr.missingEvidence(w, s, rep) {
				return nil
			}
		}
		out, ok, err := sr.guard.body(w, s, sr.client, out)
		if !ok {
			return err
		}
		if rep = sr.guard.report(s.ctx, rep); rep != nil {
			out = websearch.Inject(out, rep)
		}
		s.status = http.StatusOK
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	events := sr.g.o.Wire.Events(s.cand.Endpoint, a.Response.Body)
	startStream(w)
	s.status = http.StatusOK
	relay := &streamRelay{src: events, streamWriter: newStreamWriter(w, sr.g.o.StreamIdleTimeout), attempt: a}
	if !sr.wantReport() {
		u, err := translate.Stream(s.ctx, relay, from, sr.guard.dialect(sr.client), relay, sr.clientModel, sr.includeUsage)
		s.settle(u, sr.input)
		sr.searched(s)
		if err = sr.guard.ended(s, err); err != nil {
			s.broke = "stream"
		}
		return err
	}
	tee := &websearch.Tee{R: relay}
	out := &websearch.HoldDone{W: relay}
	u, err := translate.Stream(s.ctx, tee, from, sr.guard.dialect(sr.client), out, sr.clientModel, sr.includeUsage)
	s.settle(u, sr.input)
	sr.searched(s)
	if err = sr.guard.ended(s, err); err != nil {
		s.broke = "stream"
		return err
	}
	if s.errorKind == contentBlocked {
		return out.Close(nil)
	}
	var rep *websearch.Report
	if r, cerr := translate.Collect(bytes.NewReader(tee.Buf.Bytes()), from); cerr == nil {
		rep = websearch.NewReport(sr.pl.ad.Name, s.cand.Target.Model, r)
		if sr.pl.ask.Raw {
			rep.AddRaw(tee.Buf.Bytes())
		}
	}
	return out.Close(sr.guard.report(s.ctx, rep))
}

// searchModel reports a target that searches for every request, asked to or not,
// and does not say so.
func searchModel(c inference.Candidate) bool {
	return c.Endpoint.Dialect == upstream.DialectOpenAI && upstream.AlwaysSearches(c.Target.Model)
}

// searched counts the search of an answer to a request with OpenAI's
// web_search_options, which only its search models take, under whatever name the
// provider has them.
func (sr *searchRelay) searched(s *attemptState) {
	if sr.pl.ad.Name == upstream.SearchOpenAI && s.usage != (translate.Usage{}) {
		s.usage.WebSearches = max(s.usage.WebSearches, 1)
	}
}

// errLeft ends a loop whose client left: weir reads on for the usage of a
// call under way, but starts no other.
var errLeft = errors.New("the client left")

// loop completes the tool calls of Kimi's builtin search, or runs the
// searches a model asks for, until the model answers.
func (sr *searchRelay) loop(w http.ResponseWriter, a *lane.Attempt, s *attemptState) (failed error) {
	data, err := s.readResponse(a.Response.Body)
	if err != nil {
		return err
	}
	sent, err := requestBody(a.Request)
	if err != nil {
		return err
	}
	sess, err := sr.pl.ad.Start(sent, sr.pl.ask, sr.pl.opts)
	if err != nil {
		return err
	}
	var ans *websearch.Answer
	// The provider bills every call of the loop, also when a later fails.
	defer func() {
		u := sess.Usage()
		if s.estimated {
			u.Input, u.Output = max(u.Input, s.usage.Input), max(u.Output, s.usage.Output)
		} else if !errors.Is(failed, errLeft) { // the calls that ended are counted
			s.estimated = failed != nil && ans == nil && u != (translate.Usage{})
		}
		s.usage = u
	}()
	headers := a.Response.Header
	for {
		queries, final, err := sess.Turn(data)
		if err != nil {
			s.broke = "upstream_response"
			return err
		}
		if final != nil {
			ans = final
			break
		}
		for _, q := range queries {
			u, body := sess.SearchRequest(s.cand.Endpoint.Base, q)
			resp, res, err := sr.call(s, a.Request, u, body, upstream.PaceSearch)
			if err != nil {
				return err
			}
			if resp.StatusCode/100 != 2 {
				return sr.upstreamError(w, s, resp, res)
			}
			if err := sess.SearchResult(q, res); err != nil {
				s.broke = "upstream_response"
				return err
			}
		}
		next, err := sess.Next()
		if err != nil {
			return err
		}
		resp, res, err := sr.call(s, a.Request, a.Request.URL.String(), next, upstream.PaceModel)
		if err != nil {
			return err
		}
		if resp.StatusCode/100 != 2 {
			return sr.upstreamError(w, s, resp, res)
		}
		data, headers = res, resp.Header
	}
	var rep *websearch.Report
	if ans.Response != nil && sr.wantReport() {
		rep = websearch.NewReport(sr.pl.ad.Name, s.cand.Target.Model, ans.Response)
		if sr.pl.ask.Raw {
			rep.AddRecord(sess.Record)
		}
	}
	return sr.deliver(w, s, ans, rep, headers)
}

// call sends one more request of a loop, as the first was sent: to the
// same credential, with its headers, and returns the answer. It starts
// when the credential's pacing of the kind of call allows, however long
// that takes while the client waits.
func (sr *searchRelay) call(s *attemptState, first *http.Request, url string, body []byte, kind string) (*http.Response, []byte, error) {
	if sr.left != nil && sr.left() {
		return nil, nil, errLeft
	}
	if _, _, err := sr.g.pace(s.ctx, s.cand, kind, math.MaxInt64); err != nil {
		if s.ctx.Err() == nil {
			s.broke = "credential_pace_unavailable"
		}
		return nil, nil, err
	}
	ctx := s.ctx
	if d := sr.g.o.StreamIdleTimeout; d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header = first.Header.Clone()
	req.Header.Set("Accept", "application/json")
	res, err := s.cand.Up.Client.Do(req)
	if err != nil {
		s.broke = "upstream_read"
		return nil, nil, err
	}
	defer res.Body.Close()
	data, err := s.readResponse(res.Body)
	if err != nil {
		return nil, nil, err
	}
	return res, data, nil
}

// upstreamError answers the client with an upstream error of a loop.
func (sr *searchRelay) upstreamError(w http.ResponseWriter, s *attemptState, resp *http.Response, body []byte) error {
	status := resp.StatusCode
	kind, _ := translate.Classify(status, body, s.errorDialect)
	if status == http.StatusTooManyRequests || kind == translate.KindRateLimit {
		w.Header().Set("Retry-After", sr.g.rateLimit(s.ctx, s.cand, resp.Header))
	}
	st, out := translate.Error(sr.client, kind, status, providerRejected)
	if sr.admin {
		st, out = translate.UpstreamError(status, body, s.errorDialect, sr.client)
	}
	writeJSON(w, st, out)
	s.status, s.errorKind = st, kindName(kind)
	return nil
}

// missingEvidence enforces opt-in validation before writing a buffered answer.
// A search result need not have been cited. The caller scores citations separately.
func (sr *searchRelay) missingEvidence(w http.ResponseWriter, s *attemptState, rep *websearch.Report) bool {
	if sr.pl.ask.AcceptDirect && rep != nil {
		rep.SentModel = s.cand.Target.Model
	}
	if !sr.pl.ask.RequireEvidence {
		return false
	}
	if rep != nil {
		rep.SentModel = s.cand.Target.Model
		if rep.Searches > 0 {
			for _, source := range rep.Sources {
				if source.URL != "" {
					return false
				}
			}
		}
	}
	_, body := translate.RenderError(sr.client, &loom.Error{Kind: loom.ErrorServer, Status: 502, Code: upstream.SearchMissing, Message: "no verifiable web search results"})
	body = withSearchError(body, searchError{Code: upstream.SearchMissing, Adapter: sr.pl.ad.Name})
	if rep = sr.guard.report(s.ctx, rep); rep != nil {
		body = websearch.Inject(body, rep)
	}
	s.status, s.errorKind = http.StatusBadGateway, upstream.SearchMissing
	writeJSON(w, s.status, body)
	return true
}

// deliver answers the client with a whole answer: as a body or replayed
// as a stream, with the report when the client asked for it, or with the
// error the vendor reported.
func (sr *searchRelay) deliver(w http.ResponseWriter, s *attemptState, ans *websearch.Answer, rep *websearch.Report, headers http.Header) error {
	if ans.Response != nil {
		s.settle(translate.TallyOf(ans.Response), sr.input)
	}
	if (ans.Err == nil || ans.Err.Code == upstream.SearchMissing) && sr.missingEvidence(w, s, rep) {
		return nil
	}
	if ans.Err != nil {
		shown := ans.Err
		if !sr.admin && shown.Code != upstream.SearchMissing {
			shown = &loom.Error{Kind: shown.Kind, Status: shown.Status, Message: providerRejected}
		}
		status, body := translate.RenderError(sr.client, shown)
		if status == http.StatusTooManyRequests {
			// Some search adapters report a rate limit in a successful HTTP envelope.
			w.Header().Set("Retry-After", sr.g.rateLimit(s.ctx, s.cand, headers))
		}
		if ans.Err.Status == http.StatusBadGateway {
			status = http.StatusBadGateway
		}
		s.status, s.errorKind = status, kindName(ans.Err.Kind)
		if ans.Err.Code == upstream.SearchMissing {
			body = withSearchError(body, searchError{Code: upstream.SearchMissing, Adapter: sr.pl.ad.Name})
			s.errorKind = upstream.SearchMissing
		}
		writeJSON(w, status, body)
		return nil
	}
	s.status = http.StatusOK
	if !sr.stream {
		out, err := translate.Encode(ans.Response, sr.client, sr.clientModel)
		if err != nil {
			s.broke = "upstream_response"
			return err
		}
		out, ok, err := sr.guard.body(w, s, sr.client, out)
		if !ok {
			return err
		}
		if rep = sr.guard.report(s.ctx, rep); rep != nil {
			out = websearch.Inject(out, rep)
		}
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	startStream(w)
	sw := newStreamWriter(w, sr.g.o.StreamIdleTimeout)
	out := &websearch.HoldDone{W: sw}
	err := translate.Replay(out, ans.Response, sr.guard.dialect(sr.client), sr.clientModel, sr.includeUsage)
	if err = sr.guard.ended(s, err); err != nil {
		return err
	}
	if s.errorKind == contentBlocked {
		return out.Close(nil)
	}
	return out.Close(sr.guard.report(s.ctx, rep))
}

// startStream sends the headers of an event stream.
func startStream(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
}

// requestBody reads the body an attempt sent.
func requestBody(r *http.Request) ([]byte, error) {
	if r.GetBody == nil {
		return nil, errors.New("the request body cannot be read again")
	}
	b, err := r.GetBody()
	if err != nil {
		return nil, err
	}
	defer b.Close()
	return io.ReadAll(b)
}

// searchEstimate is how many searches a budget reserves for a request that asks
// to search.
func searchEstimate(ask *websearch.Ask) int {
	switch {
	case ask == nil:
		return 0
	case ask.Search.MaxUses > 0:
		return ask.Search.MaxUses
	}
	return 3
}

// rawRequested reports the header that asks for the raw payload.
func rawRequested(r *http.Request) bool {
	v := strings.ToLower(strings.TrimSpace(r.Header.Get(websearch.RawHeader)))
	return v == "1" || v == "true"
}
