# weir/sdk

What a Go backend uses to charge its users for the model calls they make through [weir](https://github.com/luminyra/weir), without weir's server.

```sh
go get github.com/luminyra/weir/sdk
go get github.com/luminyra/weir/sdk/meter   # to charge with till
```

The package is named `weir`:

```go
import weir "github.com/luminyra/weir/sdk"
```

| To | Use |
|---|---|
| Make model calls whose cost can be found | `NewTrace`, `WithTrace`, `Transport` |
| Read what they cost | `New(ClientConfig)`, `Client.Costs` |
| Check at startup that weir tells the app its costs | `Client.Check` |
| Charge customers' credit in till | [`meter`](meter) with [`till/sdk/usage`](https://github.com/luminyra/till/tree/main/sdk#charging-for-usage) |

It does not call models: use the vendors' own SDKs. It requires [toll](https://github.com/luminyra/toll), for exact amounts of money, and the standard library. `meter` is a module of its own, since it requires till's SDK, and neither till nor weir requires it.

## What weir needs

- The application has `durable_usage`, so that a call's usage is stored before its answer ends: `weir admin apps update editor durable_usage=true`. Without it weir may lose the record of a call, which then looks like none.
- The application is linked to a ward app, and the backend has a machine there with the role `weir.usage.read` and nothing else. The `MachineTokens` of [ward/sdk](https://github.com/luminyra/ward/tree/main/sdk#machines) are a `TokenSource`.
- Its version answers `WEIR_TRACE_NOT_FOUND` for a trace it does not know, as weir does since the version that this SDK came with. `Client.Check` fails with `ErrUnexpected` on an older one.

## Calls that can be charged for

```go
client := &http.Client{Transport: &weir.Transport{}}

chat := openai.NewClient(option.WithBaseURL("https://models.example.com/v1"), option.WithAPIKey(weirKey), option.WithHTTPClient(client))
claude := anthropic.NewClient(option.WithBaseURL("https://models.example.com"), option.WithAPIKey(weirKey), option.WithHTTPClient(client))

trace := weir.NewTrace() // one for everything that is charged on its own
answer, err := chat.Chat.Completions.New(weir.WithTrace(ctx, trace), params)
```

`weirKey` is a key of the application in weir. Each SDK's `option` is its own package.

- **The trace is the app's own.** `Transport` leaves out any `traceparent`, `tracestate` and `baggage` that a request already has, so a user whose headers were copied cannot mix up the bills. A request without a trace in its context fails with `ErrNoTrace` and is not sent, since nobody could be charged for it.
- **All calls of a trace are added up**, also those that an SDK tries again.
- **Ask for `trace.ID()` after the call.** It is the trace that weir recorded, by its `X-Weir-Trace-Id`. When that is not the one sent, something in between replaces trace IDs. Further calls of the trace then fail with `ErrTraceChanged`, as their costs could not be found together. Put it right: a call whose answer never arrives cannot be found.
- **Tracing goes around it.** Give `Transport` to OpenTelemetry's as its base, not the other way round, or that one's `traceparent` is what weir gets.

## What they cost

```go
client, err := weir.New(weir.ClientConfig{URL: "https://models.example.com", Tokens: machine})

costs, err := client.Costs(ctx, trace.ID())
switch {
case errors.Is(err, weir.ErrNoRecord): // no record, yet or at all
case err != nil: // not known: ask again, and do not take it for free
case costs.Settled: // costs.Cost is final, and may be 0
case costs.Status == weir.Unknown: // weir does not know, and most likely never will
default: // under way
}
```

`Cost` is a `toll.Amount`: whole billionths of a US dollar, never a float.

| | What it means | What to do |
|---|---|---|
| `Settled`, `Cost` 0 | It cost nothing for certain | Return the hold |
| `Settled`, `Cost` over 0 | `Exact`, or an estimate that stays (`Estimated`) | Charge it |
| `Pending` | A request is under way | Ask again |
| `Unknown` | weir cannot tell the cost | Ask again for 5 minutes, then do not charge, and look into it |
| `ErrNoRecord` | weir has no request of the trace | Ask again until 2 minutes after the call ended; then there was none |
| `ErrUnavailable` | No answer in time, 429 or 5xx, after three tries | Ask again later |
| `ErrToken` | The `TokenSource` failed, as when ward is away | Ask again later |
| `ErrUnauthenticated` | weir does not accept the token | Put the deployment right |
| `ErrForbidden` | No role, or no linked application; the text says which | Put the deployment right |
| `ErrInvalid` | No trace ID, or a question weir refuses | Fix the app |
| `ErrUnexpected` | Not weir's answer: a wrong URL, a gateway without the route, an older weir, a cost that is missing | Put the deployment right |

An answer that lacks a field or contradicts itself is `ErrUnexpected`, not a cost of 0. A refusal is a `*weir.Error` with its status and weir's own words. A call takes 8 seconds at most, the token and all tries included (`ClientConfig.Timeout`).

**Long traces.** weir lists the first 100 requests and has no further page. `Cost`, `Status` and `RequestCount` are of all of them, so charge `Cost` and do not add up `Requests`; `Costs.Truncated` says that some are missing.

**Withheld answers.** When weir cannot store the usage of a call in time, it does not let the answer end. The vendor charges for it, but the user got no whole answer. `Costs.Withheld` is the part of the cost that is of such requests, with `ErrTruncated` when a long trace may have more.

## Charging with till

```go
m, err := meter.New(client, meter.Config{Price: meter.RoundUp(toll.Cent)})
charges, err := usage.New(credit.Credits, m, usage.NewPostgres(db), usage.Config{})
go charges.Run(ctx)

trace := weir.NewTrace()
c, err := charges.Hold(ctx, usage.Request{ID: requestID, Customer: userID, Currency: "USD", Max: 50, Ref: trace.ID()})
if err != nil {
	return err
}
defer func() {
	c.Ref = trace.ID() // as weir recorded it
	charges.Done(ctx, c)
}()
calling, cancel := context.WithDeadline(weir.WithTrace(ctx, trace), c.EndsAt)
defer cancel()
answer, err := chat.Chat.Completions.New(calling, params)
```

- **`Price`** turns dollars into the charge's currency. `RoundUp(toll.Cent)` charges the cost in US cents, `RoundUp(toll.Micro)` in millionths of a dollar, for a currency of the app's own whose credit covers calls that cost fractions of a cent. Write your own for another currency or to charge more than the cost.
- **Withheld answers are free** unless `ChargeWithheld`. Each is logged with its cost. A trace of more than 100 requests is charged its total less the withheld ones listed, and logged.
- **A cost that is not known is never charged and never taken for 0.** No record is `usage.Absent`, unknown is `usage.Unknown`, and any error has the question asked again; the holds end by the times of `usage.Config`.

## License

[MIT](../LICENSE)
