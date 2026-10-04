# Building a component in web-new

web-new is the kurra design-system component library (`src/components/<slug>/`) and the harness that
proves each component is a pixel match of its specimen in `design-system/spec`. It is developed beside
`web/` and replaces it later. Components are router- and data-agnostic: no router, no query client, no API.

Read, in this order, before you start: your component's block in `design-system/spec/contracts-k*.md`
(`<!-- contract: <slug> -->`), its fragment `frag-*.md`, `spec/CONTRACT_CONVENTIONS.md` (CC-nn),
`spec/00-core.md` (G-nn), `spec/TAILWIND_TOKEN_MAP.md`. The spec branch is **upstream and read-only**:
if the spec is wrong, say so in your the handoff notes; never edit it. No em dashes anywhere, sentence case,
real kurra terms (Search, Registry, Access, Compliance, Organization; Allowed, Quarantined, Blocked). All copy
follows the [content standard](COPY.md): voice, mechanics, and the patterns for errors, empty states and confirmations.

## Setup

```sh
make webnew-install            # or: cd web-new && npm install
npx playwright install chromium
```

The spec must be checked out beside this repo: `KURRA_DS_DIR` (default
`../../kurra-design-system/design-system`, relative to `web-new/`).

## Commands

| Command                                                                    | What it does                                                                                                                                                                                                                                                                                       |
| -------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `npm run dev`                                                              | Gallery and harness at `http://127.0.0.1:$KURRA_WEBNEW_PORT` (default 5180, `strictPort`)                                                                                                                                                                                                          |
| `npm run test -- src/components/<slug>`                                    | Vitest for your component (jsdom): behavior, ARIA, keyboard, axe                                                                                                                                                                                                                                   |
| `npm run test:visual -- <slug>`                                            | Rebuilds the state manifest, captures missing or stale references from the specimen, runs `e2e/components/<slug>.spec.ts` (every state x theme x width, each with a pixel diff **and** an axe scan). `--update-reference` recaptures. Other flags go to Playwright (`-g "md \[light"`, `--headed`) |
| `npm run spec:reference -- <slug>`                                         | Reference capture only. `--force` recapture, `--rebuild` rebuild the specimen page, `--check` list missing references and exit 1                                                                                                                                                                   |
| `npm run visual:debt`                                                      | Writes the visual debt list: every `knownSpecDefect` state (ceiling, reason) and every mask that is not a glyph interior                                                                                                                                                                               |
| `npm run lint`                                                             | ESLint (with the `kurra/*` rules) then `tsc`                                                                                                                                                                                                                                                       |
| `npm run typecheck`                                                        | `tsc`                                                                                                                                                                                                                                                                                              |
| `npm run build`                                                            | Builds the gallery (proves everything compiles and bundles)                                                                                                                                                                                                                                        |
| `npm run format`                                                           | Prettier                                                                                                                                                                                                                                                                                           |
| `npm run e2e`                                                              | All of Playwright (rebuilds the manifest first; does **not** capture references)                                                                                                                                                                                                                   |
| `make webnew-install / -dev / -build / -lint / -test / -visual [C=<slug>]` | Same, from the repo root                                                                                                                                                                                                                                                                           |

Environment: `KURRA_WEBNEW_PORT` (dev server and Playwright), `KURRA_DS_DIR` (spec location),
`KURRA_WEBNEW_REUSE=1` (let Playwright attach to a dev server you already started on that port),
`KURRA_VISUAL_MAX_RATIO`, `KURRA_VISUAL_MAX_PIXELS` (tolerance, see below).

### Ports and parallel agents

Each agent works in its own git worktree and MUST use its own `KURRA_WEBNEW_PORT` (the coordinator assigns
`5181`, `5182`, ...; 5180 is the default). Vite runs with `strictPort`, and Playwright starts its own dev
server on that port and does not reuse an existing one, so a busy port fails loudly instead of silently
testing another worktree's code. `.visual/` (references, actual images, diffs, the specimen build) is
per worktree and gitignored: two agents never share a cache. Two agents in the same worktree are not supported.

#### Creating a worktree for a component agent

Sparse worktree plus a cloned `node_modules` (fast, no reinstall). From the coordinator checkout:

