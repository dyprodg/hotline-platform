# ADR 0006: Front end inside wallboard-api, analytics in the browser

## Context

Stage 5 adds two pages: a live wallboard and a report over historical data.
The demo server shares 8 GiB and 4 CPUs with other services, the repository
is public, and nothing may cost money.

## Decision

1. **wallboard-api serves the built front end** from `/web` in its own
   image. No web server pod, no extra memory: the files are indexed at start
   and sent with `sendfile`. Precompressed `.br` and `.gz` files are chosen by
   `Accept-Encoding`; hashed assets are cached for a year, everything else is
   revalidated by ETag. Only indexed files are served; `/`, `/wallboard` and
   `/report` return `index.html`. The API and the ops port are unchanged.
2. **The report runs in the browser with DuckDB-WASM.** `hotline-sim run
   -parquet` writes one table of additive counters per 15-minute interval
   (see `internal/export`). Summing any selection and dividing afterwards
   gives the same figures as `internal/kpi`; Go and browser tests prove it.
   A file the visitor opens never leaves the device.
3. **Single-threaded DuckDB (`eh` build).** The threaded build needs
   `SharedArrayBuffer` and therefore cross-origin isolation (COOP and COEP)
   for no gain on a few thousand rows. `eh` needs WebAssembly exceptions,
   which every current browser has; the larger `mvp` build is not shipped.
4. **Nothing from other servers at run time.** DuckDB-WASM loads its Parquet
   reader from `extensions.duckdb.org` by default. The build downloads that
   file once, checks its SHA-256 (`web/scripts/assets.ts`) and serves it
   from `/duckdb/`; DuckDB also checks its signature. Fonts are system fonts.
5. **Content security policy** of the pages: `default-src 'none'`, scripts,
   workers, styles and connections from `'self'` only, plus
   `'wasm-unsafe-eval'` so the browser may compile WebAssembly. No inline
   script or style, no `eval`. Charts are plain SVG; the only library is
   Preact.

## Consequences

- The wallboard-api image grows by about 55 MB on disk (the DuckDB engine,
  raw and compressed). The wallboard page itself loads about 15 kB; DuckDB
  (about 7 MB compressed) loads only on the report page.
- Updating `@duckdb/duckdb-wasm` may change the engine version; the
  extension path and checksum in `web/scripts/assets.ts` must follow.
- The pages are public like the API unless the login is on (stage 6):
  wallboard-api then serves its own login page at `/login` (no JavaScript,
  its own stylesheet, CSP `form-action 'self'`) and answers every other path
  only with a signed session cookie. The front end follows a 401 to the login
  and shows "Sign out" when `/api/v1/session` names a user. Details:
  `internal/app/wallboard/auth.go` and `deploy/orion/README.md`.
