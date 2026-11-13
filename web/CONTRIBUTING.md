# Building a component in web

web is the kurra component library (`src/components/<slug>/`) and the gallery and harness that render
every component state. The console is its own design authority. Components are router- and data-agnostic: no
router, no query client, no API.

No em dashes anywhere, sentence case, real kurra terms (Search, Registry, Access, Compliance, Organization;
Allowed, Quarantined, Blocked). All copy follows the [content standard](COPY.md): voice, mechanics, and the
patterns for errors, empty states and confirmations.

## Setup

```sh
make webnew-install            # or: cd web && npm install
npx playwright install chromium
```

## Commands

| Command                                                                    | What it does                                                                                                                                                                                                      |
| -------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `npm run dev`                                                              | Gallery and harness at `http://127.0.0.1:$KURRA_WEBNEW_PORT` (default 5180, `strictPort`)                                                                                                                         |
| `npm run test -- src/components/<slug>`                                    | Vitest for your component (jsdom): behavior, ARIA, keyboard, axe                                                                                                                                                  |
| `npm run test:visual -- <slug>`                                            | Rebuilds the state manifest, runs `e2e/components/<slug>.spec.ts` (every state x theme x width rendered with an axe scan, plus the behaviour specs). Other flags go to Playwright (`-g "md \[light"`, `--headed`) |
| `npm run lint`                                                             | ESLint (with the `kurra/*` rules) then `tsc`                                                                                                                                                                      |
| `npm run typecheck`                                                        | `tsc`                                                                                                                                                                                                             |
| `npm run build`                                                            | Builds the gallery (proves everything compiles and bundles)                                                                                                                                                       |
| `npm run format`                                                           | Prettier                                                                                                                                                                                                          |
| `npm run e2e`                                                              | All of Playwright (rebuilds the manifest first)                                                                                                                                                                   |
| `make webnew-install / -dev / -build / -lint / -test / -visual [C=<slug>]` | Same, from the repo root                                                                                                                                                                                          |

Environment: `KURRA_WEBNEW_PORT` (dev server and Playwright), `KURRA_WEBNEW_REUSE=1` (let Playwright
attach to a dev server you already started on that port).

### Ports and parallel agents

Each agent working in parallel uses its own git worktree and MUST use its own `KURRA_WEBNEW_PORT` (`5181`,
`5182`, ...; 5180 is the default). Vite runs with `strictPort`, and Playwright starts its own dev
server on that port and does not reuse an existing one, so a busy port fails loudly instead of silently
testing another worktree's code. `.visual/` (the state manifest) is per worktree and gitignored: two
agents never share it. Two agents in the same worktree are not supported.

### Test runner notes

- Playwright workers occasionally die with SIGSEGV. Rerun; only a failure that repeats is real.

## The workflow, per component

1. **List the contract**: every prop, part, `data-*` attribute, key, message and rule ID (`ICN-01`,
   `KBD-06`, ...), each with the test that proves it.
2. **Scaffold** `src/components/<slug>/` (layout below). Import other components only through
   `@/components/<slug>` (their `index.ts`).
3. **Write `<slug>.states.tsx` first.** One state per meaningful state of the component. Open the gallery,
   see them render, then build until they look right.
4. **Implement**. Tokens and utilities only (see "Styling rules").
5. **Unit tests** (`<slug>.test.tsx`): one `it` per rule, named `V<n> <RULE-ID> [tag] <behavior>` (CC-47).
   Roles and accessible names, no `data-testid`.
6. **Visual suite**: create `e2e/components/<slug>.spec.ts` (below), run `npm run test:visual -- <slug>`.
   Fix until every state passes axe in light and dark at every width. Open the gallery and look at each state.
7. **`npm run lint && npm run test && npm run build`** all clean.
8. Report (see "Definition of done").

The visual spec file is ten lines:

```ts
import { visualSuite } from "../support/visual";

visualSuite("button");
```

`visualSuite` renders every state in both themes at each of its widths (with its density, pointer and
interaction) and runs axe on it. For behaviour (coarse pointer, container thresholds, real Tab order,
`:focus-visible`), add a second `test.describe` in the same file using `openState(page, {...})`; see
`e2e/components/kbd.spec.ts`.

## Cross-component calls

- **`suppressTooltipFocus()`** is exported from `@/components/tooltip` (not from `overlay-stack`, which cannot import
  tooltip). Dialog, drawer, popover and menu call it in their `onCloseAutoFocus` (after restoring focus to the trigger)
  so a tooltip on that trigger does not open from the restored focus:

  ```ts
  import { suppressTooltipFocus } from "@/components/tooltip";
  // inside useOverlayLayer / Radix content
  onCloseAutoFocus={(event) => { overlay.onCloseAutoFocus(event); suppressTooltipFocus(); }}
  ```

