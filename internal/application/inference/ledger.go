package inference

import (
	"context"

	"github.com/luminyra/weir/internal/domain/usage"
)

// Ledger stores the usage of the applications that charge for it, so that
// no request a provider served goes missing.
type Ledger interface {
	// Open stores that a request is under way.
	Open(context.Context, usage.Record) error
	// Close stores what it used in place of that.
	Close(context.Context, usage.Record) error
}

// Unstored is the error kind of a request whose usage could not be stored
// when it had to be.
const Unstored = "usage_unavailable"

// Open stores in l that the call is under way, when its application wants
// its usage stored before the answer ends. A call opens once, before the
// first provider is called.
func (c *Call) Open(ctx context.Context, l Ledger) error {
	if l == nil || c.ledger != nil || !c.Caller.Application.DurableUsage {
		return nil
	}
	r := *c.Record
	r.CostStatus = usage.CostPending
	if err := l.Open(ctx, r); err != nil {
		return err
	}
	c.ledger = l
	return nil
}

// record stores what the call used, then lets the client have the end of
// the answer. Usage the ledger cannot take goes to sink, which keeps
// trying, and the client gets no whole answer.
func (c *Call) record(ctx context.Context, sink Recorder) {
	r := c.Record
	var err error
	if c.ledger != nil {
		if err = c.ledger.Close(ctx, *r); err != nil {
			r.ErrorKind = Unstored
		}
	}
	if c.Stored != nil {
		c.Stored(err)
	}
	if sink != nil && (c.ledger == nil || err != nil) {
		sink.Record(*r)
	}
}
