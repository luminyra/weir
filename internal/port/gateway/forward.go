package gateway

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"slices"
	"sync/atomic"
	"time"

	"github.com/luminyra/lane"
	"github.com/luminyra/loom"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// errAnswered ends a call whose client weir has already answered, such as
// with a budget refusal, before any upstream answered it.
var errAnswered = errors.New("answered")

// errUnfit is why a target's API cannot take a request, for the client to
// read.
type errUnfit struct {
	kind translate.Kind
	msg  string
}

func (e *errUnfit) Error() string { return e.msg }

// exchange is what one request sends to its route's targets: lane runs the
// attempts, and the exchange chooses each target, judges its answer and
// relays it in the client's API.
type exchange struct {
	g    *Gateway
	w    http.ResponseWriter
	r    *http.Request
	span trace.Span
	call *inference.Call
	st   *inference.State
	// route is the route the client asked for, whose rewrite rules
	// apply first.
	route *routing.Route

	// start is when the request arrived by the gateway's clock, for the
	// record; begin by the wall clock, for durations lane measures.
	start, begin time.Time
	// model is the name the client asked for.
	model string
	// dialect is the API the client speaks, which weir's own errors take.
	dialect translate.Dialect
	// raw sends the upstream's last error as it is, not translated.
	raw    bool
	op     upstream.Op
	opName string
	stream bool

	cands    []inference.Candidate
	strategy routing.Strategy
	seed     string
	prefer   string
	// input estimates the input tokens of a request priced by its tokens.
	input int
	// estimate is what a request reserves on the budgets at a price.
	estimate func(c inference.Candidate, price toll.Price, found bool, d demand) toll.Amount
	// ownAccount says that the caller's own account pays for the request.
	ownAccount bool
	// body is the request for a target, or an error: errAnswered when the
	// client was answered, another when the target cannot take it.
	body func(c inference.Candidate) ([]byte, error)
	// shape, when set, turns the rewritten body for a target into the
	// request of its own API, or fails, with an errUnfit to tell the client
	// why, when that API cannot take it.
	shape func(c inference.Candidate, body []byte) ([]byte, error)
	// fault, when set, turns a target's error answer into one of its
	// errorDialect, with the status that says what it means.
	fault func(c inference.Candidate, status int, body []byte) (int, []byte)
	// errorDialect is the dialect of a target's errors.
	errorDialect func(c inference.Candidate) translate.Dialect
	// limits, when set, says how a target's request limits its output.
	limits func(c inference.Candidate) outputLimits
	// send, when set, builds the upstream request of a target from its
	// rewritten body, instead of sending the body as JSON.
	send func(ctx context.Context, c inference.Candidate, rw rewritten) (*http.Request, error)
	// relay writes an accepted response to the client.
	relay func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error
	// charge, when set, prices the usage of the attempt that answered
	// and fills the record with it, instead of pricing its tokens.
	charge func(s *attemptState) (cost toll.Amount, unpriced bool)
	// narrow, when set, says for which targets the request takes a price
	// that fewer models have, see [inference.NarrowWays].
	narrow func(c inference.Candidate) bool
	// maxOutput is the most tokens the client lets the model write, zero
	// when it does not say.
	maxOutput int
	// reasoning says whether the request asks the model to reason, or not to.
	reasoning reasoning
	// larger finds the targets with a larger context window than c, for a
	// request c found too long; nil when no window applies.
	larger func(c inference.Candidate) []inference.Candidate
	// onAttempt, when set, is called as each attempt starts.
	onAttempt func(at *attempt)

	// client is the client's context when the request may go on without it,
	// see linger; current is the attempt under way.
	client  context.Context
	current atomic.Pointer[attemptState]

	tried map[string]bool
	// answered is the target whose response reached the client.
	answered               *inference.Candidate
	last                   *failure
	why                    inference.Unavailable
	uncertain              bool
	busy, slotsUnavailable bool
	queueError             string
	// overBudget is why the last target was skipped: it costs more than
	// the target the budgets first held for, and that does not fit.
	overBudget *budget.Exceeded
	// paced reports a target skipped because its credential's next start
	// came later than the request could wait; paceRetry is the soonest.
	paced     bool
	paceRetry time.Duration
}