- **Shared utilities** (`src/styles.css`, never `tokens.css`): `text-small-strong` (500 12/16),
  `text-small-strong-tabular`, `text-body-medium` (500 14/20), `text-count` (500 12/18, tabular); paddings and gaps that
  sit off the spacing scale: `pad-chip` (6px inline), `pad-count-glyph` (5px 6px), `pad-pill-glyph` (6px 8px),
  `pad-pill-header` (8px 10px), `gap-count-glyph` (3px), `gap-pill` (5px), `gap-pill-header` (6px). Use these instead of
  `[font:...]` or `[padding-inline:...]` arbitrary values. Type-style utilities are `font` shorthands: the
  `kurra/type-style-alone` rule knows the new ones.
- **Icons** for the count-badge attention mark (`attention`), inline-validation error (`error`) and progress-meter
  failure or limit (`octagon-stop`, an alias of `error`) are registry names: use `<Icon name=... />`, never inline glyphs
  and never `VerdictIcon` outside the verdict components.

## Files of a component

```
src/components/<slug>/
  <slug>.tsx             parts (flat named exports, CC-03), ref as a prop, no forwardRef (CC-12)
  <slug>.variants.ts     cva, className last through cn() (CC-06, CC-30)   [skip if one part and no variants]
  <slug>.messages.ts     default copy, no literal strings in JSX (CC-35, CC-36)
  <slug>.test.tsx        Vitest
  <slug>.states.tsx      the state registry (gallery + visual tests)
  index.ts               public exports only: named, no `export *`, no default, no third-party types (CC-04, CC-52)
e2e/components/<slug>.spec.ts
```

Shared code you may import (read-only for you): `@/lib/utils` (`cn`), `@/hooks` (`useMediaQuery`,
`useCoarsePointer`, `useFinePointer`, `useReducedMotion`, `useDelayedFlag`, `useIsTruncated`,
`useContainerWidth`, `usePresentation`, `useControllableState`, `useMergedRef`, `useAnnounce`,
`truncateMiddle`, `truncateDigest`, `formatUtcTimestamp`, `EMPTY_VALUE`, `warnOnce`), `@/test/render`
(`renderWithProviders`, `axe`), `@/test/match-media`, `@/test/resize-observer`, `@/gallery/types`.

## State files

```tsx
import { defineStates } from "@/gallery/types";

export const states = defineStates([
  {
    id: "primary-hover", // kebab-case, unique in the file; part of the harness URL
    label: "primary, hover", // shown in the gallery index
    render: () => (
      <Button variant="primary" data-visual-target>
        Approve
      </Button>
    ),
    interaction: "hover", // optional: hover | focus | focus-visible | active
    widths: [360, 840, 1280], // optional, stage widths in px; default [840]
    themes: ["light", "dark"], // optional; default both
    density: "comfortable", // optional; default comfortable
    pointer: "fine", // optional; "coarse" runs in a touch context (hasTouch)
    axeDisable: ["color-contrast"], // optional, with a comment saying why
  },
]);
```

- **What a state renders is the state's content only.** The harness supplies the stage; you do not draw the
  `.stage`, `.state` box or label. If the component needs a host owned by another component (a verdict pill
  around an icon, a button around a chip), draw that host in the states file with utilities, as scaffolding,
  and say so in a comment. `*.states.tsx` may use off-scale spacing and literal text; nothing else changes
  about the lint rules.
- **Providers.** The harness wraps every state in the shared providers that exist (`TooltipProvider`,
  `LiveRegionProvider`, `OverlayStack`; `src/lib/app-providers.tsx`). Component-specific providers (for
  example `KbdProvider`) go inside your `render`.
- **Widths** are the stage's border-box width; the container `vp` measures the content box (width minus 32).
  Responsive components list narrow 360, mid 840 and wide 1280.

### Forcing pseudo-states

Set `interaction` and mark the element to drive with `data-visual-target`:

| `interaction`   | What Playwright does to the `[data-visual-target]` element before the axe scan                   |
| --------------- | ------------------------------------------------------------------------------------------------ |
| `hover`         | `hover()`                                                                                        |
| `focus`         | `focus()` (programmatic: `:focus-visible` usually does not match)                                |
| `focus-visible` | clicks the page body, then presses Tab until the element is focused, so `:focus-visible` matches |
| `active`        | `hover()` then mouse down (released after the scan)                                              |

