# web-new dependencies

Every dependency the component plan needs is installed up front (`package.json` plus the committed
`package-lock.json`), so parallel component work never edits either file. If a component genuinely
needs something else, put it in that component's the handoff notes; the coordinator adds it.

Source of the list: the component dependency map (sections 2, 5, 6) and the frontend stack notes.
Installed with plain `npm install` on Node 26.7 / npm 11.19 (the same way `web/` is installed). No `--force`,
no `--legacy-peer-deps`: the install produced **no peer-dependency conflicts and no ERESOLVE**.

## Resolved versions

Ranges are the floors; the lockfile pins what was resolved on 2026-09-29.

### Runtime

| Package                                                          | Range          | Resolved     | Used by                                              |
| ---------------------------------------------------------------- | -------------- | ------------ | ---------------------------------------------------- |
| react, react-dom                                                 | ^19.0.0        | 19.3.0       | everything                                           |
| tailwindcss                                                      | ^4.0.0         | 4.3.3        | token layer (`src/styles.css`)                       |
| tailwind-merge                                                   | ^3.7.0         | 3.7.0        | `cn()` with the extended config (`src/lib/utils.ts`) |
| class-variance-authority, clsx                                   | ^0.7.1, ^2.1.1 | 0.7.1, 2.1.1 | `*.variants.ts`, `cn()`                              |
| tw-animate-css                                                   | ^1.0.0         | 1.4.0        | enter and exit utilities                             |
| lucide-react                                                     | ^1.48.0        | 1.48.0       | `icon` registry only                                 |
| simple-icons                                                     | ^16.32.0       | 16.33.0      | `icon` ecosystem glyphs only                         |
| @radix-ui/react-alert-dialog, -dialog                            | ^1.1.0         | 1.1.23       | confirm-dialog, dialog, drawer, shell drawer         |
| @radix-ui/react-avatar                                           | ^1.1.0         | 1.2.6        | avatar                                               |
| @radix-ui/react-checkbox                                         | ^1.1.0         | 1.3.11       | checkbox                                             |
| @radix-ui/react-collapsible                                      | ^1.1.0         | 1.1.20       | shell                                                |
| @radix-ui/react-dropdown-menu                                    | ^2.1.0         | 2.1.24       | dropdown-menu, split-button                          |
| @radix-ui/react-label                                            | ^2.1.0         | 2.1.15       | field                                                |
| @radix-ui/react-popover                                          | ^1.1.0         | 1.1.23       | anchored-overlay, popover                            |
| @radix-ui/react-portal                                           | ^1.1.0         | 1.1.17       | overlay-stack                                        |
| @radix-ui/react-progress                                         | ^1.1.0         | 1.1.16       | progress-meter                                       |
| @radix-ui/react-radio-group                                      | ^1.2.0         | 1.4.7        | radio, segmented-control, lens-switcher              |
| @radix-ui/react-select                                           | ^2.1.0         | 2.3.7        | select (fine pointer)                                |
| @radix-ui/react-separator                                        | ^1.1.0         | 1.1.15       | menus, toolbar, panel                                |
| @radix-ui/react-slider                                           | ^1.2.0         | 1.4.7        | slider                                               |
| @radix-ui/react-slot                                             | ^1.1.0         | 1.3.3        | `asChild`                                            |
| @radix-ui/react-switch                                           | ^1.1.0         | 1.3.7        | switch                                               |
| @radix-ui/react-tabs                                             | ^1.1.0         | 1.1.21       | tabs (panel variant)                                 |
| @radix-ui/react-toast                                            | ^1.2.0         | 1.2.23       | toast                                                |
| @radix-ui/react-toggle                                           | ^1.1.0         | 1.1.18       | toggle-button                                        |
| @radix-ui/react-tooltip                                          | ^1.1.0         | 1.2.16       | tooltip                                              |
| @radix-ui/react-visually-hidden                                  | ^1.1.0         | 1.2.11       | live-region                                          |
| cmdk                                                             | ^1.1.1         | 1.1.1        | combobox, multi-select, command-palette              |
| react-day-picker                                                 | ^10.0.1        | 10.0.1       | datetime-picker                                      |
| @tanstack/react-virtual                                          | ^3.14.0        | 3.14.13      | list, tree-view, table, log-viewer                   |
| @tanstack/react-table                                            | ^9.2.0         | 9.2.4        | data-grid only                                       |
| shiki, @shikijs/core, @shikijs/engine-javascript, @shikijs/langs | ^4.4.0         | 4.4.3        | code-block (see note 3)                              |
| d3-scale, d3-shape                                               | ^4.0.2, ^3.2.0 | 4.0.2, 3.2.0 | chart-container                                      |