// attemptState is weir's part of one attempt: the target it went to and
// what came of it.
type attemptState struct {
	record          *usage.Record
	release         func()
	cand            inference.Candidate
	ctx             context.Context // the attempt's, with its span
	at              *attempt
	errorDialect    translate.Dialect
	price           toll.Price
	found, fallback bool
	// sent says that the provider got the whole request.
	sent atomic.Bool
	// kind names the upstream error that failed the attempt.
	kind string
	// relayed says that the response was accepted and relay began.
	relayed bool
	// status is what relay answered; broke names why it failed:
	// stream, upstream_read, upstream_response or response_too_large.
	status int
	broke  string
	// errorKind names an error the upstream reported in an answer that
	// reached the client, such as a vendor's error in a 200 body.
	errorKind string
	// failed is a 200 body that reported an error instead of an answer.
	failed []byte
	usage  translate.Usage
	// demand is what the request asked for, and unfinished says that the
	// provider still writes the answer.
	demand     demand
	unfinished bool
	// estimated says that weir counted some of the usage itself.
	estimated bool
	// tally is what came of the answer, and unseen says that weir got
	// nothing of a whole one.
	tally  translate.Tally
	unseen bool
	// reasoning is the exchange's, unless a rewrite rule changed it.
	reasoning reasoning
	// audio is what an audio API's answer used.
	audio *speechUsage
	// image is what an image API's answer used.
	image *imageUsage
}

// forward sends the request to the targets until one answers, and answers
// the client when none does.
func (x *exchange) forward() {
	if !x.priced() {
		return
	}
	defer x.linger()()
	release, ok := x.admitCaller()
	if !ok {
		return
	}
	defer release()
	x.tried = map[string]bool{}
	rec := x.call.Record
	a, err := x.g.fwd.Forward(x.w, x.r, lane.Plan{Next: x.next, Judge: x.judge, Relay: x.relayAttempt, Done: x.done})
	switch {
	case errors.Is(err, errAnswered):
	case err != nil && errors.Is(context.Cause(x.r.Context()), inference.ErrSlotLost):
		if a == nil || !a.Written() {
			rec.ErrorKind = "caller_concurrency_unavailable"
			if a != nil && !a.Unsent() {
				rec.ErrorKind = "uncertain"
			}
			rec.Status = x.g.fail(x.w, x.dialect, translate.KindOverloaded, http.StatusServiceUnavailable,
				"caller capacity could no longer be verified", time.Second)
		}
	case x.r.Context().Err() != nil, x.left():
		if a == nil || !a.Written() {
			rec.Status, rec.ErrorKind = 499, "canceled"
		}
	case a != nil && a.Written():
		// Done recorded how the answer ended.
	case a != nil && a.Target.(*attemptState).failed != nil && x.last != nil:
		x.g.giveUp(x.w, x.dialect, rec, x.model, x.last, x.why, x.raw)
	case a != nil && a.Target.(*attemptState).relayed:
		// The last target's response broke off before reaching the client.
		rec.ErrorKind = a.Target.(*attemptState).broke
		if rec.ErrorKind == "response_too_large" {
			_, body := translate.Error(x.dialect, translate.KindServer, 502, "the provider response exceeds 64 MiB")
			rec.Status = http.StatusBadGateway
			writeJSON(x.w, rec.Status, body)
			return
		}
		msg := "the provider's response broke off"
		if rec.ErrorKind == "upstream_response" {
			msg = "the provider's response cannot be read"
		}
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindServer, http.StatusBadGateway, msg, 0)
	case x.uncertain:
		rec.ErrorKind = "uncertain"
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindServer, http.StatusBadGateway, "upstream outcome unknown", 0)
	case errors.Is(err, lane.ErrUnanswered) && x.queueError != "":
		rec.ErrorKind = x.queueError
		message := "the route queue is full"
		if x.queueError == "route_queue_timeout" {
			message = "the request timed out waiting for upstream capacity"
		}
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindRateLimit, http.StatusTooManyRequests, message, time.Second)
	case errors.Is(err, lane.ErrUnanswered) && x.overBudget != nil:
		x.g.overBudget(x.w, x.dialect, rec, x.st, x.overBudget)
	case errors.Is(err, lane.ErrUnanswered) && x.last == nil && x.slotsUnavailable:
		rec.ErrorKind = "credential_concurrency_unavailable"
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindOverloaded, http.StatusServiceUnavailable, "upstream capacity cannot be checked right now", time.Second)
	case errors.Is(err, lane.ErrUnanswered) && x.last == nil && x.busy:
		rec.ErrorKind = "credential_concurrency"
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindRateLimit, http.StatusTooManyRequests, "the available upstream credentials are at their concurrency limit", time.Second)
	case errors.Is(err, lane.ErrUnanswered) && x.last == nil && x.paced:
		rec.ErrorKind = "credential_pace"
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindRateLimit, http.StatusTooManyRequests,
			"the available upstream credentials are paced, and their next start is later than this route lets a request wait", max(x.paceRetry, time.Second))
	case errors.Is(err, lane.ErrUnanswered):
		x.g.giveUp(x.w, x.dialect, rec, x.model, x.last, x.why, x.raw)
	default:
		x.g.o.Logger.ErrorContext(x.r.Context(), "request not forwarded", slog.Any("error", err))
		rec.Status = x.g.fail(x.w, x.dialect, translate.KindServer, http.StatusBadGateway, "the request cannot be sent", 0)
	}
}