Never fake a state in production code with a class or prop. A state that is only reachable through
behavior (open menu, typed value) is usually a Vitest or an `openState` case, not a visual state.

### `visual: false` and `axeDisable`

A state that should not run in the visual suite (an interactive demo, an invisible component) sets
`visual: false`. It stays in the gallery and is opened from browser cases with `openState`. `axeDisable`
skips named axe rules for one state (for example `color-contrast` on a disabled control drawn as a plain
element, G-17).

## Styling rules (enforced by lint where marked)

- Tokens only. Utilities from `src/styles.css` (the token map). No raw hex, `rgb()`, palette classes
  (`kurra/no-raw-color`); no `dark:` (`kurra/no-dark-variant`, the token changes with `data-theme`); no numeric
  `z-` (`kurra/no-numeric-z`); spacing from the scale 0-6, 8, 10, 12, 16 (`kurra/space-scale`); no `sm:`/`md:`
  viewport breakpoints or width media queries (`kurra/no-viewport-breakpoint`); every container query names its
  container, `@cq-md/vp:` or `@max-[400px]/x-<slug>:` (`kurra/named-container-query`).
- A type style is a `font` shorthand: never combine `text-body`, `text-small`, ... with `font-*` weight or
  `tabular-nums` (`kurra/type-style-alone`). Use `text-body-strong`, `text-mono`. `cn()` does not stop this
  (the merge is directional); the lint rule does.
- No literal user-visible text in JSX (`kurra/no-jsx-literal`): props, children, or `<slug>.messages.ts`. Copy is
  moving to Lingui (`src/lib/i18n/README.md`): in code listed in `eslint-rules/i18n-migrated.js`, text must go through
  `t` / `<Trans>`. Format numbers, dates and plurals with `useFormat` / `@/lib/i18n`, never `toLocaleString` or `new Intl.*("en")`.
- No `transform` for layout or state marks (`kurra/no-transform-layout`, partial).
- Icons only through `@/components/icon`; sizes 12, 16, 18, 20 (48 in an empty state) (`kurra/icon-size`); no
  color, fill, stroke or opacity on an icon (`kurra/no-icon-color`); `lucide-react` and `simple-icons` only in
  `icon/registry.ts` and `icon/ecosystems.ts` (`kurra/icon-registry`); `EcosystemGlyph` only from
  `ecosystem-tile`; `VerdictIcon` only from verdict components.
- Announcements never take secret material (`kurra/no-secret-announce`).
- No em dashes in code or comments (`kurra/no-em-dash`).
- Comments stay short; a design decision that needs more than a line belongs in the architecture notes, not inline.

Also enforced: `kurra/no-container-fixed` (file-level: no `fixed` where the file declares a container; the overlay root is
exempt), `kurra/no-literal-shortcut` (a chord typed as literal keys in JSX), `kurra/field-label` (`FieldLabel` text: at most
40 characters, no colon, sentence case), `kurra/no-secret-textarea` (TXA-06), and `kurra/verdict-glyph-scope` allows
verdict-pill, stat-tile, count-badge, tree-view, timeline and command-palette.

Also enforced, from the composition contracts: `kurra/no-fixed-position` (the STK-03 allowlist, now also `bulk-bar`,
`form-layout`, `toast` and `floating-actions`; `kurra/sticky-allowlist` is its old name and resolves to the same rule),
`kurra/no-100vh` (alias of `no-vh`), `kurra/primary-in-header`, `kurra/no-nested-copy`, `kurra/no-secret-copy`,
`kurra/solid-danger-confirm-only`, `kurra/no-split-in-footer`, `kurra/one-split-per-view` (inside one JSX tree; across
files the dev warning counts), `kurra/no-nested-table`, `kurra/icon-meaning` (copy, delete or revoke, edit or rename
against literal `aria-label`s), `kurra/danger-last`, `kurra/no-hover-only`, `kurra/no-verdict-token-in-control`
(toggle-button, segmented-control, lens-switcher) and `kurra/one-verdict-pill-per-row`. All work on JSX and class strings
in one file; a rule cannot see a parent in another file. Fixtures are in `eslint-rules/index.test.js`.

Lint rules **not** implemented (listed so nobody assumes they run): `kurra/classname-allowlist` (runs on consumer code, no
allowlist is specified per component), `kurra/verdict-token-owner` (components legitimately use `--verdict-block` as the error
colour, so the rule text "for verdicts" needs a definition of a verdict use first), `stylelint declaration-strict-value` for
`.css` files (stylelint is not installed), `kurra/verdict-glyph-scope` for `CacheStateIcon` and the full "transform on a layout
element" analysis of `kurra/no-transform-layout` (only centering by translate and inline `transform` are caught). Do not rely
on them; the contract's test rows still apply.

