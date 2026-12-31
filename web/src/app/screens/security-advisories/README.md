# Security advisories page (`/compliance/security`)

Compliance > Security advisories: every package version this tenant has cached that has a known advisory on file, as one
ledger. Route: `routes/_authenticated.compliance.security.tsx` (`validateSearch` = `validateAdvisoriesSearch`).
`SecurityAdvisories` takes plain props (`search`, `onSearchChange`, `onOpenHref`), so it tests without a router. Nav:
`compliance.advisories` is `implemented` in `layout/nav.ts` (path `/compliance/security`, gated by `governance:read`).

## Functional requirements (from web/src/screens/security-advisories.tsx and internal/api/security_advisories.go)

What the old page did, and what it needs from the API:

1. **List**: `GET /api/v1/tenants/{tenant}/security/advisories`, one row per cached (ecosystem, name, version) with 1+ advisory:
   `kind` (`package`), `ecosystem`, `name`, `version`, `worst_severity`, `advisory_count`, `checked_at`, optional `decision`,
   and `advisories` (up to 10 `{id, title, url, severity}`, worst first). `meta` carries `total` (rows matching the filters) and `known_advisories` (live OSV records held, across every ecosystem).
   With an edition that evaluates container images, the image rows come first: `kind` `image`, `ecosystem` `docker`, the
   manifest digest as `version`, the image's vulnerabilities (one per CVE) as its advisories, `package_count`,
   `fixable_count`, and `stale` while a re-evaluation is queued. An image row shows its digest shortened, has no block
   action (the image advisory setting blocks images), and its detail shows the packages affected and those with a fix.
2. **Columns**: package as `name@version` (link to the package detail), ecosystem badge, worst severity badge ("-" when
   empty), advisory count, Decision, last checked (local date time).
3. **Filters (server side)**: `ecosystem` (every ecosystem with advisory data: npm, cargo, go, maven, nuget, pypi, rubygems),
   `min_severity` (info, low, moderate, high, critical; a floor) and `decision` (`allow`, `block`, `not_evaluated`; a 422 for
   anything else). Advisory ids are npm numbers, GHSA ids, or OSV ids such as RUSTSEC-... and PYSEC-... (linked to
   `https://osv.dev/vulnerability/<id>`).
4. **Pagination**: cursor (`meta.next_cursor`, `has_more`), `limit` supported by the API.
5. **Decision**: the governance decision (allow or block) from advisory blocking. Present only when the organization
   has the plan feature `advisory_block` and the backend has a checker; otherwise absent and shown as "Not evaluated", never
   as a silent allow. The page itself is visible to every tenant regardless of plan (raw advisory data is OSS-tier).
6. **States**: loading skeleton, error, empty ("No known advisories"), filtered-empty, forbidden, per-row detail and refresh.
7. **Permission**: `governance:read` (the route requires it; 403 for others). The nav entry is hidden without it.
8. **Not supported by the API**: sorting (one order; a column header sorts the rows loaded so far), text search, export. `decision` is computed in Go per row, so a
   decision-filtered request reads at most 5000 rows: a page can then be short with `has_more` true, and `total` is omitted.
   An organization without advisory blocking has no decisions, so the Decision filter is hidden there.
9. **Verdict list**: `GET /tenants/{tenant}/security/advisory-verdicts` (enterprise): every decision with `reasons` and
   `matched_advisory_ids`.

## Layout

Page header (list variant) > toolbar (Ecosystem, Minimum severity, Decision when entitled, Refresh, and "N matching versions across M known advisories" at
its end when the server returns `meta.total`, the second half only with `meta.known_advisories`; applied chips underneath) > optional info alert (decisions not shown) > ledger table
with a row detail and a pagination footer (range "x to y of N" with the total). No tabs and no summary tiles.

| Element    | Component                                                                                                |
| ---------- | -------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list variant)                                                                             |
| Filter bar | `toolbar` (sticky): `FilterMulti` for Ecosystem and Decision, `select` for Min. severity, chips, Refresh |
| Table      | `table` variant `ledger`, `renderDetail` for the row detail                                              |
| Advisories | `drawer` variant `inspector` (`advisories-drawer.tsx`), opened from the row detail                       |
| Decision   | `verdict-pill` (Allowed, Blocked), plain "Not evaluated" without a decision                              |
| Severity   | `badge` outline with the word (G-10 reserves decision colours: no colour, the word carries it)           |
| Time       | `lib/timestamp.tsx` (`Timestamp`): the person's zone in mono, exact UTC on hover and focus               |
| Footer     | `pagination` (cursor, page size, range)                                                                  |
| Locked     | `inline-alert` info when `advisory_block` is off; `empty-state` `no-permission` for 403                  |

