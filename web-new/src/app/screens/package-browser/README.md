# Search page (`/packages`)

The package browser: results list on the left, package detail on the right, one route. Route:
`routes/_authenticated.packages.index.tsx` (same `validateSearch` as `/dashboard/packages`: `ecosystem`, `name`,
`version`, `path`, `q`). `PackageBrowser` takes plain props so it tests without a router.

## URL semantics

- `q` is the committed search text. The section `SearchField` commits on Enter or clear and pushes `q`.
- Picking a row pushes `ecosystem` + `name` and drops `version` and `path` (keeps `q`), so Back returns to the same
  results.
- `onVersionChange(version, path)` navigates with `replace: true`: switching versions is not a Back step.
- Ecosystem toggles are local state (seeded from a deep link's `ecosystem`), as in web/. Active toggles win over a
  typed `ecosystem:` qualifier; other qualifiers stay (`buildFilter`).

## States (`browserMode`)

| Mode         | When                         | Shows                                                                                    |
| ------------ | ---------------------------- | ---------------------------------------------------------------------------------------- |
| `unselected` | no query, no toggle, no pick | prompt + toggles, or the cold-start checklist (`first-run-empty`) when nothing is cached |
| `results`    | a query or a toggle          | toggles, count, list, "Load more"                                                        |
| `selected`   | `ecosystem` and `name` set   | list (left, `--master-w`) + `PackageDetailPane` (right)                                  |

Below a 960px container the split stacks as list-then-detail: a selection replaces the list and a "Back to results"
button appears. Layout keys off the page's own container (`@cq-lg/x-package-browser`), not the viewport.

Data: `GET /tenants/{id}/artifacts` (cursor, `limit`), plus for the cold start `/credentials`, `/tokens`,
`/bucket` (404 = none). Queries live in `lib/queries/packages.ts`. Cold-start links go to the existing app
(`links.ts`) until the new app has those pages.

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

- Twelve ecosystem toggles exceed TGB-06's four per group, so each sits in its own list item (no dev warning); a
  Filters drawer is the spec'd home if this is ever revisited.
- Rows are options in a single-select `List` (arrows move focus, Enter or click opens), not links: no
  middle-click or open-in-new-tab.
- No verdict pill on rows: the search API returns no verdict and a call per row is not acceptable.
- The cold start shows whenever nothing is cached (web/ also required zero credentials).
