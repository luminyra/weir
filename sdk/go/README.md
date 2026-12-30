# weir/sdk

Go clients for [weir](https://github.com/luminyra/weir) usage reports, member self-service, [administration](admin/README.md) and charging for model calls.

```sh
go get github.com/luminyra/weir/sdk/go
go get github.com/luminyra/weir/sdk/go/meter   # to charge with till
```

The package is named `weir`:

```go
import weir "github.com/luminyra/weir/sdk/go"
```

| To | Use |
|---|---|
| Report usage for the linked application | `New(ClientConfig)`, `Client.Usage` |
| Break down usage by end user or resource | `NewEndUsers(ClientConfig)`, `EndUserClient.Usage` |
| Manage a member's profile and keys, read usage and budgets | `NewMember(ClientConfig)`, `MemberClient` |
| Manage providers, routes, models, projects, keys and budgets | [`admin.New(weir.ClientConfig)`](admin/README.md), `admin.Client` |
| Make model calls whose cost can be found | `NewTrace`, `WithTrace`, `Transport` |
| Read what they cost | `New(ClientConfig)`, `Client.Costs` |
| Check at startup that weir tells the app its costs | `Client.Check` |
| Charge customers' credit in till | [`meter`](meter) with [`till/sdk/go/usage`](https://github.com/luminyra/till/tree/main/sdk/go#charging-for-usage) |

It does not call models: use the vendors' own SDKs. It requires [toll](https://github.com/luminyra/toll), for exact amounts of money, and the standard library. `meter` is a module of its own, since it requires till's SDK, and neither till nor weir requires it.

## Credentials and usage reports

Use a separate `TokenSource` for each identity. Its `Token(context.Context) (string, error)` returns the raw credential without a Bearer prefix. Keep machine credentials and keys that can read other users' data on the backend.

| Constructor | Credential | Scope |
|---|---|---|
| `New` | A ward machine with only `weir.usage.read` | The application linked to that ward app |
| `NewEndUsers` | The application's own weir key with `end_users` | Requests naming an end user, across the application's keys |
| `NewMember` | A ward user's access token or a personal weir key | The current member. Creating a key requires a ward session |
| [`admin.New`](admin/README.md) | A Weir administrator key owned by an administrator, or a Ward administrator session accepted by Weir | Instance-wide management. Use only in trusted backend processes |

```go
const gateway = "https://models.example.com"
app, err := weir.New(weir.ClientConfig{URL: gateway, Tokens: machine})
if err != nil {
    return err
}
report, err := app.Usage(ctx, weir.UsageQuery{By: "day", Split: "model"})
if err != nil {
    return err
}
users, err := weir.NewEndUsers(weir.ClientConfig{URL: gateway, Tokens: appKey})
if err != nil {
    return err
}
q := weir.EndUserUsageQuery{From: report.From, To: report.To, Limit: 50}
for {
    page, err := users.Usage(ctx, q)
    if err != nil {
        return err
    }
    // Process page.Rows here.
    if page.Next == "" {
        break
    }
    q.After = page.Next
}
```

The default period is the last 30 days. `TotalRequests` and `TotalCost` cover **one page**. Keep the period and filters fixed across pages. Only grouping by `end_user` supports pagination. For a single resource set both `EndUser` and `Resource`. The SDK checks that weir confirms the resource even on an empty page. `DailyLimit` is zero without a daily resource cap.

Rows include token and media counts, latency percentiles and costs in `toll.Amount`. `EstimatedCost` is part of `Cost`. `UnknownRequests` counts calls whose price is unknown. Use `Costs` below to settle charges.

## Member self-service

```go
member, err := weir.NewMember(weir.ClientConfig{URL: gateway, Tokens: user})
if err != nil {
    return err
}
identity, err := member.Me(ctx)
if err != nil {
    return err
}
// Read identity.Member and either identity.Ward or identity.Key and identity.Application.
keys, err := member.ListKeys(ctx, 50, "")
```

- `UpdateMe` applies only non-nil fields of `ProfilePatch`. Pass a pointer to an empty string to clear an email or avatar. Ward may control the name and email.
- `KeyOptions` gives the default application's models and rate defaults. `CreateKey` returns the plaintext secret once in `IssuedKey.Key`. Never log it. If the reply is lost, check `ListKeys` and revoke any unwanted key by its public ID with `RevokeKey` before trying again. Pass `keys.Next` to `ListKeys` for the next page when nonempty.
- `Usage` accepts a `MemberUsageQuery` with optional project and session filters. `Budgets` returns spending limits. Nil `Spent` and `Reserved` mean enforcement is off.

All clients use HTTPS by default and refuse redirects. The default timeout is eight seconds including token lookup. Reads get up to three attempts on `ErrUnavailable`. Writes are sent once. `ErrArgument` marks local input errors and `ErrUnexpected` covers malformed replies. Use `errors.As` with `*weir.Error` for HTTP refusals.

## What charging needs

- The application has `durable_usage`, so that a call's usage is stored before its answer ends: `weir admin apps update editor durable_usage=true`. Without it weir may lose the record of a call, which then looks like none.
- The application is linked to a ward app, and the backend has a machine there with the role `weir.usage.read` and nothing else. The `MachineTokens` of [ward/sdk](https://github.com/luminyra/ward/tree/main/sdk/go#machines) are a `TokenSource`.
- The keys that the calls are made with are of that same application. Otherwise their costs are not found.
- Its version is that which this SDK came with, or later. `Client.Check` fails with `ErrUnexpected` on an older one.

`Client.Check` finds a wrong URL, an older weir, a token that is refused and a missing role or link. **It cannot find keys of another application, nor a missing `durable_usage`**, since it makes no call to a model. Either makes calls free: make one after each deployment and read its costs. While the app runs, `meter` logs each charge that weir has no request of, and `Trace.Answered` says whether weir had answered.

## Calls that can be charged for

```go
client := &http.Client{Transport: &weir.Transport{}}

chat := openai.NewClient(option.WithBaseURL("https://models.example.com/v1"), option.WithAPIKey(weirKey), option.WithHTTPClient(client))
claude := anthropic.NewClient(option.WithBaseURL("https://models.example.com"), option.WithAPIKey(weirKey), option.WithHTTPClient(client))

trace := weir.NewTrace() // one for everything that is charged on its own
answer, err := chat.Chat.Completions.New(weir.WithTrace(ctx, trace), params)
```

`weirKey` is a key of the application in weir. Each SDK's `option` is its own package.

- **The trace is the app's own.** `Transport` leaves out any `traceparent`, `tracestate` and `baggage` that a request already has, so a user whose headers were copied cannot mix up the bills. It also leaves out trailers and the headers meant for one connection alone, `Connection`, `Proxy-Connection`, `Keep-Alive`, `TE`, `Trailer`, `Transfer-Encoding` and `Upgrade`: with `Connection: traceparent`, a user could have a proxy on the way delete the app's trace. It therefore carries no WebSocket. All other headers go as they are, so do not copy a user's without need. A request without a trace in its context fails with `ErrNoTrace` and is not sent, since nobody could be charged for it.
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
| `Unknown` | weir cannot tell the cost of one request or more; `Cost` is that of the others | Ask again for some minutes, then charge what is known, or nothing, and look into it |
| `ErrNoRecord` | weir has no request of the trace | Ask again until 2 minutes after the call ended; then there was none |
| `ErrUnavailable` | No answer in time, 429 or 5xx, after three tries | Ask again later |
| `ErrToken` | The `TokenSource` failed, as when ward is away | Ask again later |
| `ErrUnauthenticated` | weir does not accept the token | Put the deployment right |
| `ErrForbidden` | No role, or no linked application; the text says which | Put the deployment right |
| `ErrInvalid` | The ID is no trace ID; weir was not asked | Fix the app |
| `ErrUnexpected` | Not an answer to the question: a wrong URL, a gateway without the route, an older weir, a cost that is missing or does not add up, a 400, as for a machine that has `weir.admin` too | Put the deployment right |

An answer that lacks a field or contradicts itself is `ErrUnexpected`, not a cost of 0. A refusal is a `*weir.Error` with its status and weir's own words, cut to 1 KiB. A call takes 8 seconds at most, the token and all tries included (`ClientConfig.Timeout`).

**Long traces.** weir lists the first 100 requests and has no further page. `Cost`, `Status` and `RequestCount` are of all of them, so charge `Cost` and do not add up `Requests`; `Costs.Truncated` says that some are missing.

**Withheld answers.** When weir cannot store the usage of a call in time, it does not let the answer end. The vendor charges for it, but the user got no whole answer. `Costs.Withheld` is the part of `Cost` that is of such requests, listed or not.

## Charging with till

```go
cfg := usage.Config{} // the same for both
m, err := meter.New(client, meter.Config{Price: meter.RoundUp(toll.Cent)}, cfg)
charges, err := usage.New(credit.Credits, m, usage.NewPostgres(db), cfg)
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
- **Withheld answers are free** unless `ChargeWithheld`. Their cost is logged.
- **A cost that is not known is never charged and never taken for 0.** No record is `usage.Absent`, unknown is `usage.Unknown`, and any error has the question asked again; the holds end by the times of `usage.Config`.
- **One request of unknown cost does not make the others free.** The vendors' SDKs try a call again by themselves after a 500 or a lost connection, so a charge may have one request that weir cannot price beside one that it can. weir is given `KnownAfter` to find out, by default four fifths of `usage.Config.UnknownGrace`, 4 minutes. After that the known part is charged, and the rest stays free. The charge ends `usage.Charged` like any other; a warning in the log has `known`, what weir knew of the cost. `KnownAfter` has to be less than `UnknownGrace`, or `New` fails: give it the same `usage.Config` as `usage.New`. When nothing is known the charge ends `usage.Unpriced`.
- **What to watch in the log.** A charge ends `usage.Unmetered` when weir has no request of it: the call never reached weir, its key is of another application, or `durable_usage` is off. The meter warns of it the first time it asks. A `Ref` that is no trace ID ends `usage.Unpriced`, like a cost that weir does not know, and only an error in the log, `the Ref of a charge is no trace ID`, tells the two apart.

## License

[MIT](../LICENSE)