// next chooses the target of attempt n and builds its request. A target
// that cannot take the request is skipped for another.
func (x *exchange) next(ctx context.Context, n int) (*lane.Attempt, error) {
	g, rec := x.g, x.call.Record
	if x.left() {
		return nil, context.Cause(x.client) // nobody waits for another answer
	}
	x.current.Store(nil)
	var wait capacityWait
	defer wait.close()
	var saturated []string
	loads := x.credentialLoads(ctx, time.Time{})
	canWait := n == 1 && x.route != nil && x.route.QueueLimit > 0
	for {
		if wait.expired() {
			x.queueError = "route_queue_timeout"
			return nil, nil
		}
		cand, ok, reason := g.health.Pick(x.cands, x.strategy, x.tried, x.seed, x.prefer, g.o.rnd, loads, func(c inference.Candidate, reason string) {
			x.recordRouting(c, "skip", reason, 0)
		})
		if !ok {
			x.why = reason
			if !canWait || len(saturated) == 0 || x.last != nil || x.slotsUnavailable || !wait.poll(ctx, x) {
				return nil, nil
			}
			for _, id := range saturated {
				delete(x.tried, id)
			}
			saturated = saturated[:0]
			loads = x.credentialLoads(ctx, wait.until)
			continue
		}
		x.tried[cand.ID()] = true
		// Before the request holds what others wait for: the ledger may be
		// slow.
		if err := x.open(ctx, cand, n); err != nil {
			return nil, err
		}
		attemptCtx, release, err := g.holdCredential(ctx, cand, wait.until)
		if wait.expired() {
			if release != nil {
				release()
			}
			x.queueError = "route_queue_timeout"
			return nil, nil
		}
		if err != nil {
			x.slotsUnavailable = true
			x.recordRouting(cand, "skip", "credential_concurrency_unavailable", 0)
			skipped(x.span, cand, "credential_concurrency_unavailable")
			g.o.Logger.WarnContext(ctx, "cannot check upstream credential capacity", slog.Any("error", err))
			continue
		}
		if release == nil {
			x.busy = true
			if canWait {
				saturated = append(saturated, cand.ID())
			}
			x.recordRouting(cand, "skip", "credential_concurrency", 0)
			skipped(x.span, cand, "credential_concurrency")
			continue
		}
		// A paced credential starts the call when its interval allows: the
		// first attempt waits for it as long as the route's queue lets a
		// request wait, counted from its arrival; a failover does not.
		var paceWait time.Duration
		if n == 1 && x.route != nil && x.route.QueueWaitMillis > 0 {
			until := wait.until
			if until.IsZero() {
				until = x.begin.Add(time.Duration(x.route.QueueWaitMillis) * time.Millisecond)
			}
			paceWait = max(time.Until(until), 0)
		}
		waited, paced, err := g.pace(attemptCtx, cand, upstream.PaceModel, paceWait)
		switch {
		case ctx.Err() == nil && errors.Is(context.Cause(attemptCtx), inference.ErrSlotLost):
			// The credential's lease was lost while waiting for its next
			// start, not the client: skip it as one whose capacity cannot
			// be checked, and try another.
			release()
			x.slotsUnavailable = true
			x.recordRouting(cand, "skip", "credential_concurrency_unavailable", 0)
			skipped(x.span, cand, "credential_concurrency_unavailable")
			continue
		case attemptCtx.Err() != nil:
			release()
			return nil, context.Cause(attemptCtx)
		case err != nil:
			release()
			x.slotsUnavailable = true
			x.recordRouting(cand, "skip", "credential_pace_unavailable", 0)
			skipped(x.span, cand, "credential_pace_unavailable")
			g.o.Logger.WarnContext(ctx, "cannot pace an upstream credential", slog.Any("error", err))
			continue
		case !paced:
			release()
			x.paced = true
			if x.paceRetry == 0 || waited < x.paceRetry {
				x.paceRetry = waited
			}
			if paceWait > 0 {
				x.queueError = "route_queue_timeout"
			}
			x.recordRouting(cand, "skip", "credential_pace", 0)
			skipped(x.span, cand, "credential_pace")
			continue
		}
		wait.admitted(x, cand)
		wait = capacityWait{}
		canWait = false
		// Why earlier targets were skipped no longer explains the outcome:
		// this one has capacity, and what becomes of it does.
		x.queueError, x.overBudget = "", nil
		if waited > 0 {
			rec.RoutingEvents = append(rec.RoutingEvents, usage.RoutingEvent{Action: "wait", Reason: "credential_pace",
				Provider: cand.Up.Name, Credential: cand.Label(), Model: cand.Target.Model, WaitMillis: int(waited.Milliseconds())})
		}
		price, found, fallback := g.router.Price(cand.Target.Model, cand.Up.Preset, x.start)
		body, err := x.body(cand)
		if errors.Is(err, errAnswered) {
			release()
			return nil, err
		}
		if err != nil {
			release()
			// This target's API cannot take the request; another may.
			x.last = &failure{status: http.StatusBadRequest, kind: translate.KindInvalidRequest}
			x.recordRouting(cand, "skip", "untranslatable", 0)
			skipped(x.span, cand, "untranslatable")
			g.o.Logger.InfoContext(ctx, "request cannot be translated for a target", slog.String("target", cand.TargetID()), slog.Any("error", err))
			continue
		}
		plan := x.st.Rewrite(x.route, cand, g.o.AutoCache)
		rw, err := g.rewrite(plan, cand, x.op, body)
		if err != nil {
			release()
			x.last = &failure{status: http.StatusBadRequest, kind: translate.KindInvalidRequest}
			x.recordRouting(cand, "skip", "unrewritable", 0)
			skipped(x.span, cand, "unrewritable")
			g.o.Logger.WarnContext(ctx, "request cannot be rewritten for a target", slog.String("target", cand.TargetID()), slog.Any("error", err))
			continue
		}
		if x.shape != nil {
			if rw.body, err = x.shape(cand, rw.body); err != nil {
				release()
				if x.last == nil {
					x.last = &failure{status: http.StatusBadRequest, kind: translate.KindInvalidRequest}
					if unfit, ok := errors.AsType[*errUnfit](err); ok {
						x.last = &failure{status: loom.StatusOf(unfit.kind), kind: unfit.kind, message: unfit.msg, reason: kindName(unfit.kind)}
					}
				}
				x.recordRouting(cand, "skip", "untranslatable", 0)
				skipped(x.span, cand, "untranslatable")
				g.o.Logger.InfoContext(ctx, "request does not fit a target's API", slog.String("target", cand.TargetID()), slog.Any("error", err))
				continue
			}
		}
		// The budgets hold what the request as it is sent may cost.
		want, err := x.demand(cand, plan, body, rw.body, price, found)
		if err != nil {
			release()
			if x.last == nil {
				x.last = &failure{status: http.StatusBadRequest, kind: translate.KindInvalidRequest}
				if refused, ok := errors.AsType[*errRefused](err); ok {
					x.last.message, x.last.reason = refused.msg, unpricedFeature
				}
			}
			x.recordRouting(cand, "skip", unpricedFeature, 0)
			skipped(x.span, cand, unpricedFeature)
			continue
		}
		rw.body = x.limitOutput(cand, plan, &want, rw.body)
		if g.o.Budget != nil && x.call.Reserved() {
			// A failover to a dearer target must fit the budgets as well.
			estimate := inference.Rated(x.estimate(cand, price, found, want), cand.Cred)
			err := x.call.Reserve(ctx, g.o.Budget, estimate)
			if exceeded, ok := errors.AsType[*budget.Exceeded](err); ok {
				release()
				x.overBudget = exceeded
				x.recordRouting(cand, "skip", "budget", 0)
				skipped(x.span, cand, "budget")
				continue
			}
			if err != nil {
				release()
				g.budgetUnavailable(ctx, x.w, x.dialect, rec, err)
				return nil, errAnswered
			}
		}
		rec.Attempts = n
		rec.Provider, rec.Credential, rec.UpstreamModel, rec.UpstreamDialect = cand.Up.Name, cand.Label(), cand.Target.Model, cand.Endpoint.Dialect
		s := &attemptState{record: rec, cand: cand, errorDialect: x.errorDialect(cand), release: release,
			price: price, found: found, fallback: fallback, demand: want}
		if !x.call.Reserved() && g.o.Budget != nil {
			if !g.reserve(ctx, x.w, x.dialect, x.call, x.st, inference.Rated(x.estimate(cand, s.price, s.found, want), cand.Cred)) {
				release()
				return nil, errAnswered
			}
		}
		s.reasoning = x.reasoning
		if rw.rules > 0 {
			s.reasoning = cmp.Or(asksToReason(rw.body), x.reasoning)
		}
		s.ctx, s.at = g.startAttempt(attemptCtx, x.opName, cand, n, x.stream)
		rewrote(s.at.span, rw)
		if x.onAttempt != nil {
			x.onAttempt(s.at)
		}
		var req *http.Request
		if x.send != nil {
			req, err = x.send(s.ctx, cand, rw)
		} else {
			req, err = g.request(s.ctx, x.r, cand, x.op, rw.body, x.stream, rw.headers)
		}
		if err != nil {
			release()
			if ce, ok := errors.AsType[*upstream.CredentialError](err); ok {
				g.disable(s.ctx, cand, "the credential cannot be used: "+truncate(ce.Error(), 200))
			}
			g.o.Logger.WarnContext(s.ctx, "upstream request not sent", slog.String("target", cand.TargetID()),
				slog.String("credential", cand.Label()), slog.Any("error", err))
			x.last = &failure{kind: translate.KindServer}
			s.at.fail(outcomeFailover, "credential")
			x.recordRouting(cand, "skip", "credential", 0)
			continue
		}
		x.current.Store(s)
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			WroteRequest: func(i httptrace.WroteRequestInfo) {
				if i.Err == nil {
					s.sent.Store(true)
				}
			}}))
		return &lane.Attempt{Request: req, Transport: cand.Up.Client.Transport, Target: s}, nil
	}
}

