# weir console

The web console of [weir](../README.md): a single-page application that calls weir's admin API with a sign-in at ward, a same-origin password session, a key or a ward token. It is a static site, built and deployed apart from weir.

## Build

Node.js 24 and pnpm 12:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

`pnpm look` serves the console over made-up data, with neither weir nor ward (`look/mock.ts`), and `pnpm test:browser` builds that and opens every page in a browser, in both languages and schemes and at three widths, through [axe](https://github.com/dequelabs/axe-core) and by the keyboard; it needs `pnpm exec playwright install chromium` once.

For live reloading against a running weir, `WEIR_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/weir/v1/` to weir.

## Code

The console is assembled from open-source parts rather than written from scratch, and its shell, tables, forms and dialogs, and signing in at ward, are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), which Luminyra's consoles share. Those parts are not in this repository: a change to one is made there, and `package.json` names the commit it comes from. `src/components` holds what only this console has. Its look is that of all of them, from `console.css` of the [Luminyra theme](https://github.com/luminyra/theme): white cards with a hairline around them on a cool page, in light and dark. The overview's figures are read each by itself, so that one slow answer holds up no other (`src/features/overview`), and the usage page has the charts per day (`src/features/usage/trends.tsx`). The sidebar folds to icons, and the header has a search menu (shadcn's Command on [cmdk](https://cmdk.paco.me), Ctrl K or ⌘K), a light and dark toggle and a user menu for language, scheme and signing out. A table measures itself, not the window, and leaves out its lesser columns where it is narrow (`@max-3xl/table:hidden`); on a phone each row is a block with all of them. Its components are [shadcn/ui](https://ui.shadcn.com) on [Base UI](https://base-ui.com), from that package; the few that weir alone uses are in `src/components/ui`, added by the shadcn CLI (`pnpm exec shadcn add <component>`, configured by `components.json`). Colors are the theme's, the charts' too. Text is IBM Plex Sans, bundled from [Fontsource](https://fontsource.org) so no font is fetched from elsewhere, with system CJK fonts after it. Pages are routed by [TanStack Router](https://tanstack.com/router) in the URL's hash, each its own chunk loaded on first visit; the API is read through [TanStack Query](https://tanstack.com/query), which refreshes every list after a change; tables are [TanStack Table](https://tanstack.com/table) in shadcn's data table, sorting, searching and paging, cursor pages included. Forms are [react-hook-form](https://react-hook-form.com) validated by [zod](https://zod.dev); text is in `src/locales/en.json` and `zh.json`, served by [i18next](https://www.i18next.com), with the language detected from the browser until one is picked. Charts and flows are the package's too: charts by the day are drawn by [Recharts](https://recharts.org), loaded only by the pages that have one, and the flows of requests, on the overview (`src/lib/flow.ts` reads it from the usage) and on the routes' pages (`src/lib/tiers.ts` has the order targets are tried in), are its `FlowGraph`, a table where there is no room; the sign-in page and the search menu are loaded only when needed; toasts are [sonner](https://sonner.emilkowal.ski), icons [Lucide](https://lucide.dev), the vendors' marks beside providers and models [LobeHub Icons](https://github.com/lobehub/lobe-icons) (MIT, served from the Luminyra image CDN; `src/lib/brand-images.ts` pins the artwork URLs and `src/lib/brands.ts` names a model's vendor), date pickers [React DayPicker](https://daypicker.dev), and what fades in [Motion](https://motion.dev).

`src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, its queries and the formatting, series and search-matching logic that `pnpm test` covers.

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `weir-console` and imports `weir-console/embed` (`src/embed.tsx`): the whole console without its frame, and a card for its first page (`src/features/embed`). bridge signs the operator in at ward, so whatever is about passwords is left out there; an admin sees the whole console and anybody else their own account, as here. weir's applications are its own: the app picked in bridge has nothing to do with these pages. bridge passes the admin API alone on, so with a new key and on the page of MCP servers the console says that it does not know the address that clients call. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. `src/app.tsx` and `src/main.tsx` are of the console that stands alone.

## Configure

`config.json`, beside `index.html`, names the weir the console calls:

```json
{ "server": "https://weir.example.com" }
```

A server with a path, such as `https://example.com/gw/`, prefixes the API's paths. Without the file, or without `server`, the console calls its own origin: put the console and weir's `/weir/v1/` behind one reverse proxy (with `/mcp` too when MCP clients use the address the console shows) and no CORS is involved. A console on another origin needs that origin in weir's `admin.cors_origins`:

```toml
[admin]
cors_origins = ["https://console.example.com"]
```

`look_domain`, optional, is the domain above ward and the consoles of a deployment, such as `example.com`, and the same in all of them and in ward's configuration. What is picked in one console, the language, the theme color and the light or dark scheme, and the language or the scheme picked on ward's login page, are then [those of all](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles). Without it each console keeps its own.

## Signing in at ward

The console asks weir (`GET /weir/v1/auth/methods`) how it signs members in. When weir runs with ward, whoever opens the console without a session goes straight to ward's login page, the one place where members sign in; whether accounts may be signed up for there is the ward app's setting. The console's own sign-in page, with a password or a key, stays at `#/sign-in`, and shows after a sign-in at ward failed. The console signs in at ward as an OpenID Connect public client: the authorization code flow with PKCE (`S256`), `state` and `nonce`, the endpoints discovered from `<issuer>/.well-known/openid-configuration` (`src/lib/ward.ts` sets it up; the flow is `lib/ward` and `lib/oidc` of `@luminyra/console`). The tokens stay in the tab's sessionStorage, the access token is renewed a minute before it expires, and signing out goes through ward's logout. The app in ward (weir's `ward.console_app`) needs:

- the console's address, such as `https://console.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins, for the token endpoint and the list of the user's organizations.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t weir-console .
docker run -p 8081:80 -e WEIR_SERVER=https://weir.example.com -e WEIR_WARD=https://auth.example.com weir-console
```

The image writes `config.json` from `WEIR_SERVER` and the optional `LOOK_DOMAIN` at start and serves the console with the headers below; `WEIR_WARD` is the origin of the ward that signs members in, and is left out without one. On another host, set them yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data: https://images.luminyra.dev https://auth.example.com; style-src 'self'; script-src 'self'; connect-src 'self' https://weir.example.com https://auth.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with weir's and ward's origins in `connect-src`, and ward's in `img-src`, for the icons of apps;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

The console needs neither `'unsafe-inline'` nor `'unsafe-eval'`. Its components inject no `<style>` elements: Base UI is told not to, and the package's `console.css` holds the one rule it would have injected; sonner's stylesheet is bundled and a patch (`patches/sonner@2.0.8.patch`) stops it injecting its own; chart colors are CSS variables set through the DOM rather than a `<style>` element. Positions that Base UI computes, chart colors and the animations Motion plays are set through the DOM, which `style-src 'self'` allows. zod validates without compiling code. Motion moves nothing when the system asks for reduced motion.

Serve it over HTTPS: the token you sign in with travels in every request's `Authorization` header.