## Columns

Ordered by what a reader looks at first: **Package** (`name@version`, mono, a real link to
`/dashboard/packages?ecosystem=&name=&version=`, a plain click navigates in the app; the list holds only mirrors' packages,
since a hosted pull skips the advisory check, so the link never carries `hosted`), **Ecosystem** (glyph and name),
**Highest severity**, **Advisories** (numeric), **Decision**, **Last checked** (priority 3). The decision pill carries no
reason (the pill takes none); the decision's reasons are in the row's detail drawer when the enterprise decision list is loaded.

An **Exploit likelihood** column (priority 2, sortable) follows Highest severity: a pill with the tier name, a signal glyph and the
percent of the row's `worst_epss`, the highest-probability reading among all of the row's advisories (not only the ten listed).
A row with no score reads "No EPSS score", never 0%, and sorts last in both directions. The tier is decided by the server from the
score alone; the percent shown is clamped into the tier's range so the two always agree.

Package name: the link is mono, regular weight (not the identity variant's bold), underlined on hover and focus.

Row detail: every list field in one grid, the advisory count as a "Show N advisories" button that opens the row's advisories in a
drawer (see below), and a full-width **Exploit likelihood** item (a sentence saying the chance of exploitation in the next 30 days and
where it ranks among tracked vulnerabilities, a probability bar with a percentile marker, what the tier means and what to do, and
severity beside likelihood as "How bad" and "How likely" with a one-line patch priority), the decision with the decision's reasons,
matched advisory ids (mono) and a link to the package. The row detail itself holds no list of advisories.

## Data

`lib/queries/advisories.ts`: a page is one `useQuery` keyed on filters, cursor and limit (`keepPreviousData`); one retry after
400ms, never for a 4xx. The decision list is `useAdvisoryVerdicts` from `lib/queries/package-detail.ts` (shared key), only
fetched when the organization is entitled (`entitlements.advisory_block`, `useEntitlements` from `lib/queries/shell.ts`).

## URL

`ecosystem`, `min_severity`, `decision`, `after` (the cursor), `limit` (25, 50, 100) and `advisories` (the row whose advisories drawer
is open, as `ecosystem|name|version`, the row id). Every change pushes a history entry, so Back closes the drawer; a filter or page
size change drops `after` and `advisories`, and paging drops `advisories`. Malformed values are dropped by `validateSearch`. Page size: URL, else the per-person memory of
`usePageSize` (`security-advisories`), else 50. Previous works as on Activity (`usePageTrail`, imported from
`../activity/activity-state`): the server cursor only moves forward.

## Changed or dropped from web/

- Kept: the filters, cursor paging, link to the package, Decision "Not evaluated", empty and error states.
- Changed: URL state; "Load more" became table pagination with page size; refresh; filtered-empty with Clear filters; row detail
  with the enterprise decision reasons; a forbidden state; a notice when decisions are not available.
- Dropped: nothing functional.
- Ecosystem: npm, cargo, go, maven, nuget, pypi and rubygems are offered (plus any other value in the URL or the rows).

## Tests

`security-advisories.test.tsx` (mocked API, including the drawer), `advisory-list.test.tsx` (the drawer's list and CVSS
breakdown), `advisory-fields.test.ts`, `e2e/app/security-advisories.spec.ts` (port 5362; axe light and dark).

## Filters (combinations)

Ecosystem and Decision are multi-selects (`FilterMulti` from `../activity/filters.tsx`, the shared `multi-select` with
`display="summary"`, `badge={false}` because a toolbar filter slot is 200px at most): pick combinations (IN semantics). Decision
offers Allowed, Blocked and Not evaluated (only when the organization has advisory blocking, or one is in the
URL). Ecosystem offers every ecosystem with advisory data (plus any value in the URL or the page). Minimum severity is a floor, one
value by nature: a single select (`FilterSelect` in `filters.tsx`) with the same label style, height and a fixed width. Its drawn
label is "Min. severity" (the slot has no room for the full name); the accessible name and the chip say "Minimum severity". Each
selected value is its own chip; Clear all clears every filter.

URL: `ecosystem` and `decision` are comma lists (`ecosystem=npm,pypi&decision=block,allow`); `min_severity` is one value.

### Cause of the overlap (fixed)

The severity `select` trigger is `w-full min-w-44` (176px) by default and the label had no `whitespace-nowrap`/`shrink-0`, inside
a toolbar slot that is content-sized and capped at 200px (`--toolbar-filter-max`). The label wrapped to two lines ("Minimum" /
"severity") and label plus a 176px control overflowed the slot into the next control, covering the "Decision" label. The
ecosystem segmented control had a different height and style. Now every filter is `label (shrink-0, one line) + control (fixed
width, same height)`, and the e2e measures it (labels one line and not covered, equal control heights, no overlap, at 1700, 1440
and 1000 wide, with several values selected).

## API contract (open repo)

`GET /tenants/{t}/security/advisories` accepts `ecosystem` and `decision` repeated (`?decision=block&decision=allow`) or
comma-separated (`?decision=block,allow`), IN semantics, at most 20 values each. A bad value is a 422 naming the field and
the value (decision: allow, block, not_evaluated; ecosystem: lowercase letters, digits, `-`, `_`). Single-value
requests, `meta.total`, the 5000-row scan bound for decisions and old cursors are unchanged. `meta.multi_filter` is always true. The UI
sends repeated params, one request for any number of values (`lib/queries/advisories.ts`).

## Advisories drawer and CVSS breakdown

"Show N advisories" in a row detail opens an inspector drawer on the right (`advisories-drawer.tsx`, the shared `drawer`, as Blocked
packages does): its title is the row's `name@version` (an image's short digest), a tenant chip, "N known advisories", and a "Package
page" link (a plain click navigates in the app). The drawer is URL state (`advisories`), so it is linkable and Back closes it; Close,
Escape and a press on the page outside it close it too. A URL naming a row that is not on the loaded page says so.