### Development and test

| Package                                                                       | Range                     | Resolved                              | Note                                                                                          |
| ----------------------------------------------------------------------------- | ------------------------- | ------------------------------------- | --------------------------------------------------------------------------------------------- |
| typescript                                                                    | ^5.6.0                    | 5.9.3                                 | Contracts target the 5.6 floor (STACK decision 14): do not use newer-only syntax              |
| vite                                                                          | ^5.4.0                    | 5.4.21                                | Same as `web/`                                                                                |
| vitest                                                                        | ^2.1.0                    | 2.1.9                                 | Floor is Vitest 2: no `toHaveBeenCalledExactlyOnceWith` and similar 3.x matchers              |
| jsdom                                                                         | ^25.0.0                   | 25.0.1                                | No layout; layout goes to Playwright                                                          |
| @vitejs/plugin-react, @tailwindcss/vite, vite-tsconfig-paths                  | ^4.3.0, ^4.0.0, ^5.1.0    | 4.7.0, 4.3.3, 5.1.4                   | Same as `web/`                                                                                |
| eslint, @eslint/js, typescript-eslint                                         | ^9.14.0, ^9.14.0, ^8.13.0 | 9.39.5, 9.39.5, 8.71.0                | Flat config; see note 5                                                                       |
| eslint-plugin-react-hooks, -react-refresh, eslint-config-prettier             | ^5.0.0, ^0.4.0, ^9.1.0    | 5.2.0, 0.4.26, 9.1.2                  | Same as `web/`                                                                                |
| prettier                                                                      | ^3.3.0                    | 3.9.9                                 |                                                                                               |
| @testing-library/react, /jest-dom, /user-event                                | ^16.0.0, ^6.6.0, ^14.6.0  | 16.3.3, 6.9.1, 14.6.7                 |                                                                                               |
| jest-axe, @types/jest-axe, axe-core                                           | ^11.0.0, ^3.5.9, ^4.13.0  | 11.0.0, 3.5.9, 4.13.0                 | Vitest integration via `expect.extend(toHaveNoViolations)` in `src/test/setup.ts`             |
| @playwright/test, @axe-core/playwright                                        | ^1.62.1, ^4.13.0          | 1.63.0, 4.13.0                        | Chromium only (`npx playwright install chromium`)                                             |
| pixelmatch, pngjs, @types/pngjs                                               | ^7.1.0, ^7.0.0, ^6.0.5    | 7.2.0, 7.0.0, 6.0.5                   | Visual diff                                                                                   |
| tsx                                                                           | ^4.19.0                   | 4.23.15                               | Runs `scripts/*.ts`                                                                           |
| @fontsource/geist, @fontsource/geist-mono                                     | ^5.3.0                    | 5.3.0                                 | The pinned font files used by the harness AND the reference capture (see CONTRIBUTING, fonts) |
| @types/d3-scale, @types/d3-shape, @types/node, @types/react, @types/react-dom |                           | 4.0.9, 3.2.0, 22.20.4, 19.3.0, 19.3.0 |                                                                                               |

`src/test/deps.smoke.test.ts` imports every runtime dependency and exercises the entry point the
contracts rely on (`Command`, `DayPicker`, `useVirtualizer`, `createCssVariablesTheme`, `scaleLinear`,
`line`, all 21 Radix packages). A broken upgrade fails there first.

## Peer-dependency conflicts and warnings

None at install. `npm ls --all` reports no invalid, missing or unmet peers. What `npm install` did print:

- Deprecation notices only: `whatwg-encoding@3.1.1` (from jsdom 25), `tsconfck@3.1.6` (from vite-tsconfig-paths),
  and `eslint@9.39.5` "no longer supported" (ESLint 9 is end of line; `web/` is on the same major).
  Resolution: none needed now. Move web-new to ESLint 10 together with `web/` at swap time.
