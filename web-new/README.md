# web-new

The kurra design-system component library and the harness that proves each component is a pixel match of its
specimen. It lives beside `web/` (which it never imports or edits) and replaces it later. 93 components plus the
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

## Swapping it in for `web/`

Not done yet. The intended path: the app imports components from `@/components/<slug>` (public `index.ts` only), mounts the
providers below once at its root, loads the same Geist fonts and `tokens.css`, and moves route by route. `web/` stays
untouched until then.

## Not done

- CI: no workflow runs these suites yet.
- Go embed: nothing builds `dist/` into the server binary; `npm run build` builds the gallery only.
- `main.tsx`: there is no application entry, router or data layer, only the gallery entry (`src/gallery/main.tsx`).
- App-root providers a real app must mount (CC-63): `KbdProvider`, `ShortcutRegistryProvider` (the shell help control and
  governance-review need it), `LiveRegionProvider`, `OverlayStack`, `TooltipProvider`, `ToastProvider`. The gallery
  harness mounts the ones that exist through `src/lib/app-providers.tsx`.