The body lists the row's advisories (`advisory-list.tsx`; up to 10, the API's cap, with "Showing the N most severe advisories" when
cut) as a list, one item per advisory: the severity word and the exploit likelihood pill (`exploit-likelihood`, from the advisory's
`epss`), the title as a heading, linked to the advisory URL (new tab, `noopener`, external mark) when it is http or https, the ids
(the GHSA id first, then CVE and other aliases, each linking to its page: GHSA on github.com/advisories, CVE on the NVD, other OSV ids
on osv.dev; npm's numeric id only when nothing else names the advisory), and what it affects: an image advisory lists its affected
packages, each with "Fixed in x" or "No fix released"; a package advisory its range (`>= 1.0.0, < 1.11.1`) and "Fixed in 1.11.1".
With two severities or more a segmented control (All plus each level present, with counts) narrows the list; past 20 items the list
pages (Previous and Next, "x to y of N"), and a new severity starts on its first page.

A chevron toggle (`aria-expanded`, `aria-controls`, name "Show details for <id>") opens that advisory's detail under it: the CVSS
base score with its rating word, the eight metrics (Attack vector, Attack complexity, Privileges required, User interaction, Scope,
Confidentiality, Integrity, Availability) each with its value in words and a small segment bar (decoration, `aria-hidden`; the word
carries the meaning), the vector with a copy button, affected and fixed versions, weaknesses (CWE) and the published and updated
dates (`Timestamp` format `date`).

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
they show only if a source gives them). The synced OSV data (`internal/osv`, populated in every edition unless `KURRA_OSV_SYNC_ENABLED=false`) feeds this list for the other ecosystems through a periodic index job.
An advisory whose source gives none of these fields still shows ID, title and severity; the open detail shows what is present.

The list meta carries `epss_as_of`, `epss_synced_at` and `osv_checked_at`. Under the table a source line reads "EPSS scores from
FIRST.org, as of <date>" and "Advisory data as of <time>", with "Data may be out of date." when either is more than three days old;
it is absent when the meta has neither date.

**Known exploited (CISA KEV).** The list's exploit column (header still "Exploit likelihood") also carries a "Known exploited (CISA)"
badge from the row's `worst_kev`: the most significant catalogue entry among all of the row's advisories, chosen over the full set
before the ten listed are cut, so an advisory that is not listed still gives its row a reading. The row also carries `kev_count` and
`kev_ransomware`; the listed advisories carry no KEV field. The column sorts a row with an entry above every likelihood tier
(ransomware-linked first), and a row with neither signal last in both directions. The row detail adds a "Known exploited (CISA)"
section with CISA's facts and links (https only, each with its host) and points at the package page for each advisory's own entry; the
priority line reads "Patch first" with "Listed as exploited in the wild by CISA." as its reason. A row none of whose advisories
resolved to a CVE has no KEV fields at all, which is not the same as "not on the list"; the API omits `kev_count` rather than send 0.
The meta's `kev_as_of` and `kev_synced_at` add "KEV catalog from CISA, as of <date>, matched by CVE id." to the source line, shown only
when present.