- `npm install-scripts` notice for the two `esbuild` postinstalls: informational.
- `npm audit`: **0 vulnerabilities in production dependencies**. 5 in dev tooling, all from the Vite 5 / esbuild
  dev server and `@vitest/mocker` (dev-server request exposure, path traversal in a mock redirect). Same exposure
  as `web/` (Vite 5, Vitest 2). Fixing needs Vite 8 / Vitest 5, which breaks the version floor STACK decision 14
  fixes. The dev server binds `127.0.0.1` only (`vite.config.ts`), which removes the practical exposure.

## What in the dependency map turned out wrong or needed a decision

1. **the Tailwind token map section 15's "working entry file" is not working.** It drops
   `@import "tailwindcss/theme.css" layer(theme)` (section 1 has it). Without it Tailwind emits the
   `@theme inline` variables **unlayered**, after `tokens.css`; the self-referencing
   `--radius-panel: var(--radius-panel)` wins and every radius and shadow computes to nothing (measured:
   `border-radius: 0`, `--radius-control` empty). `src/styles.css` keeps the import, and `e2e/tokens.spec.ts`
   asserts the computed values so it cannot regress. Not a package problem, but it is the one spec statement
   ("verified") that was false.
2. **Contract `kbd` section 5.1 lists `not-hover:hidden`.** In Tailwind 4.3.3 that compiles to
   `.not-hover\:hidden:not(:hover)` plus `@media not (hover: hover)`, so the chip would be hidden until the
   pointer is over it. `kbd.variants.ts` uses `[@media(hover:none)]:hidden` with `pointer-coarse:hidden`.
3. **Shiki.** The map names `@shikijs/{core, engine-javascript, langs}`; `createCssVariablesTheme` is
   imported from `shiki/core`, so the `shiki` meta package is installed too (it depends on the same 4.4.3
   packages, so nothing is duplicated). `code-block` should import from `shiki/core`, `@shikijs/engine-javascript`
   and `@shikijs/langs/<lang>` only, never the full bundle.
4. **`@testing-library/jest-dom` is 6.9.1, not the map's 7.0.1** (kept at `web/`'s major). No contract needs 7.
5. **ESLint stays on 9** (map lists 10.11.0) to match `web/` and `eslint-plugin-react-hooks` 5.
6. **`vitest-axe` was not used** (map: unmaintained since January 2025); `jest-axe` 11 works with Vitest 2 through
   `expect.extend`.
7. **`react-day-picker` 10 is slow to import in jsdom** (about 4 s, it pulls date-fns locales). The datetime-picker
   agent should import the locale it needs explicitly and mock nothing else.
8. Not installed, listed in the map's tooling table: `eslint-plugin-tailwindcss`, `eslint-plugin-jsx-a11y`,
   `stylelint`, `stylelint-declaration-strict-value`, `prettier-plugin-tailwindcss`. The kurra ESLint plugin
   (`eslint-rules/`) covers the class-string rules without them; CSS-file linting (`stylelint`) is deferred
   (CONTRIBUTING lists what is skipped). Adding them later is a coordinator change to `package.json`.

## App layer additions

`@tanstack/react-router` (^1.90.0), `@tanstack/react-query` (^5.60.0) and dev `@tanstack/router-plugin` (^1.90.0): the same
ranges as `web/package.json`, needed by `src/app`. Nothing else was added. `scripts/gen-routes.mjs` imports
`@tanstack/router-generator`, a transitive dependency of the router plugin, to generate `routeTree.gen.ts` for typecheck and lint.

## i18n additions

Lingui **5.9.x** (not 6): `@lingui/vite-plugin` 6 requires Vite 6+, and web-new is on Vite 5. Runtime `@lingui/core` and
`@lingui/react`; dev `@lingui/cli`, `@lingui/vite-plugin`, `@lingui/babel-plugin-lingui-macro`, `@lingui/format-po` and
`eslint-plugin-lingui`. Moving to Vite 6 later allows Lingui 6. Adding the lockfile entries also deduplicated a few
transitive packages. See `src/lib/i18n/README.md`.