```sh
git worktree add --no-checkout -b wn/<slug> ../kurra-web-new-wt/<slug> feat/web-new
cd ../kurra-web-new-wt/<slug>
git sparse-checkout set web-new && git checkout
cp -cR ../../kurra-web-new/web-new/node_modules web-new/node_modules   # -c: APFS copy-on-write clone
```

Branch prefix is `wn/<slug>`. The component agent commits on its branch only; the coordinator merges
(`git merge --no-ff -m "web-new: merge <slug>" wn/<slug>`), applies the shared changes listed in the
component's the handoff notes, then removes the worktree and deletes the branch.

### Test runner notes

- Playwright workers occasionally die with SIGSEGV. Rerun; only a failure that repeats is real.
- Cells in a multi-column state grid can have fractional widths (for example 258.656px). The reference capture
  snaps the cell origin to whole pixels (`alignShift`); the harness does the same in a layout effect (`Cell` in
  `src/gallery/harness.tsx`) and rounds the recorded `cellWidth` (3 decimals) to the nearest 1/64 px, which is
  Chromium's layout unit. Both were needed for a 0 px diff on fractional cells (`scroll-lock`, `shifted` at 840);
  do not add masks for sub-pixel glyph edges.

## The workflow, per component

1. **Read the contract** and list every prop, part, `data-*` attribute, key, message and rule ID
   (`ICN-01`, `KBD-06`, ...). The contract's rule-coverage table names a test for each rule: those tests
   are your checklist.
2. **Scaffold** `src/components/<slug>/` (layout below). Import other components only through
   `@/components/<slug>` (their `index.ts`) and only those your contract's Dependencies section lists.
3. **Write `<slug>.states.tsx` first.** One state per specimen state, with the specimen's `.lbl` text as
   `label`, exactly. Open the gallery, see them render, then build until they look right.
4. **Implement** to the contract. Tokens and utilities only (see "Styling rules").
5. **Unit tests** (`<slug>.test.tsx`): one `it` per contract test row, named
   `V<n> <RULE-ID> [tag] <behavior>` (CC-47). Roles and accessible names, no `data-testid`.
6. **Visual suite**: create `e2e/components/<slug>.spec.ts` (below), run `npm run test:visual -- <slug>`.
   Fix until every state passes in light and dark at every width. **Open the compare page and look** (see
   "Reading a diff").
7. **`npm run lint && npm run test && npm run build`** all clean.
8. Report (see "Definition of done") and write the handoff notes if you need anything outside your directory.

The visual spec file is ten lines:

```ts
import { visualSuite } from "../support/visual";

visualSuite("button");
```

For behavior a screenshot of the fine-pointer specimen cannot show (coarse pointer, container thresholds,
real Tab order, `:focus-visible`), add a second `test.describe` in the same file using `openState(page, {...})`;
see `e2e/components/kbd.spec.ts`.

## Cross-component calls

- **`suppressTooltipFocus()`** is exported from `@/components/tooltip` (not from `overlay-stack`, which cannot import
  tooltip). Dialog, drawer, popover and menu call it in their `onCloseAutoFocus` (after restoring focus to the trigger)
  so a tooltip on that trigger does not open from the restored focus:

  ```ts
  import { suppressTooltipFocus } from "@/components/tooltip";
  // inside useOverlayLayer / Radix content
  onCloseAutoFocus={(event) => { overlay.onCloseAutoFocus(event); suppressTooltipFocus(); }}
  ```

- **Shared utilities added by the coordinator** (`src/styles.css`, never `tokens.css`): `text-small-strong` (500 12/16),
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
  the handoff notes            only if you need something outside this directory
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
    id: "primary-hover", // kebab-case, unique in the file; part of every file name
    label: "primary, hover", // MUST equal the specimen .lbl text for this state, exactly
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
    mask: ["svg.lucide"], // optional, see "Masking"
    axeDisable: ["color-contrast"], // optional, with a comment saying why
  },
]);
```

- **`label` is the join key to the specimen.** The reference capture finds `article#c-<slug> .state` whose
  direct `.lbl` child text (whitespace-normalized) equals `label`; zero or several matches fail the capture
  with a message. Copy the text from the specimen HTML (`spec/spec-*.html`), do not retype it. Every specimen
  state of your component gets a state (this is the "every state" in the Definition of done).
