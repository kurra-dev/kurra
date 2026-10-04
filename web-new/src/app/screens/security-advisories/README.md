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
   has the plan feature `advisory_quarantine` and the backend has a checker; otherwise absent and shown as "Not evaluated", never
   as a silent allow. The page itself is visible to every tenant regardless of plan (raw advisory data is OSS-tier).
6. **States**: loading skeleton, error (generic message, "refresh the page"), empty ("No known advisories"; the page now says "No cached versions with advisories", because the list covers npm only). The old page had
   no filtered-empty, no forbidden state (the nav hid it), no per-row detail and no refresh.
7. **Permission**: `governance:read` (the route requires it; 403 for others). The nav entry is hidden without it.
8. **Not supported by the API**: sorting (one order), text search, export. Closed gaps: the per-row advisories, the
   `decision` filter and `meta.total` (all additive; the page tolerates an older server without them: no advisory list, the
   filter param is ignored and the list stays unfiltered, no count line). `decision` is computed in Go per row, so a
   decision-filtered request reads at most 5000 rows: a page can then be short with `has_more` true, and `total` is omitted.
   An organization without advisory quarantine has no decisions, so the Decision filter is hidden there.
9. **Also available, not used by the old page**: `GET /tenants/{tenant}/security/advisory-quarantine` (enterprise): every decision
   with `reasons` and `matched_advisory_ids`.

## Layout

Page header (list variant) > toolbar (Ecosystem, Minimum severity, Decision when entitled, Refresh; applied chips underneath) >
optional info alert (decisions not shown) > "N matching advisories" (only when the server returns `meta.total`) > ledger table
with a row detail and a pagination footer (range "x to y of N" with the total). No tabs and no summary tiles.

| Element    | Component                                                                                                |
| ---------- | -------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list variant)                                                                             |
| Filter bar | `toolbar` (sticky): `FilterMulti` for Ecosystem and Decision, `select` for Min. severity, chips, Refresh |
| Table      | `table` variant `ledger`, `renderDetail` for the row detail                                              |
| Decision   | `verdict-pill` (Allowed, Quarantined, Blocked), plain "Not evaluated" without a decision                 |
| Severity   | `badge` outline with the word (G-10 reserves decision colours: no colour, the word carries it)           |
| Time       | `lib/timestamp.tsx` (`Timestamp`): the person's zone in mono, exact UTC on hover and focus               |
| Footer     | `pagination` (cursor, page size, range)                                                                  |
| Locked     | `inline-alert` info when `advisory_quarantine` is off; `empty-state` `no-permission` for 403             |

## Columns

Ordered by what a reader looks at first: **Package** (`name@version`, mono, a real link to
`/dashboard-new/packages?ecosystem=&name=&version=`, a plain click navigates in the app), **Ecosystem** (glyph and name),
**Highest severity**, **Advisories** (numeric), **Decision**, **Last checked** (priority 3). A quarantine or block always shows a
reason (VerdictPill requires one): the decision's own reasons when the enterprise decision list is loaded, else "Advisory severity:
<Severity>".

Package name: the link is mono, regular weight (not the identity variant's bold), underlined on hover and focus.

Row detail: every list field, the row's advisories (id and title, a link to the advisory in a new tab with the external-link
mark and `rel="noopener noreferrer"` when its url is http or https, severity; a note when the list was cut at 10), the decision
with the decision's reasons, matched advisory ids (mono) and a link to the package.

## Data

`lib/queries/advisories.ts`: a page is one `useQuery` keyed on filters, cursor and limit (`keepPreviousData`); one retry after
400ms, never for a 4xx. The decision list is `useAdvisoryQuarantineVerdicts` from `lib/queries/package-detail.ts` (shared key), only
fetched when the organization is entitled (`entitlements.advisory_quarantine`, `useEntitlements` from `lib/queries/shell.ts`).

## URL

`ecosystem`, `min_severity`, `decision`, `after` (the cursor) and `limit` (25, 50, 100). Every change pushes a history entry; a filter or
page size change drops `after`. Malformed values are dropped by `validateSearch`. Page size: URL, else the per-person memory of
`usePageSize` (`security-advisories`), else 50. Previous works as on Activity (`usePageTrail`, imported from
`../activity/activity-state`): the server cursor only moves forward.

## Changed or dropped from web/

- Kept: the filters, cursor paging, link to the package, Decision "Not evaluated", empty and error states.
- Changed: URL state; "Load more" became table pagination with page size; refresh; filtered-empty with Clear filters; row detail
  with the enterprise decision reasons; a forbidden state; a notice when decisions are not available.
- Dropped: nothing functional.
- Ecosystem: only npm is offered (plus any other value in the URL or the rows) because the list has data for npm only; the filter
  stays generic.

## Tests

`security-advisories.test.tsx` (mocked API), `e2e/app/security-advisories.spec.ts` (port 5362; axe light and dark).

## Filters (combinations)

