package gateway

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/application/inference"
	appsafety "github.com/luminyra/weir/internal/application/safety"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// contentBlocked is the error code and the error kind of a request or an
// answer a content policy blocks.
const contentBlocked = "content_blocked"

const (
	requestBlocked  = "a content policy blocks this request"
	responseBlocked = "a content policy blocks the answer to this request"
)

// Moderator checks texts with a moderation service.
type Moderator interface {
	// Moderate returns the categories under which the service flags any
	// of the texts, none when it flags nothing.
	Moderate(ctx context.Context, texts []string) ([]string, error)
}

// contentGuard applies the content policies of one request, of its
// application and its route, and records what they find.
type contentGuard struct {
	g       *Gateway
	rec     *usage.Record
	engines []*appsafety.Engine
}

// contentPolicies returns the guard of a request, nil when no policy
// applies. It answers the client and returns false when a policy cannot
// be applied.
func (g *Gateway) contentPolicies(w http.ResponseWriter, d translate.Dialect, st *inference.State, p *Principal, rt *routing.Route, rec *usage.Record) (*contentGuard, bool) {
	engines, ok := st.Policies(p.Application.SafetyPolicy, rt)
	if !ok {
		rec.ErrorKind = "content_policy_unavailable"
		rec.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, "the content policy of this request cannot be applied right now", time.Second)
		return nil, false
	}
	if len(engines) == 0 {
		return nil, true
	}
	return &contentGuard{g: g, rec: rec, engines: engines}, true
}

// checkBody checks the texts of a JSON request body and returns it with
// the matches the policies mask replaced. It answers the client and
// returns false when a policy blocks the request.
func (c *contentGuard) checkBody(ctx context.Context, w http.ResponseWriter, d translate.Dialect, body []byte) ([]byte, bool) {
	if c == nil {
		return body, true
	}
	guard := appsafety.NewGuard(safety.StageRequest, c.engines)
	out, err := guard.JSON(body)
	c.found(ctx, guard.Findings())
	if errors.Is(err, appsafety.ErrBlocked) {
		c.refuse(w, d, requestBlocked)
		return nil, false
	}
	if err != nil {
		c.rec.Status = c.g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not valid JSON", 0)
		return nil, false
	}
	texts := func() []string { t, _ := appsafety.Texts(out); return t }
	if !c.moderate(ctx, w, d, texts) {
		return nil, false
	}
	return out, true
}

// checkFields checks the text fields of a form, replacing them.
func (c *contentGuard) checkFields(ctx context.Context, w http.ResponseWriter, d translate.Dialect, fields []formField) bool {
	if c == nil {
		return true
	}
	guard := appsafety.NewGuard(safety.StageRequest, c.engines)
	var texts []string
	for i, f := range fields {
		if f.name != "prompt" {
			continue // the rest are settings
		}
		out, err := guard.Text(f.value)
		if err != nil {
			c.found(ctx, guard.Findings())
			c.refuse(w, d, requestBlocked)
			return false
		}
		fields[i].value = out
		if out != "" {
			texts = append(texts, out)
		}
	}
	c.found(ctx, guard.Findings())
	return c.moderate(ctx, w, d, func() []string { return texts })
}

// moderate asks the moderation service about the texts of a request when
// a policy wants it, as the policies that mask left them.
func (c *contentGuard) moderate(ctx context.Context, w http.ResponseWriter, d translate.Dialect, texts func() []string) bool {
	var wanted []safety.Policy
	for _, e := range c.engines {
		if p := e.Policy(); p.Moderation != "" && e.Checks(safety.StageRequest) {
			wanted = append(wanted, p)
		}
	}
	if len(wanted) == 0 {
		return true
	}
	list := texts()
	if len(list) == 0 {
		return true
	}
	err := errors.New("safety.moderation is off")
	var flagged []string
	if m := c.g.o.Moderator; m != nil {
		flagged, err = m.Moderate(ctx, list)
	}
	blocked := false
	var findings []safety.Finding
	for _, p := range wanted {
		f := safety.Finding{Policy: p.Name, Rule: safety.RuleModeration, Stage: safety.StageRequest, Action: p.Moderation, Count: 1}
		switch {
		case err != nil:
			f.Action = safety.ActionSkipped
			// A policy that only logs never refuses a request.
			blocked = blocked || (p.Moderation == safety.ActionBlock && !c.g.o.ModerationFailOpen)
		case len(flagged) == 0:
			continue
		default:
			blocked = blocked || p.Moderation == safety.ActionBlock
		}
		findings = append(findings, f)
	}
	c.found(ctx, findings)
	if err != nil {
		if ctx.Err() == nil {
			c.g.o.Logger.WarnContext(ctx, "moderation failed", slog.Any("error", err), slog.Bool("refused", blocked))
		}
		if blocked {
			c.rec.ErrorKind = "moderation_unavailable"
			c.rec.Status = c.g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, "this request cannot be moderated right now", time.Second)
		}
		return !blocked
	}
	if len(flagged) > 0 {
		c.g.o.Logger.InfoContext(ctx, "moderation flagged a request", slog.Any("categories", flagged))
	}
	if blocked {
		c.refuse(w, d, requestBlocked)
	}
	return !blocked
}