// open stores that the request goes to c, when its application charges for
// its usage, or answers the client.
func (x *exchange) open(ctx context.Context, c inference.Candidate, n int) error {
	g, rec := x.g, x.call.Record
	r := *rec
	r.Attempts, r.Provider, r.Credential, r.UpstreamModel, r.UpstreamDialect = n, c.Up.Name, c.Label(), c.Target.Model, c.Endpoint.Dialect
	err := x.call.Open(ctx, g.o.Ledger, r)
	if err == nil {
		return nil
	}
	g.o.Logger.ErrorContext(ctx, "cannot store that a request is under way", slog.String("request_id", rec.RequestID), slog.Any("error", err))
	rec.ErrorKind = inference.Unstored
	rec.Status = g.fail(x.w, x.dialect, translate.KindOverloaded, http.StatusServiceUnavailable, unstored, time.Second)
	return errAnswered
}

// recordRouting keeps a bounded, deduplicated history for this request.
func (x *exchange) recordRouting(c inference.Candidate, action, reason string, status int) {
	rec := x.call.Record
	// Leave room for actual upstream retries even on routes with many
	// unavailable candidates.
	if len(rec.RoutingEvents) >= 12 || (action == "skip" && len(rec.RoutingEvents) >= 8) {
		return
	}
	event := usage.RoutingEvent{Provider: c.Up.Name, Credential: c.Label(), Model: c.Target.Model, Action: action, Reason: reason, Status: status}
	if slices.Contains(rec.RoutingEvents, event) {
		return
	}
	rec.RoutingEvents = append(rec.RoutingEvents, event)
}

