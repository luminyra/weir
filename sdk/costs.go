package weir

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"time"

	"github.com/luminyra/toll"
)

// Status says how far a cost can be trusted.
type Status string

const (
	// Exact is a cost by the usage that the vendor reported. It may be 0, as
	// for a request that was refused.
	Exact Status = "exact"
	// Estimated is a cost that weir estimated, as when an answer broke off.
	// It does not change any more and is to be charged like an exact one.
	Estimated Status = "estimated"
	// Pending is a request under way, whose cost is still to come.
	Pending Status = "pending"
	// Unknown is a cost that weir does not know. In rare cases it still finds
	// out, within a few minutes.
	Unknown Status = "unknown"
)

// Settled reports whether a cost with the status is final and can be
// charged.
func (s Status) Settled() bool { return s == Exact || s == Estimated }

// rank orders the statuses from the most certain to the least, from 1; it is
// 0 for one that is not known.
func (s Status) rank() int { return slices.Index([]Status{Exact, Estimated, Unknown, Pending}, s) + 1 }

// Costs is what the requests of a trace cost.
type Costs struct {
	TraceID string
	// Status is the least certain of the requests: Pending, then Unknown,
	// Estimated and Exact.
	Status Status
	// Settled says that Cost is final. While it is false, Cost is what is
	// known so far, mostly 0, and says nothing of what there is to charge.
	Settled bool
	// Cost is in US dollars, exact to a billionth.
	Cost toll.Amount
	// Withheld is the part of Cost that is of Withheld requests, listed or
	// not.
	Withheld toll.Amount
	// MayBeLow marks an estimate with a part that weir did not see.
	MayBeLow bool
	// RequestCount counts all requests, which the fields above are of.
	RequestCount int
	// Requests lists them by time, but only the first 100: see Truncated.
	Requests []Request
}

// Request is one request of a trace.
type Request struct {
	// ID is weir's own and never repeats.
	ID        string
	CreatedAt time.Time
	RequestID string
	// Route is the model that was asked for.
	Route string
	// HTTPStatus is what weir answered, 0 while the request is under way.
	HTTPStatus int
	// ErrorKind says why the request failed, such as canceled. It is empty
	// for one that did not.
	ErrorKind string
	Status    Status
	Cost      toll.Amount
	MayBeLow  bool

	InputTokens, CacheReadTokens, CacheWriteTokens, OutputTokens int64
	Duration                                                     time.Duration
	// ProjectID, MemberID, KeyID and Session are empty when it has none.
	ProjectID, MemberID, KeyID, Session string
}

// Withheld is the ErrorKind of a request that weir could not account for in
// time, and whose answer it therefore did not let end. The vendor charges for
// it, but the user got no whole answer.
const Withheld = "usage_unavailable"

// Truncated reports whether Requests lacks some of the trace's requests.
// weir has no further page of them; Cost is of all.
func (c Costs) Truncated() bool { return c.RequestCount > len(c.Requests) }

// decodeCosts reads weir's answer for a trace. What is missing or makes no
// sense is an error: it must not pass for a cost of 0.
func decodeCosts(body []byte, traceID string) (Costs, error) {
	bad := func(format string, args ...any) (Costs, error) {
		return Costs{}, fmt.Errorf("%w: "+format, append([]any{ErrUnexpected}, args...)...)
	}
	var in struct {
		TraceID      string       `json:"trace_id"`
		Status       Status       `json:"status"`
		Settled      *bool        `json:"settled"`
		Cost         *toll.Amount `json:"cost"`
		WithheldCost *toll.Amount `json:"withheld_cost"`
		CostMayBeLow bool         `json:"cost_may_be_low"`
		RequestCount int          `json:"request_count"`
		Requests     []struct {
			ID               string       `json:"id"`
			CreatedAt        time.Time    `json:"created_at"`
			RequestID        string       `json:"request_id"`
			Route            string       `json:"route"`
			Status           int          `json:"status"`
			ErrorKind        string       `json:"error_kind"`
			CostStatus       Status       `json:"cost_status"`
			Cost             *toll.Amount `json:"cost"`
			CostMayBeLow     bool         `json:"cost_may_be_low"`
			InputTokens      int64        `json:"input_tokens"`
			CacheReadTokens  int64        `json:"cache_read_tokens"`
			CacheWriteTokens int64        `json:"cache_write_tokens"`
			OutputTokens     int64        `json:"output_tokens"`
			DurationMillis   int64        `json:"duration_ms"`
			ProjectID        string       `json:"project_id"`
			MemberID         string       `json:"member_id"`
			KeyID            string       `json:"key_id"`
			Session          string       `json:"session"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return bad("%w", err)
	}
	switch {
	case in.TraceID != traceID:
		return bad("it is of trace %q", in.TraceID)
	case in.Status.rank() == 0:
		return bad("status %q", in.Status)
	case in.Settled == nil || *in.Settled != in.Status.Settled():
		return bad("settled does not go with status %q", in.Status)
	case in.Cost == nil || *in.Cost < 0:
		return bad("no cost, or a negative one")
	case in.WithheldCost == nil || *in.WithheldCost < 0 || *in.WithheldCost > *in.Cost:
		return bad("no withheld cost, or one that is not a part of the cost")
	case len(in.Requests) == 0 || in.RequestCount < len(in.Requests):
		return bad("%d of %d requests", len(in.Requests), in.RequestCount)
	}
	out := Costs{TraceID: in.TraceID, Status: in.Status, Settled: *in.Settled, Cost: *in.Cost, Withheld: *in.WithheldCost, MayBeLow: in.CostMayBeLow,
		RequestCount: in.RequestCount, Requests: make([]Request, 0, len(in.Requests))}
	left, withheld, worst := out.Cost, out.Withheld, 0
	for _, r := range in.Requests {
		if r.ID == "" || r.CostStatus.rank() == 0 || r.Cost == nil || *r.Cost < 0 || *r.Cost > left {
			return bad("request %q with status %q does not add up", r.ID, r.CostStatus)
		}
		left -= *r.Cost
		if r.ErrorKind == Withheld {
			withheld -= *r.Cost
		}
		worst = max(worst, r.CostStatus.rank())
		out.Requests = append(out.Requests, Request{ID: r.ID, CreatedAt: r.CreatedAt, RequestID: r.RequestID, Route: r.Route,
			HTTPStatus: r.Status, ErrorKind: r.ErrorKind, Status: r.CostStatus, Cost: *r.Cost, MayBeLow: r.CostMayBeLow,
			InputTokens: r.InputTokens, CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, OutputTokens: r.OutputTokens,
			Duration:  time.Duration(r.DurationMillis) * time.Millisecond,
			ProjectID: r.ProjectID, MemberID: r.MemberID, KeyID: r.KeyID, Session: r.Session})
	}
	// The totals are of the requests listed, and of more when some are not.
	if withheld < 0 || worst > out.Status.rank() || !out.Truncated() && (left != 0 || withheld != 0 || worst != out.Status.rank()) {
		return bad("the requests do not add up to cost %s, withheld %s and status %q", out.Cost, out.Withheld, out.Status)
	}
	return out, nil
}