## Definition of done

A component is done when **all** of these hold, and the report says so with numbers:

1. Every prop, part, `data-*` attribute, key, message and behavior in the contract is implemented.
2. Every rule in the contract's rule-coverage table has the test the table names, and it passes.
3. Vitest covers unit, ARIA, keyboard and axe cases (`renderWithProviders`, `axe`, `user-event`), including the
   CC-45 cases the contract lists (ref, className last, style, `data-*` mirrors, controlled and uncontrolled
   parity, `asChild`, `unavailable`, `FormData`, `messages`, no `console.error`).
4. `<slug>.states.tsx` has a state for every meaningful state of the component.
5. `npm run test:visual -- <slug>` passes for every state in light **and** dark at its widths (narrow 360,
   mid 840, wide 1280 for responsive components), and the behaviour specs pass. Report the count of states x
   themes x widths.
6. You **looked** at every state in the gallery and state what you saw.
7. `npm run lint`, `npm run typecheck`, `npm run test` and `npm run build` are clean.
8. **No file outside `src/components/<slug>/` and `e2e/components/<slug>.spec.ts` changed.** Shared files are off
   limits: `package.json`, `package-lock.json`, `src/styles.css`, `src/styles/tokens.css`, `src/lib/**`,
   `src/hooks/**`, `src/test/**`, `src/gallery/**`, `e2e/support/**`, `scripts/**`, `eslint*`, `vite*`,
   `playwright.config.ts`, and other components. If you need a change there (a hook, a token, a provider export,
   a lint rule, a dependency), make it as a separate, deliberate change and list it in the report.
9. Components import each other only through `@/components/<slug>` (the index), only those the contract's
   Dependencies section lists.

## Troubleshooting

- **Fonts.** The harness uses the `@fontsource/geist` and `@fontsource/geist-mono` files (weights 400/500/600
  and 400/500), so glyphs are identical and offline runs work. The font _stack_ is `--font-sans` /
  `--font-mono` from `tokens.css`. Wrong glyphs on every text state means fonts did not load: check the
  network tab for `/assets/geist-*`.
- **Chromium settings.** Every browser case runs with `--font-render-hinting=none`, `--disable-lcd-text`,
  `--force-color-profile=srgb`, scale factor 1 and reduced motion (`e2e/support/chromium.ts`). Do not change
  these per component.
- **Cell width.** The harness cell shrinks to its content; pass `cw` in the harness URL to pin it to a width.
- **Container queries.** Thresholds measure the content box (CC-58): a 360px stage has a 328px `vp`. Component
  containers (`x-<slug>`) and `vp` are named; an unnamed `@container` silently changes meaning.
- **Coarse pointer.** `pointer: "coarse"` on a state (or a browser case) uses a context with `hasTouch: true`,
  which makes `(pointer: coarse)` and `(hover: none)` match in Chromium.
- **Radii or shadows are square or missing**: the theme import in `src/styles.css` was removed. See
  `DEPENDENCIES.md` note 1; `e2e/tokens.spec.ts` guards it.
- **Vitest.** The floor is Vitest 2 and TypeScript 5.6: no `toHaveBeenCalledExactlyOnceWith`, no newer syntax.
  jsdom has no layout, no `container-type`, no real `ResizeObserver`: use `@/test/resize-observer` and
  `@/test/match-media`, and prove layout in Playwright. `@ts-expect-error` cases must sit inside a function that
  is never called (see `icon.test.tsx`, `typeOnly`).
- **Port already in use** (`Port 5181 is already in use`): another agent or a stale dev server has it. Pick
  another `KURRA_WEBNEW_PORT`, or set `KURRA_WEBNEW_REUSE=1` if it is your own server.

## Template checklist (copy into your report)

```
Component: <slug>            Contract: contracts-kN.md <!-- contract: <slug> -->      Port: <KURRA_WEBNEW_PORT>
[ ] Every prop, part, data attribute, key, message implemented
[ ] Every rule in the rule-coverage table has its named test, passing (list counts)
[ ] Vitest: unit / ARIA / keyboard / axe / CC-45 cases                 N tests
[ ] <slug>.states.tsx: N states
[ ] Visual: N states x themes x widths = M cases (axe), all pass; behaviour specs pass
[ ] I looked at every state in the gallery and saw: ...
[ ] npm run lint / typecheck / test / build clean
[ ] Only src/components/<slug>/** and e2e/components/<slug>.spec.ts changed
[ ] Spec deviations and decisions where the spec was silent, listed
```