func (c *contentGuard) refuse(w http.ResponseWriter, d translate.Dialect, message string) {
	status, body := translate.CodedError(d, translate.KindInvalidRequest, http.StatusBadRequest, message, contentBlocked)
	c.rec.Status, c.rec.ErrorKind = status, contentBlocked
	writeJSON(w, status, body)
}

// found records findings in the usage record, the log and the metrics.
func (c *contentGuard) found(ctx context.Context, findings []safety.Finding) {
	for _, f := range findings {
		c.rec.Safety = append(c.rec.Safety, f)
		c.g.o.Metrics.safety(ctx, f)
		c.g.o.Logger.LogAttrs(ctx, slog.LevelInfo, "content policy matched", slog.String("policy", f.Policy), slog.String("rule", f.Rule),
			slog.String("stage", f.Stage), slog.String("action", string(f.Action)), slog.Int("count", f.Count))
	}
}

// answer returns the guard of the answer, nil when no policy checks it.
func (c *contentGuard) answer() *answerGuard {
	if c == nil {
		return nil
	}
	guard := appsafety.NewGuard(safety.StageResponse, c.engines)
	if guard == nil {
		return nil
	}
	return &answerGuard{c: c, Guard: guard,
		Refusal: loom.Error{Kind: translate.KindInvalidRequest, Status: http.StatusBadRequest, Message: responseBlocked, Code: contentBlocked}}
}

// answerGuard applies the content policies to one answer. A nil one
// checks nothing.
type answerGuard struct {
	translate.StreamGuard
	c        *contentGuard
	recorded int
}

// record records what the guard found since the last time.
func (a *answerGuard) record(ctx context.Context) {
	list := a.Guard.Findings()
	// Counts of earlier findings may have grown; findings are recorded
	// once, when the answer is over.
	a.c.found(ctx, list[a.recorded:])
	a.recorded = len(list)
}

// body checks a whole answer in the client's API. It returns false after
// answering the client in its place when a policy blocks it.
func (a *answerGuard) body(w http.ResponseWriter, s *attemptState, d translate.Dialect, body []byte) ([]byte, bool, error) {
	if a == nil {
		return body, true, nil
	}
	out, err := a.Guard.JSON(body)
	a.record(s.ctx)
	if errors.Is(err, appsafety.ErrBlocked) {
		status, refusal := translate.RenderError(d, &a.Refusal)
		s.status, s.errorKind = status, contentBlocked
		writeJSON(w, status, refusal)
		return nil, false, nil
	}
	if err != nil {
		s.broke = "upstream_response"
		return nil, false, err
	}
	return out, true, nil
}

// dialect is the client's, checking the stream it encodes.
func (a *answerGuard) dialect(d translate.Dialect) translate.Dialect {
	if a == nil {
		return d
	}
	return a.Dialect(d)
}

// ended records what the guard found in a stream. A stream a policy
// ended is no failure of the provider's: err becomes nil, and the usage
// the provider had not reported yet is estimated from the request and
// the text received; a negative input says that the usage is known.
func (a *answerGuard) ended(s *attemptState, input int, err error) error {
	if a == nil {
		return err
	}
	a.record(s.ctx)
	if !a.Blocked {
		return err
	}
	s.errorKind, s.broke = contentBlocked, ""
	if input < 0 {
		return nil
	}
	if s.usage.TotalInput() == 0 {
		s.usage.Input = int64(input)
	}
	s.usage.Output = max(s.usage.Output, int64(a.Received+3)/4)
	return nil
}

// report checks the search report of an answer. The provider's own
// payloads, which repeat the answer in pieces, are left out, and so is a
// report a policy blocks.
func (a *answerGuard) report(ctx context.Context, rep *websearch.Report) *websearch.Report {
	if a == nil || rep == nil {
		return rep
	}
	clean := *rep
	clean.Raw = nil
	b, err := json.Marshal(clean, json.Deterministic(true))
	if err != nil {
		return nil
	}
	// The answer was counted already: what its sources repeat counts not.
	guard := appsafety.NewGuard(safety.StageResponse, a.c.engines)
	out, err := guard.JSON(b)
	if err != nil {
		if a.Guard.Findings() == nil {
			a.c.found(ctx, guard.Findings())
		}
		return nil
	}
	if a.Guard.Findings() == nil {
		a.c.found(ctx, slices.Clone(guard.Findings()))
	}
	clean = websearch.Report{}
	if json.Unmarshal(out, &clean) != nil {
		return nil
	}
	return &clean
}
