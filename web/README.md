# weir console

The web console of [weir](../README.md): a single-page application that calls weir's admin API with the key or ward token you sign in with. It is a static site, built and deployed apart from weir.

## Build

Node.js 24 and pnpm 12:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

For live reloading against a running weir, `WEIR_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/weir/v1/` to weir.

## Code

The console is assembled from open-source parts rather than written from scratch. Its layout follows [shadcn-admin](https://github.com/satnaing/shadcn-admin): a collapsible sidebar, a user menu for language, scheme and signing out, and data tables. Its components are [shadcn/ui](https://ui.shadcn.com) on [Base UI](https://base-ui.com), generated into `src/components/ui` by the shadcn CLI (`pnpm exec shadcn add <component>`, configured by `components.json`) and drawn with the [Luminyra theme](https://github.com/luminyra/theme)'s tokens in light and dark. Pages are routed by [TanStack Router](https://tanstack.com/router) in the URL's hash, each its own chunk loaded on first visit; the API is read through [TanStack Query](https://tanstack.com/query), which refreshes every list after a change; tables are [TanStack Table](https://tanstack.com/table) in shadcn's data table, sorting, searching and paging, cursor pages included. Forms are [react-hook-form](https://react-hook-form.com) validated by [zod](https://zod.dev); text is in `src/locales/en.json` and `zh.json`, served by [i18next](https://www.i18next.com), with the language detected from the browser until one is picked. Charts are shadcn charts over [Recharts](https://recharts.org), loaded only by the pages that chart; toasts are [sonner](https://sonner.emilkowal.ski), icons [Lucide](https://lucide.dev), date pickers [React DayPicker](https://daypicker.dev), and page and list transitions [Motion](https://motion.dev).

`src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, its queries and the formatting and series logic that `pnpm test` covers.

## Configure

`config.json`, beside `index.html`, names the weir the console calls:

```json
{ "server": "https://weir.example.com" }
```

A server with a path, such as `https://example.com/gw/`, prefixes the API's paths. Without the file, or without `server`, the console calls its own origin: put the console and weir's `/weir/v1/` behind one reverse proxy and no CORS is involved. A console on another origin needs that origin in weir's `admin.cors_origins`:

```toml
[admin]
cors_origins = ["https://console.example.com"]
```

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t weir-console .
docker run -p 8081:80 -e WEIR_SERVER=https://weir.example.com weir-console
```

The image writes `config.json` from `WEIR_SERVER` at start and serves the console with the headers below. On another host, set them yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self' https://weir.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with weir's origin in `connect-src`;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

The console needs neither `'unsafe-inline'` nor `'unsafe-eval'`. Its components inject no `<style>` elements: Base UI is told not to, and `src/styles.css` holds the one rule it would have injected; sonner's stylesheet is bundled and a patch (`patches/sonner@2.0.8.patch`) stops it injecting its own; chart colors are CSS variables set through the DOM rather than a `<style>` element. Positions that Base UI computes, chart colors and the animations Motion plays are set through the DOM, which `style-src 'self'` allows. zod validates without compiling code. Motion moves nothing when the system asks for reduced motion.

Serve it over HTTPS: the token you sign in with travels in every request's `Authorization` header.
