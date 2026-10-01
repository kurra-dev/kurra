# Security advisories page (`/compliance/security`)

Compliance > Security advisories: every package version this tenant has cached that has a known advisory on file, as one
ledger. Route: `routes/_authenticated.compliance.security.tsx` (`validateSearch` = `validateAdvisoriesSearch`).
`SecurityAdvisories` takes plain props (`search`, `onSearchChange`, `onOpenHref`), so it tests without a router. Nav:
`compliance.advisories` is `implemented` in `layout/nav.ts` (path `/compliance/security`, gated by `governance:read`).

## Functional requirements (from web/src/screens/security-advisories.tsx and internal/api/security_advisories.go)

What the old page did, and what it needs from the API:

1. **List**: `GET /api/v1/tenants/{tenant}/security/advisories`, one row per cached (ecosystem, name, version) with 1+ advisory:
   `ecosystem`, `name`, `version`, `worst_severity`, `advisory_count`, `checked_at`, optional `decision`, and `advisories`
   (up to 10 `{id, title, url, severity}`, worst first). `meta` carries `total` (rows matching the filters).
2. **Columns**: package as `name@version` (link to the package detail), ecosystem badge, worst severity badge ("-" when
   empty), advisory count, Decision, last checked (local date time).
3. **Filters (server side)**: `ecosystem` (the old page offered All and npm only: npm is the only ecosystem with data in this
   list), `min_severity` (info, low, moderate, high, critical; a floor) and `decision` (`allow`, `quarantine`, `block`,
   `not_evaluated`; a 422 for anything else). The old page kept filters in React state, not the URL.
4. **Pagination**: cursor (`meta.next_cursor`, `has_more`), "Load more" button (infinite query), `limit` supported by the API.
5. **Decision**: the governance decision (allow, block, quarantine) from advisory quarantine. Present only when the organization
   is licensed for `advisory_quarantine` and the backend has a checker; otherwise absent and shown as "Not evaluated", never
   as a silent allow. The page itself is visible to every tenant regardless of licence (raw advisory data is OSS-tier).
6. **States**: loading skeleton, error (generic message, "refresh the page"), empty ("No known advisories"). The old page had
   no filtered-empty, no forbidden state (the nav hid it), no per-row detail and no refresh.
7. **Permission**: `governance:read` (the route requires it; 403 for others). The nav entry is hidden without it.
8. **Not supported by the API**: sorting (one order), text search, export. Closed gaps: the per-row advisories, the
   `decision` filter and `meta.total` (all additive; the page tolerates an older server without them: no advisory list, the
   filter param is ignored and the list stays unfiltered, no count line). `decision` is computed in Go per row, so a
   decision-filtered request reads at most 5000 rows: a page can then be short with `has_more` true, and `total` is omitted.
   An organization without advisory quarantine has no decisions, so the Decision filter is hidden there.
9. **Also available, not used by the old page**: `GET /tenants/{tenant}/security/advisory-quarantine` (enterprise): every verdict
   with `reasons` and `matched_advisory_ids`.

## Layout

Page header (list variant) > toolbar (Ecosystem, Minimum severity, Decision when entitled, Refresh; applied chips underneath) >
optional info alert (decisions not shown) > "N matching advisories" (only when the server returns `meta.total`) > ledger table
with a row detail and a pagination footer (range "x to y of N" with the total). No tabs and no summary tiles.

| Element    | Component                                                                                                |
| ---------- | -------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list variant)                                                                             |
| Filter bar | `toolbar` (sticky), `segmented-control` for Ecosystem (few values), `select` for Minimum severity and Decision, chips |
| Table      | `table` variant `ledger`, `renderDetail` for the row detail                                              |
| Decision   | `verdict-pill` (Allowed, Quarantined, Blocked), plain "Not evaluated" without a decision                 |
| Severity   | `badge` outline with the word (G-10 reserves verdict colours: no colour, the word carries it)            |
| Time       | `lib/timestamp.tsx` (`Timestamp`): the person's zone in mono, exact UTC on hover and focus               |
| Footer     | `pagination` (cursor, page size, range)                                                                  |
| Locked     | `inline-alert` info when `advisory_quarantine` is off; `empty-state` `no-permission` for 403             |

## Columns

Ordered by what a reviewer scans: **Package** (`name@version`, mono, a real link to
`/dashboard-new/packages?ecosystem=&name=&version=`, a plain click navigates in the app), **Ecosystem** (glyph and name),
**Worst severity**, **Advisories** (numeric), **Decision**, **Last checked** (priority 3). A quarantine or block always shows a
reason (VerdictPill requires one): the verdict's own reasons when the enterprise verdict list is loaded, else "<Severity> severity
advisory on file".

Row detail: every list field, the row's advisories (id and title, a link to the advisory in a new tab with the external-link
mark and `rel="noopener noreferrer"` when its url is http or https, severity; a note when the list was cut at 10), the decision
with the verdict's reasons, matched advisory ids (mono) and a link to the package.

## Data

`lib/queries/advisories.ts`: a page is one `useQuery` keyed on filters, cursor and limit (`keepPreviousData`); one retry after
400ms, never for a 4xx. The verdict list is `useAdvisoryQuarantineVerdicts` from `lib/queries/package-detail.ts` (shared key), only
fetched when the organization is entitled (`entitlements.advisory_quarantine`, `useEntitlements` from `lib/queries/shell.ts`).

## URL

`ecosystem`, `min_severity`, `decision`, `after` (the cursor) and `limit` (25, 50, 100). Every change pushes a history entry; a filter or
page size change drops `after`. Malformed values are dropped by `validateSearch`. Page size: URL, else the per-person memory of
`usePageSize` (`security-advisories`), else 50. Previous works as on Activity (`usePageTrail`, imported from
`../activity/activity-state`): the server cursor only moves forward.

## Changed or dropped from web/

- Kept: the filters, cursor paging, link to the package, Decision "Not evaluated", empty and error states.
- Changed: URL state; "Load more" became table pagination with page size; refresh; filtered-empty with Clear filters; row detail
  with the enterprise verdict reasons; a forbidden state; a notice when decisions are not available.
- Dropped: nothing functional.
- Ecosystem: only npm is offered (plus any other value in the URL or the rows) because the list has data for npm only; the filter
  stays generic.

## Tests

`security-advisories.test.tsx` (mocked API), `e2e/app/security-advisories.spec.ts` (port 5362; axe light and dark).