- **What a state renders is the state's content only.** The harness supplies the stage; you do not draw the
  `.stage`, `.state` box or label. If the specimen wraps the component in a host owned by another component
  (a verdict pill around an icon, a button around a chip), re-draw that host in the states file with
  utilities, as scaffolding, and say so in a comment. Do not import `primitives.css` (`k-*` classes).
  `*.states.tsx` may use off-scale spacing and literal text; nothing else changes about the lint rules.
- **Providers.** The harness wraps every state in the shared providers that exist (`TooltipProvider`,
  `LiveRegionProvider`, `OverlayStack`; `src/lib/app-providers.tsx`). Component-specific providers (for
  example `KbdProvider`) go inside your `render`.
- **Widths** are the stage's border-box width; the container `vp` measures the content box (width minus 32).
  Responsive components list the widths the specimen shows: narrow 360, mid 840, wide 1280.

### Forcing pseudo-states

The specimen forces hover, focus and active with classes, so the reference is already in that state.
Set `interaction` and mark the element to drive with `data-visual-target`:

| `interaction`   | What Playwright does to the `[data-visual-target]` element before the screenshot                 |
| --------------- | ------------------------------------------------------------------------------------------------ |
| `hover`         | `hover()`                                                                                        |
| `focus`         | `focus()` (programmatic: `:focus-visible` usually does not match)                                |
| `focus-visible` | clicks the page body, then presses Tab until the element is focused, so `:focus-visible` matches |
| `active`        | `hover()` then mouse down (released after the screenshot)                                        |

Never fake a state in production code with a class or prop. A state that is only reachable through
behavior (open menu, typed value) is a Vitest or an `openState` case, not a visual state, unless the
specimen shows it.

### `visual: false`

A state with no specimen `.state` cell (an interactive demo, an invisible component) sets `visual: false`. The
reference capture and `visualSuite` skip it and the compare page says so. It stays in the gallery and is opened
from browser cases with `openState`.

### Masking (`mask`) and `axeDisable`

`mask` is a list of CSS selectors whose boxes are painted magenta in **both** images before the diff. Use it
only for pixels that differ by design and say why in a comment. The one sanctioned use so far: the specimen's
UI, verdict and section glyphs are a hand-drawn sprite that the specimen calls "a stand-in" for lucide, so
states show `mask: ["svg.lucide"]` and glyph interiors are excluded while their boxes, spacing and color
context are still compared. The raw unmasked diff is always reported in the metrics (`rawDiffPixels`). Ecosystem
and cache-state glyphs use the same geometry as the sprite and are not masked. `axeDisable` skips named axe
rules for one state (for example `color-contrast` on a disabled control drawn as a plain element, G-17).

## Visual comparison

`expectMatchesSpec` (`e2e/support/visual.ts`) renders the harness state at `/?c=&s=&theme=&w=&density=&pointer=&cw=`,
screenshots the `.state` box (Chromium, device scale factor 1, no animations, no caret) and compares it with
`.visual/reference/<slug>/<stateId>.<theme>.<w>.png` using pixelmatch.

| Constant          | Value  | Meaning                                                |
| ----------------- | ------ | ------------------------------------------------------ |
| `PIXEL_THRESHOLD` | 0.1    | pixelmatch per-pixel color distance                    |
| `MAX_DIFF_RATIO`  | 0.0005 | 0.05 percent of the box (env `KURRA_VISUAL_MAX_RATIO`) |
| `MAX_DIFF_PIXELS` | 25     | absolute cap (env `KURRA_VISUAL_MAX_PIXELS`)           |

Both limits must hold, unless the diff is at most `NOISE_FLOOR_PIXELS` (8, env `KURRA_VISUAL_NOISE_FLOOR`): 1 to 5 level
anti-aliasing on rounded corners is noise, and a small cell makes the ratio cap only a few pixels. They are constants at the
top of `visual.ts` so they can be tightened in one place.

