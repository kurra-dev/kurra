# Security advisories page (`/compliance/security`)

Compliance > Security advisories: every package version this tenant has cached that has a known advisory on file, as one
ledger. Route: `routes/_authenticated.compliance.security.tsx` (`validateSearch` = `validateAdvisoriesSearch`).
`SecurityAdvisories` takes plain props (`search`, `onSearchChange`, `onOpenHref`), so it tests without a router. Nav:
`compliance.advisories` is `implemented` in `layout/nav.ts` (path `/compliance/security`, gated by `governance:read`).

## Functional requirements (from web/src/screens/security-advisories.tsx and internal/api/security_advisories.go)

What the old page did, and what it needs from the API:

1. **List**: `GET /api/v1/tenants/{tenant}/security/advisories`, one row per cached (ecosystem, name, version) with 1+ advisory:
   `ecosystem`, `name`, `version`, `worst_severity`, `advisory_count`, `checked_at`, optional `decision`.
2. **Columns**: package as `name@version` (link to the package detail), ecosystem badge, worst severity badge ("-" when
   empty), advisory count, Decision, last checked (local date time).
3. **Filters (server side)**: `ecosystem` (the old page offered All and npm only: npm is the only ecosystem with data in this
   list) and `min_severity` (info, low, moderate, high, critical; a floor). Filters were React state, not in the URL.
4. **Pagination**: cursor (`meta.next_cursor`, `has_more`), "Load more" button (infinite query), `limit` supported by the API.
5. **Decision**: the governance decision (allow, block, quarantine) from advisory quarantine. Present only when the organization
   is licensed for `advisory_quarantine` and the backend has a checker; otherwise absent and shown as "Not evaluated", never
   as a silent allow. The page itself is visible to every tenant regardless of licence (raw advisory data is OSS-tier).
6. **States**: loading skeleton, error (generic message, "refresh the page"), empty ("No known advisories"). The old page had
   no filtered-empty, no forbidden state (the nav hid it), no per-row detail and no refresh.
7. **Permission**: `governance:read` (the route requires it; 403 for others). The nav entry is hidden without it.
8. **Not supported by the API**: sorting (one order), text search, filtering by decision, a total count, the list of the
   individual advisories (id, title, link) per row (those are in `artifact lookup`, shown on the package page), export.
9. **Also available, not used by the old page**: `GET /tenants/{tenant}/security/advisory-quarantine` (enterprise): every verdict
   with `reasons` and `matched_advisory_ids`.

## Layout

Page header (list variant) > toolbar (Ecosystem, Minimum severity, Refresh; applied chips underneath) > optional info alert
(decisions not shown) > ledger table with a row detail and a pagination footer. No tabs and no summary tiles: the API gives no
totals, and a count of the loaded page alone would misrepresent a paginated list.

| Element    | Component                                                                                                |
| ---------- | -------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list variant)                                                                             |
| Filter bar | `toolbar` (sticky), `segmented-control` for Ecosystem (few values), `select` for Minimum severity, chips |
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

Row detail: every list field, the decision with the verdict's reasons, matched advisory ids (mono) and a link to the package.
The individual advisories (titles, links) stay on the package page, which already shows them.

## Data

`lib/queries/advisories.ts`: a page is one `useQuery` keyed on filters, cursor and limit (`keepPreviousData`); one retry after
400ms, never for a 4xx. The verdict list is `useAdvisoryQuarantineVerdicts` from `lib/queries/package-detail.ts` (shared key), only
fetched when the organization is entitled (`entitlements.advisory_quarantine`, `useEntitlements` from `lib/queries/shell.ts`).

## URL

`ecosystem`, `min_severity`, `after` (the cursor) and `limit` (25, 50, 100). Every change pushes a history entry; a filter or
page size change drops `after`. Malformed values are dropped by `validateSearch`. Page size: URL, else the per-person memory of
`usePageSize` (`security-advisories`), else 50. Previous works as on Activity (`usePageTrail`, imported from
`../activity/activity-state`): the server cursor only moves forward.

## Changed or dropped from web/

- Kept: both filters, cursor paging, link to the package, Decision "Not evaluated", empty and error states.
- Changed: URL state; "Load more" became table pagination with page size; refresh; filtered-empty with Clear filters; row detail
  with the enterprise verdict reasons; a forbidden state; a notice when decisions are not available.
- Dropped: nothing functional.
- Ecosystem: only npm is offered (plus any other value in the URL or the rows) because the list has data for npm only; the filter
  stays generic.

## Tests

`security-advisories.test.tsx` (mocked API), `e2e/app/security-advisories.spec.ts` (port 5362; axe light and dark).
