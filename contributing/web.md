# Frontend coding standard

This is the authoritative definition of "what good looks like" for
`web/` — kurra's admin console (React 19 + TypeScript + TanStack Router/
Query + Tailwind v4 + Radix/shadcn). If a PR touches `web/`, it should
read as if it were written by someone who already knew every rule below.

This is not a style-preference document. Every rule here either exists
to keep `web/` consistent with itself (so the next change is a five-
minute diff to review, not an archaeology exercise) or to prevent a
specific class of bug this stack makes easy to introduce. Where the
codebase already does something consistently, that's the rule — this
file just makes it explicit and non-negotiable. Where it's silent,
apply engineering judgment against the intent stated here, don't invent
a new pattern from a blog post.

This file is only about how the TypeScript/CSS is written and
organized — not product/UX intent or the API this console talks to.
(A number of design docs get cited by path in comments across `web/` —
the functional design, `docs/design/...`, and similar. Several of those
paths don't resolve to a real file anywhere in this repo. Treat any such
citation, in this doc or in code, as unverified until you've actually
opened the file — see [Comments](#comments) below.)

## Non-negotiables

These are the ones worth calling out before anything else, because
violating them either breaks in production in a way tests won't catch,
or defeats the purpose of the tooling already in place:

- **Never bypass `api.ts`** with a raw `fetch` in a screen or component.
  Session-cookie auth, the CSRF header, 401→sign-in redirect, and error
  unwrapping all live in one place (`lib/api.ts`) for a reason — see its
  file-level comment. A second `fetch` call is a second place for that
  contract to silently rot.
- **Never derive a functional color from `--border`, `--text-muted`, or
  any token marked "decorative only"** in `styles.css`. Those tokens are
  documented as failing AA on purpose. If you need a functional edge or
  label color, use `--border-strong` / `--text`, or add a new token with
  its contrast ratio recorded — don't repurpose an existing one.
- **Never commit `src/routeTree.gen.ts` or `.api-schema.gen.ts` edits by
  hand.** Both are generated (TanStack Router's plugin, and `npm run
  generate:api-schema`). A hand-edit gets silently clobbered by the next
  `npm run dev`/`build` and the diff review is wasted.
- **A destructive action names its target in its own confirmation
  copy.** `ConfirmDeleteDialog` takes `description` as a prop, not a
  template — every call site interpolates the specific hostname/name/id
  being removed. "Are you sure?" is never acceptable copy here.

## Project structure

```
web/src/
  routes/       TanStack Router file-based routes — thin, no logic
  screens/      one file per screen, the actual page implementation
  components/   shared, screen-agnostic composition (page-header, dialogs, ...)
  components/ui/  shadcn-style primitives wrapping Radix (button, dialog, table, ...)
  lib/           api client, auth context, types, query hooks, utils
  lib/queries/   one file per API resource: useX/useCreateX/useDeleteX hooks
  __tests__/     screen/behavior tests (vitest + Testing Library)
  test/          shared test setup/helpers (render.tsx, setup.ts)
```

Rules that keep this shape from eroding:

- **A route file (`routes/*.tsx`) contains only `createFileRoute(...)`
  — a path, a `beforeLoad` guard if the route needs one, and
  `component:` pointing at a screen.** No fetching, no JSX beyond
  `Outlet` for a layout route. The screen is the unit that owns
  behavior and the unit that gets tested; the route is just router
  wiring. See `routes/_authenticated.upstreams.tsx` for the
  layout-route shape and `routes/_authenticated.upstreams.index.tsx`
  for a leaf.
- **One screen per file in `screens/`, named for the route it backs**,
  not for a UI pattern (`upstreams.tsx`, not `resource-list.tsx`). A
  screen that grows a genuinely reusable sub-part promotes that part to
  `components/`, named for what it is, not what it's currently used
  for.
- **Exception: a screen still too large to read after every reusable/
  row-level part has been promoted to `components/`** — in practice,
  one that's still pushing past ~800 lines because it's several
  genuinely distinct large views living under one route, not because
  nobody bothered to extract anything — **may become a directory**,
  `screens/<name>/`, instead of a single file. `index.tsx` is the
  screen itself: it owns every hook/query and the top-level "which view
  am I showing" decision, and it's what `@/screens/<name>` resolves to
  — nothing outside the directory imports a sibling file directly.
  Siblings are one per independent, mutually-exclusive sub-view or
  panel, named for what they render, not `part1.tsx`/`section-a.tsx`.
  `index.tsx` passing data down to a sibling here is not the screen-to-
  screen prop drilling banned under React components below — it's the
  same shape as passing props to any other private helper component,
  just relocated to its own file because of size. This is the
  exception, not the default: don't reach for a directory pre-
  emptively, and don't use it to avoid the harder call of actually
  simplifying a screen. `screens/package-detail/` (a different card
  layout per ecosystem shape — `oci-section.tsx`, `multi-file-
  section.tsx`, `generic-section.tsx` — plus `governance-panel.tsx`/
  `reputation-panel.tsx`) and `screens/org/` (`rbac-panel.tsx`,
  `sso-panel.tsx` — two unrelated enterprise features sharing one
  settings page) are the two precedents; match their shape rather than
  inventing a new one.
- **A component earns a place in `components/` only when a second
  screen needs it, or when factoring it out makes one screen legible.**
  Don't pre-abstract a one-off `<div>` cluster into `components/` on
  the theory it might be reused — that's how a components folder ends
  up with fifteen near-duplicate variants nobody trusts.
- **`components/ui/` is for wrapping a Radix primitive or a truly
  generic style primitive** (button, badge, skeleton, table chrome).
  If a component in there starts acquiring kurra-domain knowledge
  (tenant IDs, permission checks, API calls), it belongs in
  `components/`, not `components/ui/`.
- **File names are kebab-case; the exported symbol is PascalCase for
  components, camelCase for hooks/functions** (`confirm-delete-dialog.tsx`
  exports `ConfirmDeleteDialog`; `queries/tokens.ts` exports `useTokens`).
  One primary export per file, named — no default exports for
  components or hooks. (Route files are the one exception: TanStack
  Router's convention is a named `Route` export, not the component
  itself.)

## TypeScript

`tsconfig.json` already has `strict`, `noUnusedLocals`,
`noUnusedParameters`, `noFallthroughCasesInSwitch`,
`noUncheckedIndexedAccess`, and `verbatimModuleSyntax` on. Write code
that would pass those with those flags turned *tighter*, not code that
merely survives them:

- **No `any`.** If a shape is genuinely unknown (a JSON blob from an
  untyped upstream, a catch clause), it's `unknown`, narrowed before
  use. `eslint.config.js` doesn't currently ban `any` at lint time —
  don't treat that as license; treat it as a gap, and don't rely on it.
- **Reach for `unknown` + a type guard before reaching for a type
  assertion (`as`).** An assertion is a promise to the compiler you
  personally verified; every one should be able to defend itself in
  review. `as const` for literal narrowing is fine and encouraged
  (`tokensKey`'s `as const` tuple return is the pattern).
- **Import `type` explicitly for type-only imports**
  (`import type { ReactNode } from "react"`), matching the existing
  code. `verbatimModuleSyntax` will refuse to compile the sloppy
  version anyway, but be deliberate about it rather than letting the
  compiler nag you into it.
- **Domain and API shapes live in `lib/types.ts`, not inlined in a
  screen.** If two screens independently define what a `Token` looks
  like, that's a bug waiting for the two definitions to drift.
  Generated OpenAPI types (`api-schema.gen.ts`) are the source of truth
  for wire shapes where they exist; hand-written types in `types.ts`
  should mirror the Go handler's actual response, not what seems
  convenient client-side.
- **A function's parameter and return types are explicit at any public
  boundary** (an exported function, a hook's return, a component's
  props) even where TS could infer them — inference is fine for local
  variables and callbacks. The reader of `useCreateToken`'s call site
  shouldn't have to open `queries/tokens.ts` to know what shape
  `mutate()` expects.
- **`noUncheckedIndexedAccess` means array/record indexing gives you
  `T | undefined`. Handle that at the access site** (optional chaining,
  a guard, a documented non-null assertion with the reason inline) —
  don't silence it with a blanket `!` out of impatience.

## Language rules — Google TypeScript Style Guide baseline

For anything at the language level this document doesn't already cover
more specifically, defer to
[Google's TypeScript Style Guide](https://google.github.io/styleguide/tsguide.html).
It's a well-reasoned, widely-known baseline — no need to relitigate it
file by file. The rules below are the parts of it worth calling out
explicitly, either because they're easy to get wrong in this codebase's
idioms or because we deliberately deviate from them.

**Formatting is Prettier's job, not this guide's.** Google's style guide
doubles as a formatting spec (quote style, indentation, brace
placement); ours doesn't need to, because `npm run format` already
settles all of that. Where Prettier's default disagrees with Google's
own formatting preference, Prettier wins — never hand-edit
Prettier-formatted code to match a Google example. Two concrete places
this shows up, so nobody "fixes" them the other way:

- **Double-quoted strings, not single.** Google's guide prefers `'`;
  Prettier's default (which this repo uses unmodified) is `"`. Every
  existing file already does this — keep it that way.
- **kebab-case filenames, not `snake_case`.** Established under
  [Project structure](#project-structure) above; Google's own convention
  is one of several the guide itself says projects may reasonably
  override.

Everything else below is adopted as-is:

**Variables & control flow**
- `const` by default; `let` only when a binding is genuinely
  reassigned. Never `var`. One declaration per statement — no
  `let a, b;`.
- `===`/`!==` always. The one sanctioned exception is `== null`, which
  deliberately catches both `null` and `undefined` in a single check.
- Every `if`/`for`/`while` uses a braced block — the only elision
  allowed is a one-line guard clause (`if (!name) return;`). Never
  assign inside a condition (`if (x = y)`); if it's ever unavoidable,
  wrap it in its own parens so it reads as intentional.
- `for...of`, not a manually-indexed `for`, when the index itself isn't
  needed. Never `for...in` over an array — it yields indices as
  strings and walks inherited properties. `for...in` is only for a
  genuine dict-style object, and even then prefer
  `Object.keys/values/entries()`.
- Template literals for anything beyond trivial string concatenation —
  not a chain of `+`.
- No `Array()`/`new Array()`/`Object()` constructors — literal syntax
  (`[]`, `{}`) only.
- Prefer object destructuring over array destructuring when a function
  needs to return more than one value, so each part gets a name at the
  call site. The query-key tuples in `lib/queries/*.ts`
  (`tokensKey(tenantID) => ["tokens", tenantID] as const`) are the one
  standing exception — that shape is TanStack Query's own convention
  for a cache key, not a multi-return value, and stays an array.

**Types**
- Interfaces for object shapes, `type` for unions and aliases — exactly
  the split `lib/types.ts` already uses (`interface Me { ... }` next to
  `type Role = "admin" | ... `). Keep following it: an interface gives
  you a named, extendable shape; `type` is for the cases an interface
  can't express.
- A `type` alias must never itself bake in `| null`/`| undefined`.
  Model absence with an optional field/param (`?`) at the one place it
  actually arises, not threaded through a union that follows the alias
  everywhere it's used. Handle `null`/`undefined` close to where it
  originates, not five layers downstream.
- Simple array types are `T[]` (or `readonly T[]`), not `Array<T>` —
  reach for the longer form only once `T` is itself a non-trivial
  expression that reads better parenthesized.
- Never `String`/`Number`/`Boolean` (capitalized) as a type, and never
  invoke them with `new` — always lowercase `string`/`number`/`boolean`.
  A `new Boolean(false)` is truthy; the wrapper types exist to be a
  footgun, not a type.
- Reach for TypeScript's mapped/conditional type machinery (`Pick`,
  `Omit`, template-literal types, conditional types) only for a real,
  clear payoff. A duplicated field across two interfaces is cheaper to
  read than a derived type the next person has to mentally evaluate —
  and IDE find-references/rename tends to work worse across a mapped
  type.
- Never `@ts-ignore`, `@ts-expect-error`, or `@ts-nocheck` in app code —
  fix the type instead. (`routeTree.gen.ts`'s `@ts-nocheck` is TanStack
  Router's own generated header on a file we never hand-edit — not
  precedent for anything we write.)

**Assertions**
- A type assertion (`as X`) is a promise to the compiler, not a
  request — prefer a real runtime check or type guard over asserting
  whenever one is possible. Where an assertion is genuinely the only
  option, comment why it's safe at that call site.
- Always `as X` — never the `<X>value` angle-bracket form.
- Type an object literal with an annotation (`const x: Foo = {...}`),
  not an assertion (`{...} as Foo`). An annotation catches a field
  that stops matching `Foo` after a refactor; an assertion silently
  hides the mismatch.

**Functions**
- A named, non-component helper is a function declaration
  (`export function formatBytes(n: number): string`, matching
  `lib/utils.ts`) — not `const formatBytes = (n: number) => ...`. Arrow
  functions are for callbacks, inline handlers, and anything that needs
  to close over the surrounding scope.
- Use a rest parameter over reading `arguments`; never name anything
  `arguments`.

**Exceptions**
- Only ever throw (or reject a Promise with) an `Error` or `Error`
  subclass — never a bare string or plain object. `APIError extends
  Error` (`lib/api.ts`) is the model for a custom one: it still calls
  `super(message)` so `.message`/`.stack` work, and adds the extra
  fields the domain needs on top.
- A `catch` binding is `unknown`, narrowed before use
  (`catch (err) { if (err instanceof APIError) ... }`) — never assume
  the caught value is an `Error` without checking first.
- An empty `catch` block needs a comment saying why swallowing the
  error is correct there; it almost never is. Never use an empty catch
  to make a test assertion pass — assert the throw directly instead.

**Naming** (reinforcing what the codebase already does — keep it that
way): `PascalCase` for components, types, interfaces, and enums;
`camelCase` for variables, functions, hooks, and properties;
`CONSTANT_CASE` for a true module-level constant that's never
reassigned (`ROLES`, `ROLE_LABELS`, `CSRF_HEADER`, `SIGN_IN_PATH` in
`lib/api.ts`/`lib/types.ts` are the existing examples — match that
bar, don't `CONSTANT_CASE` something that's just a `let` in disguise).
No `opt_`-style prefixes, no Hungarian-style type-in-name suffixes, no
leading/trailing underscores to signal "private" — module scope (not
exporting a symbol) is how something stays private in this codebase.
Don't abbreviate by deleting letters (`config`, not `cfg`) — a short
name earned by narrow scope (a loop index, a one-line callback param)
is fine; a shortened word for a binding that lives more than a few
lines is not.

## React components

- **Function components, named exports, no `React.FC`.** Props are an
  inline destructured type for simple components
  (`ConfirmDeleteDialog`'s `{ trigger, title, ... }: { ... }`) or a
  named `interface Props`/`XProps` once the shape is reused or exceeds
  ~5 fields. Either way, the prop type is explicit — never inferred
  from a default value alone.
- **A screen owns its own data.** It calls `useAuth()` and the query
  hooks it needs directly; it does not receive tenant IDs or fetched
  data as props from a parent that fetched on its behalf. This repo
  deliberately has no screen-to-screen prop drilling — see how every
  screen independently calls `useAuth()` (`test/render.tsx`'s doc
  comment on `renderWithProviders` calls this out explicitly). Keep it
  that way; it's what makes screens independently testable and
  independently linkable.
- **Split a component when it's doing two jobs, not when it crosses a
  line count.** A screen mixing "decide what to render" with "how a
  single row renders" is the usual signal — pull the row into its own
  named component once it has any nontrivial logic of its own
  (`add-upstream.tsx`'s inline validation staying inline is fine
  because there's exactly one form; a table row with its own menu,
  dialogs, and mutations is not).
- **Conditional rendering is boolean-guarded JSX
  (`{cond && <X/>}`)**, matching every existing screen
  (`upstreams.tsx`'s loading/empty/populated three-way split). Reserve
  early `return null` for a genuine "this screen has nothing to show
  yet" guard, not as a general control-flow habit.
- **Don't reach for `useMemo`/`useCallback` by default.** Nothing in
  this codebase memoizes today, and React 19's compiler-friendly
  patterns plus this app's data sizes (admin console lists, not a
  canvas/game loop) don't need it. Add memoization only against a
  measured problem (a profiler flame graph, a reported jank), with a
  comment naming what was measured — not speculatively.
- **Side effects (`useEffect`) are a last resort**, not a default way
  to react to prop/state changes. Query hooks handle data fetching;
  event handlers handle user action. If you're reaching for `useEffect`
  to "sync" two pieces of state, the fix is usually to derive one from
  the other during render instead.

## Data fetching — TanStack Query

Every server-state read or write goes through `lib/queries/*.ts`, one
file per API resource, following the shape already established in that
directory (see `queries/tokens.ts`):

- **A query key factory function, exported**, named `<resource>Key`,
  returning an `as const` tuple whose first element is the resource
  name and whose remaining elements are exactly the parameters that
  scope it (usually `tenantID`). Every hook for that resource — the
  `useQuery` and every mutation's `invalidateQueries` — uses the same
  factory. Never hand-roll a query key inline; a typo'd key is a cache
  bug that only shows up as "the UI didn't update after I saved."
- **One `useX` hook per read, one `useCreateX`/`useUpdateX`/`useDeleteX`
  (or action-named, e.g. `useRevokeToken`) hook per write.** A mutation
  hook's `onSuccess` invalidates the query key(s) its write affects —
  that's the entire cache-invalidation strategy in this app; don't add
  manual `setQueryData` cache surgery unless invalidation genuinely
  can't express it, and say why in a comment when you do.
- **Loading state is `query.isLoading`, rendered as a `<Skeleton/>`
  matching the shape of the loaded content**, not a spinner or a blank
  screen. Empty state is a distinct, explicit branch
  (`<EmptyState/>`) with a real CTA — "no rows" and "still loading" are
  different states and must look different.
- **A mutation's error path surfaces the server's actual message.**
  `APIError` carries the backend's `code`/`message`/`details` —
  catch it, show `err.message` (or map `details` to field-level errors
  for a form), don't swallow it into a generic "something went wrong."
  See `add-upstream.tsx`'s `onError` handling.
- **Screens don't call `fetch` or `api.*` directly.** If a screen needs
  data a query hook doesn't yet expose, add the hook to the resource's
  file in `lib/queries/` — don't inline the call "just this once."

## Routing — TanStack Router

- Auth-gated routes live under the `_authenticated.` prefix and get
  their guard from `_authenticated.tsx`'s `beforeLoad`, not
  reimplemented per-route.
- A route segment that has both an index and children uses the
  `parent.tsx` (layout, renders `Outlet`) + `parent.index.tsx` (the
  actual leaf) split — see `_authenticated.upstreams.tsx` /
  `_authenticated.upstreams.index.tsx`. Skipping the split and putting
  the list view straight into the parent route silently breaks the
  child route's rendering; this has already happened once, hence the
  comment in that file — don't repeat it.
- Navigate with `<Link to="...">` / `useNavigate()`, never
  `window.location` for in-app navigation. The one sanctioned exception
  is `api.ts`'s 401 handler, which deliberately does a full reload
  because client-side auth state is stale either way — that's
  documented inline; don't cite it as precedent elsewhere.

## Styling — Tailwind v4 + design tokens

- **Every color used in `web/` is a token from `styles.css`**
  (`bg-surface`, `text-text-muted`, `border-border-strong`, `bg-accent`,
  ...), never a raw hex/rgb value or an arbitrary Tailwind color class
  (`text-gray-500`, `bg-blue-600`). The token layer is what makes dark
  mode and the AA-contrast guarantees in `styles.css`'s header comment
  hold — a hardcoded color silently opts that element out of both.
- **Adding a new token means adding it in three places and recording
  why**: the light value under `:root`, the dark value under both dark
  blocks (`[data-theme="dark"]` and the `prefers-color-scheme` block —
  see the file for why both exist), and the Tailwind alias under
  `@theme inline`. Note its contrast ratio in a comment the way every
  existing token does if it's meant to carry text or a functional
  border; mark it decorative-only if it isn't.
- **Component variants are `cva`, not conditional string
  concatenation**, matching `components/ui/button.tsx`. A new visual
  variant on an existing primitive is a new entry in its `cva` map, not
  a one-off `className` override at the call site.
- **`cn(...)` (clsx + tailwind-merge) is the only way to merge
  classNames conditionally.** Template-literal class strings with
  embedded ternaries are harder to read and don't dedupe conflicting
  Tailwind classes the way `cn` does.
- **Reuse a shadcn/Radix primitive from `components/ui/` before
  reaching for a raw HTML element it already wraps.** A hand-rolled
  `<div role="dialog">` reimplements focus trapping, escape-to-close,
  and ARIA wiring that `ui/dialog.tsx` already gives you for free —
  and gets it wrong in some corner the primitive already handles.
- **No inline `style={{ ... }}` for anything Tailwind/tokens can
  express.** The only sanctioned exception is a genuinely dynamic value
  computed at runtime (a measured width, a chart's data-driven color)
  that has no token equivalent — comment why.

## Accessibility

Non-optional, not a nice-to-have:

- Every interactive element is reachable and operable by keyboard; if
  you're wrapping a Radix primitive this is close to automatic, but a
  hand-rolled clickable `<div>` needs `role`, `tabIndex`, and a
  keydown handler, or — better — should just be a `<button>`.
  `focus-visible` styling is global (`styles.css`'s `@layer base`) —
  don't override it away for a "cleaner" look.
  - `min-h-11` / `h-9` on interactive controls is a deliberate 44px
  minimum hit target (see `button.tsx`'s comment on its `size` variants)
  — don't shrink a touch target to save visual space.
- An icon-only control has an accessible name (`sr-only` text or
  `aria-label`), matching `upstreams.tsx`'s
  `<span className="sr-only">Actions</span>` pattern for its actions
  column header.
- Color is never the only signal. A status badge pairs color with a
  text label; don't add a red/green dot with no accompanying word.

## Comments

Match the density and register already in this codebase — it runs
noticeably leaner on "what" and heavier on "why" than most React
projects, and that's deliberate:

- **Comment the non-obvious decision, not the code.** `// loading
  state` above an `isLoading` check is noise; a comment explaining
  *why* a route is split into two files, why a token is decorative-
  only, or why a redirect uses `window.location` instead of the
  router, is the kind that earns its place. Every example cited in
  this document is a real comment already in the codebase — that's the
  bar.
- **Link to the design doc, don't restate it — but only if the doc
  actually exists.** When a UI choice follows from a written design
  decision, cite the file and section (`§4`, `§3.3`) rather than
  re-deriving the rationale inline. Before adding a citation like that,
  open the file and confirm it's really there at that path — don't
  copy a `docs/design/...`-shaped comment from elsewhere in the
  codebase on faith. A real chunk of this codebase already cites paths
  (the functional design, several files under `docs/design/`) that
  don't resolve to anything in the repo — that's legacy tech debt, not
  a pattern to extend. A dangling citation is worse than none: it reads
  as "this is documented elsewhere" and sends the next person on a
  search for a file that was never checked in. If the rationale isn't
  written down anywhere real, either add it to an actual, currently
  checked-in doc and cite that, or state the reasoning inline — don't
  cite a doc you haven't opened and confirmed exists at that path.
- **A deliberate deviation from an existing pattern gets a comment
  saying so**, so the next reader doesn't "fix" it back and reintroduce
  whatever it was working around.

## Testing

- **Test the screen, not the implementation.** Tests live in
  `__tests__/`, render through `renderWithProviders`
  (`test/render.tsx` — supplies `QueryClientProvider` + `AuthProvider`
  the way the real route tree does), and assert on what's on screen via
  Testing Library queries (`getByText`, `getByRole`) — not on internal
  state or hook return values.
- **Mock at the network boundary (`vi.stubGlobal("fetch", ...)`), not
  above it.** Don't mock `lib/api.ts` or a query hook directly — that
  tests that your mock does what you told it to, not that the screen
  handles a real API response/error shape correctly. `afterEach(() =>
  vi.unstubAllGlobals())` is mandatory whenever a test stubs `fetch`,
  to avoid leaking a mock into the next test.
- **Every screen gets at least three cases**: loading/empty state,
  the populated/happy path, and one realistic failure (a 4xx `APIError`
  response) — matching `upstreams.test.tsx`'s empty + populated pair as
  the floor, not the ceiling. A screen with a mutation (create/delete)
  additionally tests that the mutation's error surfaces to the user.
- **`mockMe` in `test/render.tsx` gets exactly the permissions a test
  needs, not the full catalog** — see its comment. Grant the specific
  permission a test exercises rather than defaulting every test fixture
  to god-mode; a test that only passes because the fixture is
  over-privileged hides a real permission-check bug.
- Anything with real conditional logic (a validation rule, a derived
  boolean, a formatting function like `formatBytes`) gets a unit test
  next to the same kind of case `search-query.test.ts` covers for
  `lib/search-query.ts` — don't rely on a screen-level test to
  incidentally exercise a pure function's edge cases.
- End-to-end flows that cross multiple screens (sign-in → dashboard,
  a full create-then-see-it-in-the-list loop) belong in `e2e/`
  (Playwright), not simulated across multiple `renderWithProviders`
  tests.

## Tooling

- `npm run lint` (ESLint + `tsc` typecheck) and `npm run format`
  (Prettier, default config — no project overrides, don't add
  bikeshedding rules to `eslint.config.js` without a concrete recurring
  problem to justify each one) must both be clean before a PR.
  `npm test` (Vitest) must pass. None of these are optional gates a
  reviewer waives — see `make ci` at the repo root, which runs the Go
  equivalents; hold `web/` to the same bar.
- `npm run generate:api-schema` regenerates `api-schema.gen.ts` from
  the Go handlers' OpenAPI spec. Run it (and commit the result) when a
  handler's request/response shape changes — don't hand-edit the
  generated file to work around a stale schema.
- If you add a dependency, it earns its place the way the existing ones
  do: Radix for an accessible primitive, TanStack Query/Router for
  server-state/routing, `cva`/`clsx`/`tailwind-merge` for styling. A
  new dependency solving a problem one of those four already solves is
  a hard sell — bring the tradeoff to review before adding it, not
  after.

## Anti-patterns — a quick "don't" reference

- Don't `fetch` from a screen or component — go through `lib/api.ts`
  and a `lib/queries/*.ts` hook.
- Don't hardcode a color, spacing value, or radius that a token or
  Tailwind scale already expresses.
- Don't add a default export for a component or hook.
- Don't pass fetched data down as props between screens — each screen
  fetches what it needs.
- Don't `useEffect` to sync derived state — derive it during render.
- Don't mock `lib/api.ts` or a query hook in a test — stub `fetch`.
- Don't hand-edit `routeTree.gen.ts` or `api-schema.gen.ts`.
- Don't write a bare "Are you sure?" confirmation — name the target.
- Don't reach for `any`, `@ts-ignore`/`@ts-expect-error`, or `==`/`!=`
  — `unknown` + a narrowing check, a real type fix, and `===` are never
  more than one step further away.
- Don't throw or reject with anything but an `Error`/`Error` subclass.
- Don't add a comment that restates the line below it; do add one that
  explains why it's there instead of the obvious alternative.
