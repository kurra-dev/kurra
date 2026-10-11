# web-new

The kurra design-system component library and the harness that proves each component is a pixel match of its
specimen. It lives beside `web/` (which it never imports or edits; `web/` is dormant and has been replaced by this app as the console). 93 components plus the
`hooks` module sit under `src/components/<slug>/`; they are router- and data-agnostic (no router, no query client, no
API). The spec they implement is the `design-system/spec` branch (contracts, specimens, tokens), checked out beside this repo.

Building a component: read [`CONTRIBUTING.md`](CONTRIBUTING.md). Where the spec disagrees with the code:
the spec feedback notes. What the pixel harness lets through on purpose:
the visual debt list. Per-component proof (rules, tests, visual class): the verification report.

## Run it

```sh
make webnew-install        # or: cd web-new && npm install; then: npx playwright install chromium
export KURRA_DS_DIR=<path to kurra-design-system>/design-system   # default ../../kurra-design-system/design-system
export KURRA_WEBNEW_PORT=5180                                      # dev server and Playwright (strictPort)
```

| Task                       | npm                                                                   | make (repo root)              |
| -------------------------- | --------------------------------------------------------------------- | ----------------------------- |
| Gallery and harness (dev)  | `npm run dev`                                                         | `make webnew-dev`             |
| Unit tests (Vitest, jsdom) | `npm run test` (one component: `npm run test -- src/components/tabs`) | `make webnew-test`            |
| Visual and browser suite   | `npm run test:visual -- <slug>`                                       | `make webnew-visual C=<slug>` |
| Lint and typecheck         | `npm run lint`                                                        | `make webnew-lint`            |
| Build                      | `npm run build`                                                       | `make webnew-build`           |
| Visual debt report         | `npm run visual:debt`                                                 |                               |
| Verification report        | `npm run verification`                                                |                               |

`npm run e2e` runs all of Playwright and does not capture references. Do not run the whole visual suite casually: it is
thousands of cases; run the suite of the component you touched.

## Layout

- `src/components/<slug>/`: `<slug>.tsx`, `.variants.ts`, `.messages.ts`, `.test.tsx`, `.states.tsx`, `index.ts`
  (and the handoff notes where a component needed something outside its directory).
