# Weir administration for Go

Use `github.com/luminyra/weir/sdk/go/admin` in a trusted backend to manage a Weir instance. The [main SDK](../README.md) covers member self-service, application usage and charging.

Weir checks each call under `/weir/v1/admin`. A Weir key must have its admin flag set and belong to a member who still has the admin role. An installation with Ward sign-in can also accept a Ward access token mapped to an administrator. A machine with only `weir.usage.read` cannot administer Weir. Keep this token source separate from model traffic and never forward an administrator credential to a browser.

## Read providers

```go
import (
    "context"

    weir "github.com/luminyra/weir/sdk/go"
    "github.com/luminyra/weir/sdk/go/admin"
)

func providerIDs(ctx context.Context, tokens weir.TokenSource) ([]string, error) {
    c, err := admin.New(weir.ClientConfig{
        URL: "https://models.example.com", Tokens: tokens,
    })
    if err != nil {
        return nil, err
    }
    var ids []string
    q := admin.PageQuery{Limit: 50}
    for {
        page, err := c.ListProviders(ctx, q)
        if err != nil {
            return nil, err
        }
        for _, provider := range page.Items {
            ids = append(ids, provider.ID)
        }
        if page.Next == "" {
            return ids, nil
        }
        q.After = page.Next
    }
}
```

`tokens.Token(ctx)` returns the raw token without a Bearer prefix. `New` validates configuration locally. Use `Status(ctx)` to check access. Reuse the client across goroutines if its token source is safe for concurrent use. Keep filters fixed when passing `Next` to the next call. Pass IDs and model names as plain strings, including any `/` inside a model name.

## Write only the intended fields

In a patch, omitted pointers, slices and maps leave the corresponding setting alone. Pass `new(false)` for an explicit false, or an empty non-nil slice for `[]`. A `Nullable[T]` has three states. Its zero value omits the field, `admin.Set(v)` supplies a value and `admin.Clear[T]()` sends JSON null.

```go
provider, err := c.UpdateProvider(ctx, providerID, admin.ProviderPatch{
    ProxyID: admin.Set(proxyID),
    Quota:   admin.Clear[admin.QuotaSource](),
})
```

`PutBudget` replaces the subject's limits. Use `toll.Amount` from `github.com/luminyra/toll` to preserve billionths of a US dollar. A nil `Spent` or `Reserved` indicates that enforcement is off.

```go
budget, err := c.PutBudget(ctx, "member:"+memberID, admin.BudgetRequest{
    Limits: []admin.Limit{{Window: "day", Max: 5 * toll.Dollar}},
})
```

## Management operations

| Area | Entry points and behavior |
|---|---|
| Applications, projects and members | List, get, create, update and delete each resource. `LinkedApplication(ctx, issuer, appID)` returns nil without an error for an unlinked Ward registration. `ReadmitMember` explicitly confirms re-admission after Ward deletion. |
| Keys and budgets | `ListKeys` filters by member and application. `CreateKey` returns the plaintext secret once in `IssuedKey.Key`. Store it securely and retain `Record.ID` for revocation with `DeleteKey`. List, get, put or delete budgets by subject. |
| Providers and credentials | Manage providers, credentials and proxies. Check connectivity with `TestProvider`, `TestProxy` and `TestNewProxy`. Inspect upstream models and quota, refresh quota and apply presets. |
| OAuth | `StartOAuth` returns a browser authorization URL or device verification instructions. Pass the browser callback in `OAuthComplete.Callback`. For a device flow, call `CompleteOAuth` without a callback at the returned interval until expiry. HTTP 202 gives `Pending`, HTTP 201 gives `Credential`. Keep callbacks and device codes private. |
| Models and routes | `PutModel`, `UpdateModel`, `DeleteModel`, `ListModels` and `UnpricedModels` manage local settings. `CatalogStatus`, `SyncCatalog` and `CatalogModel` access the catalog. Manage routes and inspect `RouteStatus` and `RecentRouting`. |
| Gateways | Read `GatewayStatus`. Pass the reviewed `Revision` and `Draft` to `PublishGateway`, or the current revision and a historical `Source` to `RollbackGateway`. Refresh and review after a conflict. `DrainGateway` accepts both drain and resume. |
| Policies, alerts and MCP | Manage and test policies and alerts. Manage MCP servers and grants, list or refresh tools, and inspect calls. |
| Monitoring | `Status`, `Capacity`, `Usage`, `RecentUsage` and `AuditLog` read instance-wide data. Restrict access to request metadata and audit details. |

## Failures and recovery

HTTPS is the default and redirects are refused. The default eight-second timeout covers token lookup and all attempts. GET calls retry on `weir.ErrUnavailable` up to three attempts in total. Other methods are sent once. If the outcome of a write is unknown, read the affected resource first. For a lost issuance response, find and revoke any unwanted key before issuing another.

Use `errors.Is` with `weir.ErrArgument`, `weir.ErrToken`, `weir.ErrUnauthenticated`, `weir.ErrForbidden`, `weir.ErrUnavailable` and `weir.ErrUnexpected`. `errors.As` can recover `*weir.Error` with HTTP status, code and reason. The admin client removes free-form HTTP error details because they can echo sensitive input. Avoid logging request bodies, token source errors, provider credentials or key issuance replies.
