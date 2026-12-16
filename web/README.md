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

The console needs no `'unsafe-inline'`: its components, built on [Base UI](https://base-ui.com), inject no `<style>` elements, and the positions they compute and the animations [Motion](https://motion.dev) plays are set through the DOM, which `style-src 'self'` allows. Motion moves nothing when the system asks for reduced motion.

Serve it over HTTPS: the token you sign in with travels in every request's `Authorization` header.