- `src/hooks/`: the shared layer-0 hooks (`useControllableState`, `useAnnounce`, `usePresentation`, ...).
- `src/lib/`: `cn()`, shared types, `app-providers.tsx`. `src/styles.css` and `src/styles/tokens.css`: Tailwind 4 mapped
  onto the design tokens (`tokens.css` is byte-identical to the spec's).
- `src/gallery/`: the harness (registry, stage, compare page). `e2e/`: Playwright (`components/<slug>.spec.ts`,
  `support/` for the pixel diff). `eslint-rules/`: the `kurra/*` lint rules. `scripts/`: manifest, reference capture,
  debt and verification reports.

## Harness concepts

- **State** (`<slug>.states.tsx`): one renderable state per specimen `.state` cell; its `label` is the join key to the
  specimen. The gallery, the visual suite and the unit smoke test all read the same list.
- **Reference**: a screenshot of the specimen cell, captured from the built specimen page into `.visual/` (gitignored,
  per worktree).
- **Visual case**: state x theme x width, compared by pixelmatch against the reference and axe-scanned. `knownSpecDefect`
  is a hard pixel ceiling for a specimen that is wrong; `mask` blanks a region in both images (only glyph interiors by
  default); `visual: false` is a state with no specimen cell, proved by unit and browser cases.
- **Browser case**: a hand-written Playwright test for what a screenshot cannot show (thresholds, coarse pointer, focus
  order, contrast).

## The console

This is the web console: the Go binary embeds the app build and serves it at `/dashboard/`. The old `web/` console is
dormant (not built, embedded or served) and is going to be deleted. Pages that this app does not have yet show in the menu
as entries that are not links ("Not available yet", `implemented: false` in `src/app/layout/nav.ts`).

## The app (`/dashboard/`)

The application layer lives in `src/app/` and has its own entry, Vite config and Playwright config, so the gallery and
visual harness above are untouched. `src/components/` (and `src/hooks`, `src/lib`) must not import from `src/app` (lint
enforces it). It has the router, query client, auth guard, API core and providers, the shell and the pages built on them.

**Run it against a real server.** Start kurra (`make run` or `make dev-up`) and open `/dashboard/`, which serves the built
app (`make build` runs `make webnew-app-build` first). Or run the dev server:

```sh
make webnew-app-dev            # or: cd web-new && npm run dev:app
# https://localhost:5174/dashboard/   (KURRA_WEBNEW_APP_PORT to change the port)
```

It serves HTTPS with `deploy/dev-tls` when present (`make setup-dev`), else plain HTTP, and proxies `/api` and `/oauth`
to `VITE_PROXY_TARGET` (default `https://localhost:8080`). The session cookie is host-scoped and ignores ports, so signing
in at `https://localhost:8080/dashboard/` also signs in `https://localhost:5174/dashboard/`. Signed out, the app does
a full navigation to `/dashboard/sign-in?next=<requested /dashboard/ URL>`. The console used to live at `/dashboard-new/`:
the server redirects those addresses (`internal/api/legacy_dashboard_redirect.go`) and sign-in maps an old return address
to the new one (`LEGACY_APP_BASE` in `src/app/lib/app-base.ts`); both can go once nobody has an old address.

**Switching roles locally.** To see the app as each system role, custom tenant role and tenant, use the dev persona
switcher (local development only). `make dev-up` (also with `EDITION=enterprise`) builds kurra with it and seed one user per role, so
there is nothing extra to run:

```sh
make dev-up                    # or make dev-up EDITION=enterprise
make webnew-app-dev
# https://localhost:5174/dashboard/dev-signin.html   pick a persona to sign in (dev server only)
```

The pill at the bottom left of every page (dev server only) shows `role @ tenant`; open it to sign in as another persona.
A switch is a real session for a seeded user, so the server enforces that role: a route it cannot reach shows the 403 page.
The panel also lists the effective permissions. Personas: the five system roles, custom roles `npm-publisher`,
`registry-operator` and `no-access`, `multi` (admin in `default`, reader in `secondary`) and three users in a second
organization (`acme-main`). Re-seed after editing them in `cmd/devpersonas` with `make dev-personas-seed`. CI runs
`make dev-up DEV_UP_PERSONAS=` to skip them, since it runs a release image.

The seed also grants organization roles (`org-owner`, `org-auditor`, `org-viewer`, the dev login user as owner, and
two in `acme-main`); the list shows them as `org owner` and so on. The other personas have no org role, which is a
state worth seeing: organization access comes only from an org role, so they are refused on org routes and see no
Organization section, as is an unattributed token such as the bootstrap or `devseed` admin token. This holds in every
build, with or without a license.

Live specs sign in with `signInAs(request, { role: "reader" })` from `e2e/live/support.ts`. None of this is in the
production build: the server code needs `-tags devlogin` (`make check-no-devlogin`, part of `make ci`), and the panel and
`dev-signin.html` exist only on the Vite dev server.

| Task                              | npm                  | make                    |
| --------------------------------- | -------------------- | ----------------------- |
| Dev server (port 5174)            | `npm run dev:app`    | `make webnew-app-dev`   |
| Build into `dist-app/`            | `npm run build:app`  | `make webnew-app-build` |
| App browser specs (mocked `/api`) | `npm run e2e:app`    |                         |
| Regenerate the route tree         | `npm run gen:routes` |                         |

**Build output and the Go server.** `npm run build:app` writes `web-new/dist-app/` (assets referenced under
`/dashboard/assets/`). `dist-app/index.html` is a tracked placeholder so a Go `//go:embed` compiles on a fresh clone;
the real build overwrites it (do not commit the overwritten file). The server serves that directory under `/dashboard/*`
with an SPA fallback to `index.html` and a 404 for a missing file under `assets/` (`internal/api/spa.go`). The router
basepath, `base` in `vite.app.config.ts`, the Playwright base URL and the server mount all derive from `APP_BASE` in
`src/app/lib/app-base.ts` (the Go side repeats it as `dashboardPrefix`).

**Layout of `src/app/`.**

- `index.html`, `main.tsx`: the entry (fonts, `styles.css`, query client, router).
- `providers.tsx`: `QueryProviders` (outside the router) and `DesignSystemProviders` (inside it: TooltipProvider,
  LiveRegionProvider, OverlayStack with only `#root` inert, ToastProvider, ShortcutRegistryProvider, which mounts
  KbdProvider). `router.ts`: `createAppRouter`.
- `routes/`: file-based TanStack routes (`routeTree.gen.ts` is generated and gitignored). `__root` (providers, not-found),
  `index` (`/`), `_authenticated` (guard, `AuthProvider`, `AppLayout`), `_authenticated.packages.index` (`/packages`).
- `lib/`: `api.ts` (fetch wrapper, `APIError`, `api`), `types.ts` and `types-*.ts` (aliases of the generated
  `api-schema.gen.ts`), `query-client.ts`, `query-string.ts`, `queries/`, `auth.tsx` (`useMeQuery`, `useAuth`, `signOut`),
  `guards.ts`, `paths.ts` (base path, sign-in hand-off), `next-path.ts` (`safeNextPath`, keep its tests).
- `layout/app-layout.tsx`: placeholder frame the shell replaces. `screens/`: page components.

**Add a route.** Create `routes/_authenticated.<name>.index.tsx` (or `.$param.tsx`) with `createFileRoute("/_authenticated/<name>/")`,
`validateSearch` for query params, and a component from `screens/`. Run `npm run dev:app` (or `npm run gen:routes`) to regenerate
the tree. Anything under `_authenticated` gets the guard, `useAuth()` and the frame.

**Add an API endpoint.** The shapes come from the server, not from hand-written types:

1. Annotate the Go handler (swag), then `make openapi-gen EDITION=enterprise` and `make webnew-api-gen`. Both outputs are
   committed (`docs/openapi/swagger.*`, `web-new/src/app/lib/api-schema.gen.ts`); `npm run lint` fails when the generated
   file is stale. A field is required in the generated type exactly when the Go struct has no `omitempty` on it; a pointer
   that can be `null` on the wire needs `extensions:"x-nullable"`, and a type whose enum is not the whole truth (custom
   role names) needs `swaggertype:"string"`, so the spec says what the server sends.
2. Alias the schema in `lib/types-<area>.ts` with `Schema<"...">` (see `lib/api-types.ts`). Use `allOf<Union>()` for a
   runtime list of an enum and `Labeled<Union, V>` for a label table, so a new server value fails the build.
3. Add the call to a `lib/queries/<area>.ts` module: a function with a trailing `signal?: AbortSignal` that passes it to
   `request(method, path, body, { signal })`, and a `queryOptions(...)` factory for the page's primary query whose `queryFn`
   forwards TanStack's `signal`. The hook spreads the factory. Do not add `retry` or `staleTime` unless the query really
   differs: `lib/query-client.ts` sets one retry of a 5xx or network error, never a 4xx, and a 30 s freshness.
4. If a route's first request can start before its page renders, add a `<screen>-prefetch.ts` that builds the same query
   the page builds and call it from the route's `loader` (`screens/blocked-packages/blocked-prefetch.ts` is the model;
   `src/app/route-loaders.test.tsx` proves the request is issued before the page renders and is not repeated).

A 401 from any query or mutation sends the browser to sign-in via `lib/query-client.ts`; a successful mutation refreshes
the menu counts. Reads time out after 30 s (`READ_TIMEOUT_MS` in `lib/api.ts`).

**Bundle.** `make webnew-bundle-report` shows what the entry chunk ships and where its bytes come from;
`make webnew-bundle-check` fails above `scripts/bundle-budget.json`. React, the router and the UI primitives are vendor
chunks (`vite.app.config.ts`); load a heavy part that only an open overlay needs with `React.lazy`.

## Not done

- CI: no workflow runs these suites yet.
- Go embed: the server does not embed `dist-app/` yet (see "The app" below); `npm run build` builds the gallery only.
- App-root providers a real app must mount (CC-63): `KbdProvider`, `ShortcutRegistryProvider` (the shell help control and
  governance-review need it), `LiveRegionProvider`, `OverlayStack`, `TooltipProvider`, `ToastProvider`. The gallery
  harness mounts the ones that exist through `src/lib/app-providers.tsx`.