Ecosystem and Decision are multi-selects (`FilterMulti` from `../activity/filters.tsx`, the shared `multi-select` with
`display="summary"`, `badge={false}` because a toolbar filter slot is 200px at most): pick combinations (IN semantics). Decision
offers Allowed, Quarantined, Blocked and Not evaluated (only when the organization has advisory quarantine, or one is in the
URL). Ecosystem offers what the API has data for (npm, plus any value in the URL or the page). Minimum severity is a floor, one
value by nature: a single select (`FilterSelect` in `filters.tsx`) with the same label style, height and a fixed width. Its drawn
label is "Min. severity" (the slot has no room for the full name); the accessible name and the chip say "Minimum severity". Each
selected value is its own chip; Clear all clears every filter.

URL: `ecosystem` and `decision` are comma lists (`ecosystem=npm,pypi&decision=block,quarantine`); `min_severity` is one value.

### Cause of the overlap (fixed)

The severity `select` trigger is `w-full min-w-44` (176px) by default and the label had no `whitespace-nowrap`/`shrink-0`, inside
a toolbar slot that is content-sized and capped at 200px (`--toolbar-filter-max`). The label wrapped to two lines ("Minimum" /
"severity") and label plus a 176px control overflowed the slot into the next control, covering the "Decision" label. The
ecosystem segmented control had a different height and style. Now every filter is `label (shrink-0, one line) + control (fixed
width, same height)`, and the e2e measures it (labels one line and not covered, equal control heights, no overlap, at 1700, 1440
and 1000 wide, with several values selected).

## API contract (open repo)

`GET /tenants/{t}/security/advisories` accepts `ecosystem` and `decision` repeated (`?decision=block&decision=quarantine`) or
comma-separated (`?decision=block,quarantine`), IN semantics, at most 20 values each. A bad value is a 422 naming the field and
the value (decision: allow, quarantine, block, not_evaluated; ecosystem: lowercase letters, digits, `-`, `_`). Single-value
requests, `meta.total`, the 5000-row scan bound for decisions and old cursors are unchanged. `meta.multi_filter: true` advertises
the capability. The UI sends repeated params and feature-detects it on the first multi-value response: against an older server
(no `meta.multi_filter`) it re-requests with the first value of each filter and shows an info notice that only the first value is
applied (`singleValueOnly` on the page, `lib/queries/advisories.ts`).

## Advisory table and CVSS breakdown (row detail)

The row detail lists the row's advisories (up to 10, the API's cap; the note "Showing N of M" stays when cut) as a table, one row per
advisory: **ID** (the GHSA id first, then CVE and other aliases, each linking to its page: GHSA on github.com/advisories, CVE on the
NVD, opening in a new tab; npm's numeric id only when nothing else names the advisory), **Advisory** (the title, linked to the advisory
URL, new tab, `noopener`, external mark), **Severity** (a word), **Affected versions** (`>= 1.0.0, < 1.11.1`, with "Fixed in 1.11.1"
under it). A chevron toggle (`aria-expanded`, `aria-controls`, name "Show details of <id>") opens that advisory's detail under its
row: the CVSS base score with its rating word, the eight metrics (Attack vector, Attack complexity, Privileges required, User
interaction, Scope, Confidentiality, Integrity, Availability) each with its value in words and a small segment bar (decoration,
`aria-hidden`; the word carries the meaning), the vector with a copy button, affected and fixed versions, weaknesses (CWE) and
the published and updated dates (`Timestamp` format `date`). Under 42rem of container the Affected versions column hides; the open
detail always has it.

Spec deviation, by owner request: TBL-16 forbids a table in a Table row detail (a dev warning `A table inside a Table row detail`
shows in the console). The advisory table is a plain semantic `<table>` (not the `table` component) with no card; it is the one
deliberate exception.

CVSS: `lib/cvss.ts` is a pure v3.0/v3.1 parser and base-score calculator (FIRST.org formulas, Roundup, scope-changed weights, rating
bands None/Low/Moderate/High/Critical; the standard says Medium, the page says Moderate). A score the API gives is shown as is ("Score given by the advisory source"); with only a vector the score
is calculated ("Calculated from the vector"). A v2 or v4 vector shows as given, with any score, and no breakdown. With no CVSS only
the severity shows.

### Data provenance and degradation

`internal/advisory` caches upstream npm advisories untouched (`advisory_cache.advisories` is the JSON array npm's advisories/bulk
returned), so everything below was already persisted; the API previously just dropped it when building `advisories[]`. No ingest
change, and no refresh is needed for rows cached from npm's bulk feed. Per advisory the API now adds, all optional and omitted when
the source did not give them: `aliases` (GHSA id read from the URL, plus any source `aliases`), `vulnerable_versions` (npm semver as
written), `patched_versions` (npm's bulk feed does not send it, so the UI derives "Fixed in" from a single `<X` upper bound),
`cvss {version, vector, score}` (version from the vector prefix), `cwes`, `published`, `modified` (npm's bulk feed sends no dates, so
they show only if a source gives them). The OSV store (`internal/osv`) is separate and does not feed this list (npm only).
Older servers return none of these fields: the table still shows ID, title, severity; the open detail shows what is present.