**`knownSpecDefect`** on a `StateDef` (`{ pixels, reason, specSelector? }`, optional `pixelsByTheme` and `pixelsByWidth`)
means the state renders the real component honestly and the specimen is wrong (it contradicts the contract, a rule or
another component). The case passes when the diff is at most the ceiling (a hard cap: set it from the measured diff plus at
most 10 percent, never more), the reason is printed and written to the case json, and the state is listed by
`npm run visual:debt`. `pixelsByCase` gives a ceiling per theme and width. `allowSizeMismatch: true` lets the two boxes have
other sizes: both images are padded to the larger with a marker colour and the extra area counts as differing pixels, still
under the ceiling (use it when the specimen wraps or stacks where the contract says it must not; never crop a state to fake
equal sizes). A comparison in a component's own spec file (a specimen with no `.state` cells) reads its ceilings from the
state's `knownSpecDefect` too (`knownCeiling`, `padToSize` in `e2e/support/visual.ts`). The state cannot also mask anything but glyph interiors (`svg.lucide`): the manifest build and the
harness throw. Do not hide a specimen difference with a mask; mark it. A
per-call `tolerance` exists but a component spec must not loosen it without a written reason in the handoff notes.
The pilots (`icon`, `kbd`) pass with **0** differing pixels outside masks in every state, so anything above a
handful is a real difference, not noise.

Output per run, under `.visual/out/<slug>/`: `<id>.<theme>.<w>.{actual,reference,diff}.png` and `.json`
(counts, masked pixels, raw diff). A size mismatch fails with both sizes: fix layout first.

### Reference capture

`npm run spec:reference` builds the specimen page from a copy of `design-system/build` under `.visual/ds`
(the spec repo is never written to), serves it locally and, per component, theme and width:

- sets the stage width through the specimen's own simulator (`localStorage["kurra-spec"]`), the theme as
  `data-theme` on `<html>` and density as `data-density` on `<body>`, exactly what the page's controls write;
- moves the component's `<article>` to a clean root so the sticky bar and table of contents cannot overlap it;
- hides the `.lbl` text (`visibility`, box kept), snaps the cell to whole pixels, screenshots the `.state`
  element, and records its measured width in the sidecar `.json` (`cellWidth`), which the harness reproduces
  (`cw`), because the specimen's grid gives each cell a width that depends on its siblings.

Captured references are cached and only refreshed when the specimen page is newer, the label changed, or
you pass `--force`. It refuses to run if `src/styles/tokens.css` differs from the spec's `tokens.css`: copy the
spec's file over (it is the source of truth; `.prettierignore` keeps it verbatim).

### Reading a diff (required)

Numbers are not enough. Open `http://127.0.0.1:<port>/compare.html?c=<slug>&s=<stateId>` (reference, actual and
diff side by side for every theme and width, with metrics and a link to the live harness; add `&theme=&w=` to
narrow it), or read the PNGs in `.visual/out/<slug>/`. In your report state what you saw: for a pass, that the
images are the same and where the masks are; for a fail, where the differing pixels are and why.
`/` lists every component and state with links.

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
- Comments short (repo convention); the "why" of a design decision goes in the handoff notes, not in the source.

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
4. `<slug>.states.tsx` has a state for **every** specimen state, labels matching exactly.
5. `npm run test:visual -- <slug>` passes for every state in light **and** dark at the widths the specimen
   shows (narrow 360, mid 840, wide 1280 for responsive components). Report the count of states x themes x
   widths and the differing pixels (and masked pixels) per state.
6. You **looked** at the compare page or PNGs and state what you saw.
7. `npm run lint`, `npm run typecheck`, `npm run test` and `npm run build` are clean.
8. **No file outside `src/components/<slug>/` and `e2e/components/<slug>.spec.ts` changed.** Shared files are off
   limits: `package.json`, `package-lock.json`, `src/styles.css`, `src/styles/tokens.css`, `src/lib/**`,
   `src/hooks/**`, `src/test/**`, `src/gallery/**`, `e2e/support/**`, `scripts/**`, `eslint*`, `vite*`,
   `playwright.config.ts`, and other components. If you need a change there (a hook, a token, a provider export,
   a lint rule, a dependency), write it in `src/components/<slug>/HANDOFFS.md` and carry on with a local
   workaround; the coordinator applies shared changes between waves.
9. Components import each other only through `@/components/<slug>` (the index), only those the contract's
   Dependencies section lists.

## Troubleshooting