// judge decides what an attempt's answer, or its failure, means for the
// request and for the target.
func (x *exchange) judge(a *lane.Attempt) lane.Verdict {
	g, s := x.g, a.Target.(*attemptState)
	c := s.cand
	if x.left() && a.Err != nil {
		return lane.Reject
	}
	if a.Response == nil {
		if a.Kind == lane.Canceled {
			return lane.Reject
		}
		g.health.Failure(c)
		g.o.Metrics.upstreamError(s.ctx, c, 0, "connection")
		x.last = &failure{kind: translate.KindServer}
		g.o.Logger.WarnContext(s.ctx, "upstream request failed", slog.String("target", c.TargetID()),
			slog.String("credential", c.Label()), slog.Any("error", a.Err))
		if a.Unsent() {
			s.kind = "connection"
			return lane.Retry
		}
		// The upstream may have run it: don't run it twice.
		s.kind = "uncertain"
		x.uncertain = true
		return lane.Reject
	}
	res, errorBody := a.Response, a.ErrorBody
	if x.fault != nil && res.StatusCode/100 != 2 {
		status, body := x.fault(c, res.StatusCode, errorBody)
		res, errorBody = &http.Response{StatusCode: status, Header: res.Header.Clone()}, body
	}
	if s.failed != nil && a.Kind != lane.Canceled {
		// The body reported an error: it counts as if the status had too.
		kind, _ := translate.Classify(0, s.failed, s.errorDialect)
		res, errorBody = &http.Response{StatusCode: loom.StatusOf(kind), Header: res.Header.Clone()}, s.failed
	}
	if res.StatusCode/100 == 2 {
		if a.Err != nil {
			// The accepted response broke off, or cannot be read, before
			// any of it reached the client: another target may answer.
			if a.Kind == lane.Canceled || s.broke == "response_too_large" {
				return lane.Reject
			}
			g.health.Failure(c)
			g.o.Logger.WarnContext(s.ctx, "upstream response broke off before reaching the client", slog.String("target", c.TargetID()),
				slog.String("credential", c.Label()), slog.Any("error", a.Err))
			return lane.Retry
		}
		return lane.Accept
	}
	if c.Up.Preset == upstream.PresetCodex {
		// A caller's ChatGPT login or quota must never change shared health.
		kind := codexError(res.StatusCode)
		s.kind = kindName(kind)
		g.o.Metrics.upstreamError(s.ctx, c, res.StatusCode, s.kind)
		x.last = &failure{status: codexStatus(res.StatusCode), dialect: s.errorDialect, kind: kind, retryAfter: res.Header.Get("Retry-After")}
		return lane.Reject
	}
	kind, msg, retry := g.judge(s.ctx, c, s.errorDialect, res, errorBody)
	s.kind = kindName(kind)
	if res.StatusCode == http.StatusPaymentRequired {
		s.kind = inference.OutOfCredit
	}
	g.o.Metrics.upstreamError(s.ctx, c, res.StatusCode, s.kind)
	var detail []byte
	if x.call.Caller.IsAdmin() {
		detail = errorBody
	}
	x.last = &failure{status: res.StatusCode, body: detail, dialect: s.errorDialect, kind: kind, retryAfter: res.Header.Get("Retry-After")}
	if s.failed == nil && res.StatusCode == http.StatusBadRequest && g.zhipuRejection(s, res.StatusCode, a.ErrorBody) {
		x.last.restricted = true
		return lane.Reject
	}
	if retry {
		return lane.Retry
	}
	if x.larger != nil && tooLong(res.StatusCode, msg) {
		if more := x.larger(c); more != nil {
			g.o.Logger.InfoContext(s.ctx, "request too long for a target; trying a larger window", slog.String("target", c.TargetID()))
			s.kind = "context_window"
			x.cands = more
			return lane.Retry
		}
	}
	return lane.Reject
}

