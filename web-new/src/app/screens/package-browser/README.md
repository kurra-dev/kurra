# Search page (`/packages`)

The package browser: results list on the left, package detail on the right, one route. Route:
`routes/_authenticated.packages.index.tsx` (same `validateSearch` as `/dashboard/packages`: `ecosystem`, `name`,
`version`, `path`, `q`). `PackageBrowser` takes plain props so it tests without a router.

## URL semantics

- `q` is the committed search text. The section `QueryInput` (a search box whose `key:value` filters are chips) commits on Enter, on Clear and on a chip's x, and pushes `q`.
- Picking a row pushes `ecosystem` + `name` and drops `version` and `path` (keeps `q`), so Back returns to the same
  results.
- `onVersionChange(version, path)` navigates with `replace: true`: switching versions is not a Back step.
- The search text is the single source of truth for the ecosystem pills. Active pills are derived from the positive
  `ecosystem:`/`type:` qualifiers in the text (`selectedEcosystems`); a pill click rewrites the text
  (`toggleEcosystemQualifier`) and commits it to `q`, so the request, the field, the pills and the URL always agree
  (Back restores all four). There is no separate pill state that can override a typed qualifier.
  - Not selected: appends `ecosystem:<id>`. The parser ORs repeated qualifiers (`ecosystem:npm ecosystem:pypi` is
    `npm,pypi` on the wire), so a second pill appends a second qualifier rather than replacing the first.
  - Selected: removes that id from every qualifier naming it (dropping one that becomes empty, trimming a comma
    list such as `ecosystem:npm,go`). Free text, other qualifiers and `-ecosystem:` are left exactly as typed.
  - `-ecosystem:x` is an exclusion, not a selection: it never lights a pill, and clicking the pill appends
    `ecosystem:x` next to it (the text then says both, and the results match the text).
  - A click applies to what is in the field now, committed or not. A deep link with `ecosystem`+`name` and no `q`
    seeds the text with `ecosystem:<id>` until the first edit (the old pill seeding).

## States (`browserMode`)

| Mode         | When                              | Shows                                                                                   |
| ------------ | --------------------------------- | --------------------------------------------------------------------------------------- |
| `unselected` | no query text, no pick            | landing (below), or the cold-start checklist (`first-run-empty`) when nothing is cached |
| `results`    | any query text (pills write text) | Ecosystem filter, count, list, "Load more"                                              |
| `selected`   | `ecosystem` and `name` set        | list (left, `--master-w`) + `PackageDetailPane` (right)                                 |

Landing layout: with cached packages and nothing searched, the search field, the ecosystem pills (centered, wrapped
rows centered too) and the prompt form one group, vertically centered in the page. It is the same `<header>` and
field element as in results, only restyled, so committing a search keeps the field's focus; in results the field sits
at the top with a bottom border. In results the twelve pills collapse into one `EcosystemFilterSelect` (a
toolbar-filter `MultiSelect`, applies when its popup closes, with a count badge of the active ecosystems); it
still rewrites the text through `toggleEcosystemQualifier`, so the text stays the only source of truth. With nothing cached the field stays at the
top and the cold-start checklist fills the page (no pills).

In the split view the browser is bound to the viewport (from a 1100px viewport), so the list and the detail scroll
on their own and "Load more" is the last item of the list, always in reach. It was once unbounded: the page grew with
the list and the button sat below the fold, reachable only by scrolling the whole page.

Below a 960px container the split stacks as list-then-detail: a selection replaces the list and a "Back to results"
button appears. Layout keys off the page's own container (`@cq-lg/x-package-browser`), not the viewport.

Data: `GET /tenants/{id}/artifacts` (cursor, `limit`), plus for the cold start `/registries?kind=mirror`
(the "add an upstream" step counts active mirrors, which every tenant starts with; needs `registries:read`, and the step is
unavailable without `registries:admin`), `/tokens`, `/bucket` (404 = none; the warning links to the tenant's page under
Organization only with `org_tenants:read`, an organization key, and otherwise says an organization owner can connect it). Queries live in `lib/queries/packages.ts` and
`lib/queries/registries.ts`. The Add-upstream link goes to Registry > Mirrors in this app; the others still go to the existing
app (`links.ts`) until the new app has those pages.

## The detail seam

The right pane is `PackageDetailPane` from `@/app/screens/package-detail` (`index.tsx`, currently a placeholder that
prints the coordinates). The detail agent replaces that file and keeps the export and props:

```ts
export interface PackageDetailPaneProps {
  ecosystem: string; // server id: npm, pypi, docker, ...
  name: string; // may contain "/"
  version?: string; // from the URL, if any
  path?: string; // from the URL, if any
  onVersionChange?: (version: string, path: string) => void; // route replaces the URL
}
```

Rules of the seam: the browser mounts it keyed on `ecosystem:name` (a new package remounts, a version change does
not), inside a scrolling column that has 16px padding. The detail owns its own queries and states. It renders no
page `h1` (the page has a visually hidden "Search" one); start at `h2`.

## Deviations from the design system and web/ (deliberate)

- Landing keeps twelve ecosystem toggles, which exceed TGB-06's four per group, so each sits in its own list item
  (no dev warning). Once results show, the toggles give way to the Ecosystem multi-select.
- The results list is compact density (G-20: Packages is a data surface), two-line rows at 52px.
- Loading: "Searching" and the skeleton both wait 300ms (G-62); the count line keeps its height. Errors show a fixed
  friendly message with Try again and never the server text; the packages queries retry once after 400ms, never a 4xx.
- The count line says "N packages" ("N+" while more pages exist); the empty state explains the package may not be
  cached yet and never echoes the query.
- Rows are options in a single-select `List` (arrows move focus, Enter or click opens), not links: no
  middle-click or open-in-new-tab.
- No decision pill on rows: the search API returns no decision and a call per row is not acceptable (see below).
- The cold start shows whenever nothing is cached (web/ also required zero credentials).

## Backend needed for rows that show risk

`GET /tenants/{id}/artifacts` returns one `PackageSummary` per (ecosystem, name): `ecosystem`, `name`,
`version_count`, `last_accessed_at`, `download_count` (the summed cache-hit count, so not a client pull count, and
left unused). It has no decision, no vulnerability or advisory count and no upstream/source registry, and the only
places those exist are per-artifact (`ArtifactDetail`: `vulnerabilities`, `governance`). Showing them on rows would
need N requests, which we do not do. Needed on `PackageSummary` (internal/api/artifacts.go, from the catalog
aggregate):

- `decision`: the most restrictive decision across the package's cached versions (`allow` | `quarantine` | `block`), so
  rows can render the decision pill.
- `advisory_count` (or `vulnerability_count`): distinct advisories across cached versions, plus ideally
  `max_severity`, for a small count badge with accessible text.
- `upstreams`: the distinct upstream names the cached versions came from (or `upstream` when singular), shown as
  muted text.

Each should be a plain aggregate in the same query as `version_count`, filterable with the existing `upstream:`
qualifier where it applies.
