package inference

import (
	"context"
	"sync"
	"time"

	"github.com/luminyra/conc"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/usage"
)

type Budget interface {
	Reserve(context.Context, string, []budget.Budget, toll.Amount) (*budget.Hold, error)
}

type Recorder interface{ Record(usage.Record) }

// Call owns one admission and one settlement across upstream attempts.
type Call struct {
	Record  *usage.Record
	Caller  *Principal
	Budgets []budget.Budget
	hold    *budget.Hold
	once    sync.Once
	event   string
	err     error
}

func Begin(p *Principal, rec *usage.Record) *Call {
	rec.MemberID, rec.KeyID, rec.ProjectID = &p.Member.ID, p.Key.ID, p.Key.ProjectID
	rec.ApplicationID = &p.Application.ID
	call := &Call{Record: rec, Caller: p}
	for _, sub := range p.Key.Subjects() {
		call.Budgets = append(call.Budgets, budget.Budget{Subject: sub, Limits: p.Limits[sub]})
	}
	return call
}

// Reserve uses the gateway-generated record ID. Caller-supplied correlation
// IDs can repeat across clients and must never identify a budget hold.
func (c *Call) Reserve(ctx context.Context, b Budget, estimate toll.Amount) error {
	if c.hold != nil {
		return nil
	}
	h, err := b.Reserve(ctx, c.Record.ID.String(), c.Budgets, estimate)
	if err == nil {
		c.hold = h
	}
	return err
}
func (c *Call) Reserved() bool { return c.hold != nil }

// Finish runs after the upstream body closes. A broken stream or a lost
// response cannot prove zero cost. Leave an unknown hold for TTL recovery.
func (c *Call) Finish(ctx context.Context, now time.Time, sink Recorder, onSpend func(context.Context, []budget.Budget)) (string, error) {
	c.once.Do(func() {
		r := c.Record
		r.DurationMillis = int(now.Sub(r.CreatedAt) / time.Millisecond)
		if c.hold != nil {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			switch {
			case r.Cost > 0 || (r.Status >= 200 && r.Status < 300 && r.ErrorKind == ""):
				c.event = "budget settled"
				c.err = c.hold.Settle(bg, r.Cost)
			case r.ErrorKind == "uncertain" || r.ErrorKind == "canceled" || r.ErrorKind == "upstream_read" || r.ErrorKind == "upstream_response" || r.ErrorKind == "stream" || r.ErrorKind == "credential_lease_lost":
				c.event = "budget pending"
			default:
				c.event = "budget released"
				c.err = c.hold.Release(bg)
			}
			if c.err == nil && r.Cost > 0 && onSpend != nil {
				Background(ctx, 5*time.Second, func(ctx context.Context) { onSpend(ctx, c.Budgets) })
			}
		}
		if sink != nil {
			sink.Record(*r)
		}
	})
	return c.event, c.err
}

// Share a process-wide limit for best-effort notifications and persistence.
var background = sync.OnceValue(func() *conc.Pool { return conc.NewPool(16, 512) })

// Background schedules bounded work independent of client cancellation.
func Background(ctx context.Context, timeout time.Duration, fn func(context.Context)) {
	submit(background(), ctx, timeout, fn)
}

// Backpressure is preferable to losing a credential disable or spend update.
// TrySubmit only returns an error when it has not accepted the task.
func submit(pool *conc.Pool, ctx context.Context, timeout time.Duration, fn func(context.Context)) {
	task := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		fn(ctx)
	}
	if err := pool.TrySubmit(task); err != nil {
		task()
	}
}