func (x *exchange) relayAttempt(w http.ResponseWriter, a *lane.Attempt) error {
	s := a.Target.(*attemptState)
	s.relayed = true
	return x.relay(w, a, s)
}

// done ends the span of an attempt and, for the one that answered,
// records its usage and cost, how fast it was, and the session it keeps.
func (x *exchange) done(a *lane.Attempt) {
	g, s, rec := x.g, a.Target.(*attemptState), x.call.Record
	defer s.release()
	// The client left before the answer was whole.
	gone := a.Kind == lane.Canceled || a.Err != nil && s.failed == nil && x.left()
	if a.Verdict == lane.Retry {
		status := 0
		if a.Response != nil {
			status = a.Response.StatusCode
		}
		x.recordRouting(s.cand, "retry", cmp.Or(s.broke, s.kind, "upstream_failure"), status)
	}
	switch {
	case s.relayed && !a.Written() && a.Verdict == lane.Retry:
		s.at.fail(outcomeFailover, s.broke)
		if x.charge == nil && s.usage != (translate.Usage{}) {
			// The provider bills the calls a search loop completed before
			// it broke, whichever target answers in the end.
			x.bill(s)
		}
		return
	case s.relayed:
	case gone:
		if a.Response == nil || a.Response.StatusCode/100 == 2 {
			x.billCanceled(a, s)
		}
		s.at.canceled()
		return
	case a.Verdict == lane.Retry:
		s.at.fail(outcomeFailover, s.kind)
		return
	default:
		s.at.fail(outcomeFailed, s.kind)
		return
	}
	x.answered = &s.cand
	if gone {
		x.billCanceled(a, s)
	} else {
		x.bill(s)
	}
	switch {
	case a.Written():
		rec.Status, rec.ErrorKind = s.status, s.errorKind
		rec.TTFTMillis = int(a.FirstByte.Sub(x.begin) / time.Millisecond)
		if a.Err != nil {
			if a.Kind == lane.Canceled {
				rec.Status, rec.ErrorKind = 499, "canceled"
			} else if errors.Is(context.Cause(s.ctx), inference.ErrSlotLost) {
				// weir lost the credential's lease and cut the stream
				// itself: the provider did nothing wrong.
				rec.ErrorKind = "credential_lease_lost"
				g.o.Logger.WarnContext(s.ctx, "stream ended: credential lease lost")
			} else {
				kind, failed := streamOutcome(a.Err, a.Kind)
				rec.ErrorKind = kind
				if failed {
					g.health.Failure(s.cand)
				}
				g.o.Metrics.upstreamError(s.ctx, s.cand, rec.Status, kind)
				g.o.Logger.WarnContext(s.ctx, "stream ended with an error", slog.String("kind", kind))
			}
		}
		if x.stream {
			firstChunk(x.span, s.at.span, x.begin, a.FirstByte)
		}
	case a.Kind == lane.Canceled:
		rec.Status, rec.ErrorKind = 499, "canceled"
	default:
		rec.ErrorKind = s.broke
	}
	if x.left() {
		rec.Status, rec.ErrorKind = 499, "canceled"
	}
	if rec.ErrorKind == "" {
		g.health.Success(s.cand)
	}
	s.at.succeed(rec)
	g.measure(s, rec, a, x.stream)
}

// settle sets what an answer of a model used, estimated where the provider
// did not say. An answer that broke off before anything came used nothing
// weir knows of.
func (s *attemptState) settle(used translate.Tally, input int) {
	s.tally = used
	if !used.Ended && used.Received == 0 && used.Usage == (translate.Usage{}) {
		return
	}
	s.usage, s.estimated = used.Settle(input)
}

