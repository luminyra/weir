// Package meter makes weir the meter of till/sdk/usage, which charges
// customers' prepaid credit in till: it says what a charge's calls through
// weir cost, by the trace ID that is the charge's Ref.
//
// It is a module of its own, so that an app that uses weir/sdk without till
// does not require till's.
package meter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/luminyra/till/sdk/usage"
	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk"
)

// Price turns what weir says a charge's calls cost, more than 0 US dollars,
// into what the customer pays, in units of the charge's currency as till
// counts them. It has to give the same for the same cost. After an error it
// is asked again, for as long as it takes.
type Price func(c usage.Charge, cost toll.Amount) (int64, error)

// RoundUp is the Price that charges the cost itself in a currency whose unit
// is worth unit, rounded up to a whole one: toll.Cent for US dollars, which
// till counts in cents, or toll.Micro for a currency of the app's own of
// millionths of a dollar. It panics unless unit is positive.
//
// To charge more than the cost, call it with more:
//
//	func(c usage.Charge, cost toll.Amount) (int64, error) {
//		return cents(c, cost+cost/5) // 20% on top, where cents is RoundUp(toll.Cent)
//	}
func RoundUp(unit toll.Amount) Price {
	if unit <= 0 {
		panic("meter: RoundUp needs a positive unit")
	}
	return func(_ usage.Charge, cost toll.Amount) (int64, error) {
		n := int64(cost / unit)
		if cost%unit > 0 {
			n++
		}
		return n, nil
	}
}

// Config configures a meter.
type Config struct {
	// Price is required: weir's costs are in US dollars, and what the
	// customer's credit is counted in is the app's to decide.
	Price Price
	// ChargeWithheld charges also for answers that weir withheld because it
	// could not account for them in time (weir.Withheld). By default they are
	// free, since the customer got no whole answer, although the vendor
	// charges for them. Their cost is logged.
	ChargeWithheld bool
	// KnownAfter is how long weir may not know the cost of some of a charge's
	// requests before the rest is charged without them. Otherwise one request
	// that broke off, and that an SDK tried again by itself, would make all
	// of them free. It has to be less than the UnknownGrace of usage.Config,
	// after which nothing is charged any more. The default is four fifths of
	// that: 4 minutes.
	KnownAfter time.Duration
	// Logger gets what is worth a look. The default is slog.Default.
	Logger *slog.Logger
}

// New returns the meter that asks client, for the charges that usage.New makes
// with the same charging. The application in weir needs
// durable_usage: without it weir may lose the record of a call, which is then
// free.
//
// A charge's Ref is the ID of its weir.Trace. What weir says becomes:
//
//   - settled costs, exact or estimated: usage.Final, by cfg.Price
//   - requests under way: usage.Pending
//   - costs of which weir does not know a part: usage.Unknown, and after
//     cfg.KnownAfter usage.Final with the part it knows, which is logged. When
//     it knows none, the charge ends usage.Unpriced
//   - a Ref that is no trace ID: usage.Unknown, which ends usage.Unpriced too;
//     only an error in the log tells the two apart
//   - no request of the trace: usage.Absent, which ends usage.Unmetered and is
//     logged once
//   - anything else, such as a weir that is away or refuses the app's token:
//     an error, after which it is asked again
func New(client *weir.Client, cfg Config, charging usage.Config) (usage.Meter, error) {
	if client == nil || cfg.Price == nil {
		return nil, errors.New("meter: a client and a Price are required")
	}
	grace := cmp.Or(charging.UnknownGrace, defaultUnknownGrace)
	if cfg.KnownAfter == 0 {
		cfg.KnownAfter = grace / 5 * 4
	}
	if cfg.KnownAfter < 0 || cfg.KnownAfter >= grace {
		return nil, fmt.Errorf("meter: KnownAfter, %s, has to be less than UnknownGrace, %s, and not negative", cfg.KnownAfter, grace)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &meter{client: client, cfg: cfg}, nil
}

// defaultUnknownGrace is that of usage.Config.
const defaultUnknownGrace = 5 * time.Minute

type meter struct {
	client *weir.Client
	cfg    Config
}

func (m *meter) Read(ctx context.Context, c usage.Charge) (usage.Reading, error) {
	log := m.cfg.Logger.With(slog.String("charge", c.ID), slog.String("trace", c.Ref))
	costs, err := m.client.Costs(ctx, c.Ref)
	switch {
	case errors.Is(err, weir.ErrNoRecord):
		if c.AbsentAt.IsZero() { // the first time
			log.WarnContext(ctx, "weir has no request of a charge, which will be free: either no call reached weir, "+
				"or the weir key is of another application than the token, or that application lacks durable_usage")
		}
		return usage.Reading{Status: usage.Absent}, nil
	case errors.Is(err, weir.ErrInvalid):
		// It never becomes a trace ID, and the hold would never end.
		log.ErrorContext(ctx, "the Ref of a charge is no trace ID, so its cost cannot be found", slog.Any("error", err))
		return usage.Reading{Status: usage.Unknown}, nil
	case err != nil:
		return usage.Reading{}, err
	case costs.Status == weir.Pending:
		return usage.Reading{Status: usage.Pending}, nil
	}
	cost := costs.Cost
	if !m.cfg.ChargeWithheld {
		cost -= costs.Withheld
	}
	if costs.Status == weir.Unknown {
		if cost == 0 || c.UnknownAt.IsZero() || time.Since(c.UnknownAt) < m.cfg.KnownAfter {
			return usage.Reading{Status: usage.Unknown}, nil
		}
		log.WarnContext(ctx, "weir does not know the cost of some requests of a charge, so it is charged without them",
			slog.String("known", cost.String()), slog.Int("requests", costs.RequestCount))
	}
	if cost != costs.Cost {
		log.WarnContext(ctx, "part of a charge is free, since weir withheld its answer", slog.String("cost", costs.Withheld.String()))
	}
	if cost == 0 {
		return usage.Reading{Status: usage.Final}, nil
	}
	n, err := m.cfg.Price(c, cost)
	if err != nil {
		return usage.Reading{}, fmt.Errorf("price: %w", err)
	}
	return usage.Reading{Status: usage.Final, Cost: n}, nil
}