- **"No reference for ..."**: run `npm run spec:reference -- <slug>` (or use `npm run test:visual`, which
  captures first).
- **"label ... matched 0 specimen states"**: the label differs from the specimen's `.lbl`. Copy it from
  `spec/spec-*.html`. If it matched several, the specimen has duplicate labels: tell the coordinator.
- **Size mismatch, actual WxH vs reference WxH**: layout differs. Compare the two PNGs; usual causes are a
  line-height (use the type-style utilities, not `text-sm leading-...`), padding written as px, an inline
  element where the specimen has a flex or grid item, or a wrapper you added.
- **Fonts.** The specimen asks Google Fonts for Geist and Geist Mono. The harness and the reference capture
  both use the same `@fontsource/geist` and `@fontsource/geist-mono` files (weights 400/500/600 and 400/500),
  the capture blocks Google, so glyphs are identical and offline runs work. The font _stack_ is still
  `--font-sans` / `--font-mono` from `tokens.css`; production must load the same Geist files (swap-time work).
  A glyph mismatch on every text state means fonts did not load: check the network tab for `/assets/geist-*`.
- **Antialiasing and subpixel text.** Both sides run the same Chromium with `--font-render-hinting=none`,
  `--disable-lcd-text`, `--force-color-profile=srgb`, scale factor 1 and reduced motion (`e2e/support/chromium.ts`).
  Do not change these per component. A handful of pixels along glyph edges with correct layout usually means
  a text run starts at a different fractional x: check that centering and widths are the same as the specimen
  (an inline `width` of `807.984px` where the specimen has a `1fr` track of `808px` did this once; the capture
  now snaps near-integer widths).
- **A cell that is wider or narrower than the specimen's**: the harness uses the measured `cellWidth`; if it
  looks wrong, the reference is stale: `npm run spec:reference -- <slug> --force`.
- **Container queries.** Thresholds measure the content box (CC-58): a 360px stage has a 328px `vp`. Component
  containers (`x-<slug>`) and `vp` are named; an unnamed `@container` silently changes meaning.
- **Coarse pointer.** `pointer: "coarse"` on a state (or a browser case) uses a context with `hasTouch: true`,
  which makes `(pointer: coarse)` and `(hover: none)` match in Chromium. The specimen usually fakes touch with
  a class, so only add a coarse visual state when the specimen shows one.
- **Radii or shadows are square or missing**: the theme import in `src/styles.css` was removed. See
  `DEPENDENCIES.md` note 1; `e2e/tokens.spec.ts` guards it.
- **Vitest.** The floor is Vitest 2 and TypeScript 5.6: no `toHaveBeenCalledExactlyOnceWith`, no newer syntax.
  jsdom has no layout, no `container-type`, no real `ResizeObserver`: use `@/test/resize-observer` and
  `@/test/match-media`, and prove layout in Playwright. `@ts-expect-error` cases must sit inside a function that
  is never called (see `icon.test.tsx`, `typeOnly`).
- **Port already in use** (`Port 5181 is already in use`): another agent or a stale dev server has it. Pick
  another `KURRA_WEBNEW_PORT`, or set `KURRA_WEBNEW_REUSE=1` if it is your own server.
- **Specimen page errors printed during capture** (`(specimen page error) ...`): come from the specimen's own
  scripts on the relocated article; ignore unless a capture fails.

## Template checklist (copy into your report)

```
Component: <slug>            Contract: contracts-kN.md <!-- contract: <slug> -->      Port: <KURRA_WEBNEW_PORT>
[ ] Every prop, part, data attribute, key, message implemented
[ ] Every rule in the rule-coverage table has its named test, passing (list counts)
[ ] Vitest: unit / ARIA / keyboard / axe / CC-45 cases                 N tests
[ ] <slug>.states.tsx: N specimen states, labels copied exactly
[ ] Visual: N states x themes x widths = M cases, all pass             worst diff: X px (masked: Y px)
    per state: id -> differing px, masked px
[ ] I looked at the compare page / PNGs and saw: ...
[ ] npm run lint / typecheck / test / build clean
[ ] Only src/components/<slug>/** and e2e/components/<slug>.spec.ts changed
[ ] the handoff notes written for anything shared or any spec problem
[ ] Spec deviations and decisions where the spec was silent, listed
```