// answered is settle for a whole answer, of which usage was read.
func (s *attemptState) answered(data []byte, from translate.Dialect, usage translate.Usage, input int, err error) {
	s.usage = usage
	if err != nil || usage.TotalInput() > 0 && usage.Output > 0 {
		return
	}
	if r, err := translate.Decode(data, from); err == nil {
		if translate.Unfinished(r) || translate.Deferred(data, from) {
			s.unfinished, s.errorKind = true, "background"
			return
		}
		s.settle(translate.TallyOf(r), input)
	}
}

// metered reports whether anything is known of what the attempt used.
func (s *attemptState) metered() bool {
	return s.usage != (translate.Usage{}) || s.audio != nil || s.image != nil
}

// billCanceled bills an attempt whose client left. When it left before
// anything came, the provider has read the input all the same, unless the
// request never reached it.
func (x *exchange) billCanceled(a *lane.Attempt, s *attemptState) {
	if a.Response == nil && !s.sent.Load() {
		return
	}
	if !s.metered() {
		if !a.Written() && errors.Is(context.Cause(s.ctx), inference.ErrSlotLost) {
			return // weir gave the request up, not the client
		}
		s.usage.Input, s.estimated = int64(x.input), true
		s.unseen = !x.stream
	}
	x.guessUnseen(s)
	x.bill(s)
}

// mayBeLow reports an estimate with a part weir cannot count: an answer it
// never got, or reasoning the provider does not show, unless the request
// said not to reason.
func (x *exchange) mayBeLow(s *attemptState) bool {
	switch {
	case !s.estimated || x.charge != nil || s.usage.Reasoning > 0:
		return false
	case s.reasoning == reasoningOff && !s.tally.Thinking:
		return false
	case s.unseen, s.reasoning == reasoningOn, s.tally.Thinking:
		// The Chat Completions API shows reasoning in full, if at all.
		return s.unseen || !s.tally.ThinkingShown || s.cand.Endpoint.Dialect != upstream.DialectOpenAI
	}
	// Claude tells when it reasons; the others may not.
	return s.cand.Reasons && s.cand.Endpoint.Dialect != upstream.DialectAnthropic
}

// bill adds what an attempt used and cost to the record.
func (x *exchange) bill(s *attemptState) {
	rec, u := x.call.Record, s.usage
	if s.unfinished || s.demand.background && !s.tally.Ended && (s.estimated || !s.metered()) {
		// The provider goes on writing, and charging, after its response:
		// the hold on the budgets stays.
		rec.CostStatus = rec.CostStatus.Worse(usage.CostUnknown)
		return
	}
	if x.op == upstream.OpGenerate && searchModel(s.cand) && u != (translate.Usage{}) {
		u.WebSearches = max(u.WebSearches, 1)
	}
	rec.InputTokens += u.Input
	rec.CacheReadTokens += u.CacheRead
	rec.CacheWrite5m += u.CacheWrite5m
	rec.CacheWrite1h += u.CacheWrite1h
	rec.OutputTokens += u.Output
	rec.ReasoningTokens += u.Reasoning
	rec.WebSearchCalls += u.WebSearches
	var cost toll.Amount
	var unpriced, repriced bool
	if x.charge != nil {
		cost, unpriced = x.charge(s)
	} else {
		// What the provider says of the tier wins: it may serve a request at
		// another than the one asked for. Until it does, a cheaper one is not
		// taken for granted.
		tier := cmp.Or(u.ServiceTier, s.demand.tier)
		cost, unpriced = inference.Cost(s.price, s.found, tokensOf(u), tier)
		if u.ServiceTier == "" && tier != "" {
			standard, _ := inference.Cost(s.price, s.found, tokensOf(u), "")
			cost = max(cost, standard)
		}
		if unpriced && x.call.Durable(x.g.o.Ledger) {
			// A price without cache rates still charges cached tokens, as
			// other input.
			plain := tokensOf(u)
			plain.Input += u.CacheRead + u.CacheWrite5m + u.CacheWrite1h
			plain.CacheRead, plain.CacheWrite5m, plain.CacheWrite1h = 0, 0, 0
			if c, missing := inference.Cost(s.price, s.found, plain, tier); !missing {
				cost, unpriced, repriced = c, false, true
			}
		}
		unpriced = unpriced || u.OtherCalls > 0
	}
	// The credential's price rate scales what the request cost.
	rec.Cost += inference.Rated(cost, s.cand.Cred)
	rec.Unpriced = rec.Unpriced || unpriced || s.fallback
	status := usage.CostExact
	switch {
	case x.charge == nil && !s.metered():
		status = "" // nothing was billed
	case unpriced, s.estimated && cost == 0 && x.charge != nil:
		status = usage.CostUnknown
	case s.estimated, s.fallback, repriced:
		status = usage.CostEstimated
	}
	rec.CostStatus = rec.CostStatus.Worse(status)
	rec.CostMayBeLow = rec.CostMayBeLow || x.mayBeLow(s)
}

