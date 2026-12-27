package inference

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/luminyra/conc"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/spend"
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
	// Stored, when set, is called once the record is stored, or with why
	// it could not be.
	Stored func(error)
	// ledger keeps the record of a call that Open opened.
	ledger Ledger
	// holds are the budget holds of the call, held in total: the first
	// covers the first target, the others what a dearer one costs more.
	holds []*budget.Hold
	held  toll.Amount
	once  sync.Once
	event string
	err   error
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

// ResourceLimits returns the application's template for one end user's
// resource. These are never the application's shared limits.
func (p *Principal) ResourceLimits() []budget.Limit {
	return p.Limits[spend.Subject(spend.SubjectResources, p.Key.ApplicationID.String())]
}

// NameResource records a validated application resource after the caller
// has named an end user. The budget follows that pair across key rotations
// and sessions. Keep raw application IDs out of tracker keys and alerts.
func (c *Call) NameResource(resource string) {
	c.Record.Resource = resource
	if limits := c.Caller.ResourceLimits(); len(limits) > 0 {
		// Neither identifier can contain a space.
		id := sha256.Sum256([]byte(c.Caller.Key.ApplicationID.String() + " " + c.Record.EndUser + " " + resource))
		subject := spend.Subject(spend.SubjectResources, hex.EncodeToString(id[:]))
		c.Budgets = append(c.Budgets, budget.Budget{Subject: subject, Limits: limits})
	}
}

// Reserve holds an estimate on the budgets. A call that holds less, because
// it fails over to a dearer target, holds the difference as well; one that
// holds enough is left as it is. When the difference does not fit, the call
// keeps what it holds.
//
// It uses the gateway-generated record ID. Caller-supplied correlation
// IDs can repeat across clients and must never identify a budget hold.
func (c *Call) Reserve(ctx context.Context, b Budget, estimate toll.Amount) error {
	id := c.Record.ID.String()
	if c.Reserved() {
		if estimate <= c.held {
			return nil
		}
		id += "/" + strconv.Itoa(len(c.holds)+1)
	}
	h, err := b.Reserve(ctx, id, c.Budgets, estimate-c.held)
	if err == nil {
		c.holds, c.held = append(c.holds, h), estimate
	}
	return err
}

// Reserved reports whether the call holds an estimate on the budgets.
func (c *Call) Reserved() bool { return len(c.holds) > 0 }

// settle charges the cost to the first hold and releases the others.
func (c *Call) settle(ctx context.Context, cost toll.Amount) error {
	return errors.Join(c.holds[0].Settle(ctx, cost), release(ctx, c.holds[1:]))
}

func release(ctx context.Context, holds []*budget.Hold) error {
	var errs []error
	for _, h := range holds {
		errs = append(errs, h.Release(ctx))
	}
	return errors.Join(errs...)
}

// unanswered reports an error kind of a request that a provider was sent
// and gave no usable answer to.
func unanswered(kind string) bool {
	switch kind {
	case "uncertain", "upstream_read", "upstream_response", "response_too_large", "stream", "credential_lease_lost":
		return true
	}
	return false
}

// Finish runs after the upstream body closes. A broken stream or a lost
// response cannot prove zero cost. Leave an unknown hold for TTL recovery.
func (c *Call) Finish(ctx context.Context, now time.Time, sink Recorder, onSpend func(context.Context, []budget.Budget)) (string, error) {
	c.once.Do(func() {
		r := c.Record
		r.DurationMillis = int(now.Sub(r.CreatedAt) / time.Millisecond)
		switch {
		case r.CostStatus == "" && unanswered(r.ErrorKind), r.ErrorKind == "uncertain":
			// The provider may charge for what weir could not read.
			r.CostStatus = usage.CostUnknown
		case r.CostStatus == "":
			r.CostStatus = usage.CostExact
		}
		c.record(ctx, sink)
		if c.Reserved() {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			switch {
			case r.Cost > 0 || r.CostStatus == usage.CostEstimated || (r.Status >= 200 && r.Status < 300 && r.ErrorKind == ""):
				c.event = "budget settled"
				c.err = c.settle(bg, r.Cost)
			case r.CostStatus == usage.CostUnknown && r.ErrorKind != "response_too_large":
				c.event = "budget pending"
			default:
				c.event = "budget released"
				c.err = release(bg, c.holds)
			}
			if c.err == nil && r.Cost > 0 && onSpend != nil {
				Background(ctx, 5*time.Second, func(ctx context.Context) { onSpend(ctx, c.Budgets) })
			}
		}
	})
	return c.event, c.err
}

// background is the pool of the best-effort notifications and persistence
// of the process; Drain retires it.
var background struct {
	mu   sync.Mutex
	pool *conc.Pool
}

// Background schedules bounded work independent of client cancellation.
// Drain waits for it.
func Background(ctx context.Context, timeout time.Duration, fn func(context.Context)) {
	background.mu.Lock()
	if background.pool == nil {
		background.pool = conc.NewPool(16, 512)
	}
	pool := background.pool
	background.mu.Unlock()
	submit(pool, ctx, timeout, fn)
}

// Drain waits until the work of Background has ended or ctx is done. Work
// scheduled meanwhile runs before its Background returns, or in a new pool.
func Drain(ctx context.Context) error {
	background.mu.Lock()
	pool := background.pool
	background.pool = nil
	background.mu.Unlock()
	if pool == nil {
		return nil
	}
	return pool.CloseContext(ctx)
}

// Backpressure is preferable to losing a credential disable or spend update.
// TrySubmit only returns an error when it has not accepted the task. A panic
// is logged: it would fail the pool, and every later task would then run on
// the request that scheduled it.
func submit(pool *conc.Pool, ctx context.Context, timeout time.Duration, fn func(context.Context)) {
	task := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		defer func() {
			if v := recover(); v != nil {
				slog.ErrorContext(ctx, "background work panicked", slog.Any("panic", v), slog.String("stack", string(debug.Stack())))
			}
		}()
		fn(ctx)
	}
	if err := pool.TrySubmit(task); err != nil {
		task()
	}
}
