package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/luminyra/lane"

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

// searchCandidates lists the targets of a route that can serve a request
// that asks to search, each on the endpoint of its search mechanism, with
// the reasons of the targets left out.
func searchCandidates(st *inference.State, rt *routing.Route, client string, ask *websearch.Ask) ([]inference.Candidate, searchPlans, []string) {
	plans := searchPlans{}
	var refused []string
	refuse := func(up *inference.Upstream, t routing.Target, why string) (upstream.Endpoint, bool) {
		refused = append(refused, up.Name+"/"+t.Model+": "+why)
		return upstream.Endpoint{}, false
	}
	cands := inference.Expand(st, rt, func(up *inference.Upstream, t routing.Target) (upstream.Endpoint, bool) {
		if up.Preset == upstream.PresetCodex || upstream.BrowserLinked(up.Preset) {
			return upstream.Endpoint{}, false
		}
		route, why := upstream.ResolveWebSearch(&up.Provider, up.Endpoints, client, t.Model, rt.WebSearch, ask.Stateful, ask.Extension)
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
	return cands, plans, refused
}

// searchRefusal is the message of a request no target can search for.
func searchRefusal(model string, refused []string) string {
	slices.Sort(refused)
	refused = slices.Compact(refused)
	msg := "no provider of model " + strconvQuote(model) + " can search the web natively for this request"
	if len(refused) > 0 {
		msg += " (" + truncate(strings.Join(refused, "; "), 600) + ")"
	}
	return msg
}

// searchKind is the error kind recorded for a refusal, from its reasons.
func searchKind(refused []string) string {
	for _, why := range []string{upstream.SearchRejected, upstream.SearchNoForce, upstream.SearchStateful, upstream.SearchNoAdapter} {
		for _, r := range refused {
			if strings.HasSuffix(r, ": "+why) {
				return why
			}
		}
	}
	return upstream.SearchNoNative
}

// body builds a target's upstream body: translated to the adapter's
// dialect and given the vendor's search, translated without the search
// when it is off, or translated as it is.
func (pl *searchPlan) body(body []byte, client translate.Dialect, cand inference.Candidate, maxTokens int, stream bool) ([]byte, error) {
	wire := translate.For(cand.Endpoint.Dialect, cand.Endpoint.Compat)
	if pl.ad != nil {
		wire = translate.For(pl.ad.Wire, cand.Endpoint.Compat)
	}
	up, err := translate.Request(body, client, wire, cand.Target.Model, maxTokens, stream)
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
	ans, err := sr.pl.ad.Decode(data)
	if err != nil {
		s.broke = "upstream_response"
		return err
	}
	var rep *websearch.Report
	if ans.Response != nil && sr.wantReport() {
		rep = websearch.NewReport(sr.pl.ad.Name, ans.Response)
		if sr.pl.ask.Raw {
			rep.AddRaw(data)
		}
	}
	return sr.deliver(w, s, ans, rep)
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
		s.usage = u
		if err != nil {
			s.broke = "upstream_response"
			return err
		}
		if sr.wantReport() {
			if r, err := translate.Decode(data, from); err == nil {
				rep := websearch.NewReport(sr.pl.ad.Name, r)
				if sr.pl.ask.Raw {
					rep.AddRaw(data)
				}
				out = websearch.Inject(out, rep)
			}
		}
		s.status = http.StatusOK
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	events := sr.g.o.Wire.Events(s.cand.Endpoint, a.Response.Body)
	startStream(w)
	s.status = http.StatusOK
	relay := &streamRelay{src: events, streamWriter: streamWriter{w, sr.g.o.StreamIdleTimeout}, attempt: a}
	if !sr.wantReport() {
		u, err := translate.Stream(s.ctx, relay, from, sr.client, relay, sr.clientModel, sr.includeUsage)
		s.usage = u
		if err != nil {
			s.broke = "stream"
		}
		return err
	}
	tee := &websearch.Tee{R: relay}
	out := &websearch.HoldDone{W: relay}
	u, err := translate.Stream(s.ctx, tee, from, sr.client, out, sr.clientModel, sr.includeUsage)
	s.usage = u
	if err != nil {
		s.broke = "stream"
		return err
	}
	var rep *websearch.Report
	if r, cerr := translate.Collect(bytes.NewReader(tee.Buf.Bytes()), from); cerr == nil {
		rep = websearch.NewReport(sr.pl.ad.Name, r)
		if sr.pl.ask.Raw {
			rep.AddRaw(tee.Buf.Bytes())
		}
	}
	return out.Close(rep)
}

// loop completes the tool calls of Kimi's builtin search, or runs the
// searches a model asks for, until the model answers.
func (sr *searchRelay) loop(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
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
			status, res, err := sr.call(s, a.Request, u, body, upstream.PaceSearch)
			if err != nil {
				return err
			}
			if status/100 != 2 {
				return sr.upstreamError(w, s, status, res)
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
		status, res, err := sr.call(s, a.Request, a.Request.URL.String(), next, upstream.PaceModel)
		if err != nil {
			return err
		}
		if status/100 != 2 {
			return sr.upstreamError(w, s, status, res)
		}
		data = res
	}
	var rep *websearch.Report
	if ans.Response != nil && sr.wantReport() {
		rep = websearch.NewReport(sr.pl.ad.Name, ans.Response)
		if sr.pl.ask.Raw {
			rep.AddRecord(sess.Record)
		}
	}
	return sr.deliver(w, s, ans, rep)
}

// call sends one more request of a loop, as the first was sent: to the
// same credential, with its headers, and returns the answer. It starts
// when the credential's pacing of the kind of call allows, however long
// that takes while the client waits.
func (sr *searchRelay) call(s *attemptState, first *http.Request, url string, body []byte, kind string) (int, []byte, error) {
	if _, _, err := sr.g.pace(s.ctx, s.cand, kind, math.MaxInt64); err != nil {
		if s.ctx.Err() == nil {
			s.broke = "credential_pace_unavailable"
		}
		return 0, nil, err
	}
	ctx := s.ctx
	if d := sr.g.o.StreamIdleTimeout; d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header = first.Header.Clone()
	req.Header.Set("Accept", "application/json")
	res, err := s.cand.Up.Client.Do(req)
	if err != nil {
		s.broke = "upstream_read"
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := s.readResponse(res.Body)
	if err != nil {
		return 0, nil, err
	}
	return res.StatusCode, data, nil
}

// upstreamError answers the client with an upstream error of a loop.
func (sr *searchRelay) upstreamError(w http.ResponseWriter, s *attemptState, status int, body []byte) error {
	kind, _ := translate.Classify(status, body, s.errorDialect)
	st, out := translate.UpstreamError(status, body, s.errorDialect, sr.client)
	writeJSON(w, st, out)
	s.status, s.errorKind = st, kindName(kind)
	return nil
}

// deliver answers the client with a whole answer: as a body or replayed
// as a stream, with the report when the client asked for it, or with the
// error the vendor reported.
func (sr *searchRelay) deliver(w http.ResponseWriter, s *attemptState, ans *websearch.Answer, rep *websearch.Report) error {
	if ans.Response != nil {
		s.usage = ans.Response.Usage
	}
	if ans.Err != nil {
		status, body := translate.RenderError(sr.client, ans.Err)
		if ans.Err.Status == http.StatusBadGateway {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, body)
		s.status, s.errorKind = status, kindName(ans.Err.Kind)
		if ans.Response != nil && ans.Response.Usage.WebSearches == 0 && sr.pl.ask.Search.Required {
			s.errorKind = "web_search_missing"
		}
		return nil
	}
	s.status = http.StatusOK
	if !sr.stream {
		out, err := translate.Encode(ans.Response, sr.client, sr.clientModel)
		if err != nil {
			s.broke = "upstream_response"
			return err
		}
		if rep != nil {
			out = websearch.Inject(out, rep)
		}
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	startStream(w)
	sw := streamWriter{w, sr.g.o.StreamIdleTimeout}
	out := &websearch.HoldDone{W: sw}
	if err := translate.Replay(out, ans.Response, sr.client, sr.clientModel, sr.includeUsage); err != nil {
		return err
	}
	if rep == nil {
		return out.Close(nil)
	}
	return out.Close(rep)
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

// searchEstimate is how many searches a budget reserves for a request.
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