// tokensOf are the counts of a usage.
func tokensOf(u translate.Usage) usage.Tokens {
	return usage.Tokens{Input: u.Input, CacheRead: u.CacheRead, CacheWrite5m: u.CacheWrite5m, CacheWrite1h: u.CacheWrite1h,
		Output: u.Output, Reasoning: u.Reasoning, WebSearches: u.WebSearches}
}

// request builds the upstream request of an operation for c: its URL, its
// body shaped for the endpoint's platform, its headers and its credential.
func (g *Gateway) request(ctx context.Context, client *http.Request, c inference.Candidate, op upstream.Op, body []byte, stream bool, extra []rewrite.Header) (*http.Request, error) {
	return g.requestAt(ctx, client, c, op, g.o.Wire.URL(c.Endpoint, op, c.Target.Model, stream), body, stream, extra)
}

// requestAt builds the upstream request of an operation for c at a URL.
func (g *Gateway) requestAt(ctx context.Context, client *http.Request, c inference.Candidate, op upstream.Op, u string, body []byte, stream bool, extra []rewrite.Header) (*http.Request, error) {
	if u == "" {
		return nil, errors.New("the endpoint cannot do this operation")
	}
	var beta []string
	if client.Header.Get("Anthropic-Version") != "" {
		beta = client.Header.Values("Anthropic-Beta")
	}
	body, err := g.o.Wire.Shape(c.Endpoint, op, body, beta)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	g.headers(req, client, c, stream)
	if op.Audio() && !stream {
		req.Header.Set("Accept", "*/*") // audio, text or JSON
	}
	setHeaders(req.Header, extra)
	if op == upstream.OpTranscribe && ownTranscription(c) {
		req.Header.Set("X-DashScope-SSE", "disable") // weir reads a whole answer
	}
	if err := g.authorize(ctx, req, c, body); err != nil {
		return nil, err
	}
	return req, nil
}

// A missing terminal event at clean EOF is a protocol issue. Lane
// distinguishes it from an upstream read failure or idle timeout.
func streamOutcome(err error, transport lane.ErrorKind) (string, bool) {
	if provider, ok := errors.AsType[*loom.Error](err); ok {
		return kindName(provider.Kind), provider.Kind == loom.ErrorServer || provider.Kind == loom.ErrorTimeout || provider.Kind == loom.ErrorOverloaded
	}
	return "stream", transport == lane.Reset || transport == lane.Timeout || errors.Is(err, io.ErrUnexpectedEOF)
}

// call sends one upstream request of an operation outside a client's
// request, such as a token count or a probe.
func (g *Gateway) call(ctx context.Context, client *http.Request, c inference.Candidate, op upstream.Op, body []byte) (*http.Response, error) {
	req, err := g.request(ctx, client, c, op, body, false, nil)
	if err != nil {
		return nil, err
	}
	return c.Up.Client.Do(req)
}

func (s *attemptState) readResponse(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxResponse+1))
	if len(data) > maxResponse {
		s.broke = "response_too_large"
		return nil, errors.New("response exceeds 64 MiB")
	}
	if err != nil {
		s.broke = "upstream_read"
	}
	return data, err
}

// Preserve failover when the transport breaks before a single complete
// frame. Once a frame has reached the client, forward Loom's error event.
type streamRelay struct {
	streamWriter
	src     io.Reader
	attempt *lane.Attempt
	broken  error
}

func (r *streamRelay) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	if n == 0 && err != nil && err != io.EOF {
		r.broken = err
	}
	return n, err
}

func (r *streamRelay) Write(p []byte) (int, error) {
	if r.broken != nil && !r.attempt.Written() {
		return 0, r.broken
	}
	return r.streamWriter.Write(p)
}

// streamWriter restores an unlimited deadline between chunks while the
// provider is computing. A flush can block just like a write.
type streamWriter struct {
	http.ResponseWriter
	timeout time.Duration
	rc      *http.ResponseController
}

// newStreamWriter returns a streamWriter of w, each write and flush of
// which may take timeout.
func newStreamWriter(w http.ResponseWriter, timeout time.Duration) streamWriter {
	return streamWriter{w, timeout, http.NewResponseController(w)}
}

func (w streamWriter) Write(p []byte) (int, error) {
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	defer w.rc.SetWriteDeadline(time.Time{})
	return w.ResponseWriter.Write(p)
}

func (w streamWriter) Flush() error {
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	defer w.rc.SetWriteDeadline(time.Time{})
	return w.rc.Flush()
}
