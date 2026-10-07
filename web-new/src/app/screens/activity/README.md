# Activity page (`/organization/activity`)

Organization > Activity: the organization's audit trail as one ledger. Route:
`routes/_authenticated.organization.activity.tsx` (`validateSearch` = `validateActivitySearch`). `Activity` takes plain
props (`search`, `onSearchChange`), so it tests without a router. Nav: `organization.activity` is `implemented` in
`layout/nav.ts`, so the menu, palette and go-to chain link into this app.

## Layout

Page header (title, description; no actions) > toolbar (filters, then Export at the right, applied chips underneath) >
ledger table (row detail, cursor pagination in the table footer). There are no tabs: web/ put this behind the
Organization tab strip and hid the filters and export in a card.

| Element     | Component                                                                                  |
| ----------- | ------------------------------------------------------------------------------------------ |
| Header      | `page-header` (list variant)                                                               |
| Filter bar  | `toolbar` (sticky) with four `ToolbarFilter`s, one `ToolbarAction` (Export), applied chips |
| Table       | `table` variant `ledger` (compact, 36px rows), `renderDetail` for the row detail           |
| Footer      | `pagination` (cursor, page size, range)                                                    |
| Period      | `datetime-picker` range with the time zone control (Local, UTC or any IANA zone)           |
| Time        | `lib/timestamp.tsx` (`Timestamp`): the person's zone in mono, exact UTC on hover and focus |
| Export      | `dialog` with two `radio` groups, `inline-alert` on failure, `toast` on success            |
| Unavailable | `empty-state` `no-permission`; empty and filtered-empty through the table's `empty`        |

## Data (as the API supports it)

`GET /organizations/{org}/activity` (`internal/api/audit_events.go`, `listOrgActivityHandler`): every tenant-scoped event
of every live tenant plus the organization's own events, newest first, cursor paged. Query: `cursor`, `limit`,
`tenant_id`, `actor`, `action` (each repeatable: `tenant_id=a&tenant_id=b`, IN semantics, at most 100 values), `from`, `to` (RFC 3339, inclusive).
Order is `created_at DESC, id DESC` with a `(created_at, id)` keyset cursor. `meta`: `has_more`, `next_cursor`, `multi_filter` (true when the
server honours repeated filters), `available_actions` (the actions present in the current tenant/from/to scope, not narrowed by `action`; feeds the Action
filter). An event has only `actor`, `action`, `artifact`, `detail`, `tenant_id`, `organization_id`, `created_at`.

Names come from two more calls: `GET /organizations/{org}/tenants` (tenant id to name) and `GET /organizations/{org}/members`
(tenant-scoped user id to email). Queries: `lib/queries/activity.ts`. A page is one `useQuery` keyed on filters, cursor and
limit (`keepPreviousData`, so paging does not blank the table); one retry after 400ms, never for a 4xx.

## Columns

Ordered by what an auditor scans: **Time** (the person's own zone with its short name, `2026-09-30 01:00:07 GMT+13`, mono, tabular,
`<time datetime>`; the exact UTC time, `2026-09-29 12:00:07 UTC`, is the tooltip, opens on hover and keyboard focus, and is the
element's description; the table shows audit times absolute, and the row detail adds "5 minutes ago" for an event under a day old; `Timestamp` and `lib/time.ts` are shared, use
them for any instant), **Action** (a plain-words event name from `activity.messages.ts`, such as "Registry removed"; an action with no entry shows its code; the raw code is in the row detail and is what the filter and export use), **Actor** (email;
the id when the person is unknown; "System" when empty; "Deployment configuration" for `operator:config`; "Service principal <name>" for
`service_principal:<id>`, named from the current tenant's principals when the caller holds `service_principals:read`, else the first 8
characters of the id; a workload identity exchange adds ", run by <CI actor>" from `metadata.ci_actor` and the detail shows it as CI actor.
`metadata` is the event's structured context, keys varying by action and absent when there are none; the feed never includes the
request origin (`ip`, `user_agent`). The row detail lists the metadata as labelled rows after Details (`metadata.ts`: known
keys such as decision, applies_to, scope, accepted_advisory_ids and expires_at in words, other keys as recorded; `ci_actor` is
not repeated). An exchange that matched no trust policy has no principal: its actor is the CI actor itself, shown
as recorded), **Resource** (`artifact`, mono), **Tenant** (name; "Organization"
for organization-level events), **Details** (`detail`, mono, shown from the widest tier; priority 3). Nothing sorts: the
API is newest-first only. There is no Result or IP column because the API records neither.

Events have no id: a row id is `created_at|action|actor|artifact|n` with `n` counting identical events on the page.

## URL

`tenant`, `actor`, `action`, `period` (`1h`, `7d`, `30d`; the default, the last 24 hours, is the absence of the param), `from`, `to` (ISO
instants; an explicit range wins over `period`), `after` (the cursor) and `limit` (25, 50, 100): `after` and `limit` are
the names every table uses (PGN-03). Every change pushes a history entry, so Back undoes a filter or a page. A filter or
page-size change drops `after`. Malformed values are dropped by `validateSearch`, never thrown on.

Page size: URL, else the per-person memory of `usePageSize` (`kurra:page-size:<user>:org-activity`), else 50 (25 on touch).

## Pagination without a backward cursor

The server cursor only moves forward, and `after` is all the URL keeps. The visited cursors are remembered in memory
(`usePageTrail`, per result set), so Previous returns to the cursor before. A page reached without that trail (a shared link,
Back past a reload) has no history: Previous goes to the first page, and the range ("Showing 26 to 50") is not shown
because the absolute position is unknown. There is no total: the API returns none. The footer is hidden when everything fits
on one page (PGN single-page rule).

## Filters

Tenant, User and Action are multi-selects (the shared `multi-select`, as the Search page's Ecosystem filter: applies when the popup closes,
MSL-06) with a count badge. In the URL a filter is a comma list (`tenant=t1,t2`); a single value is the old link and still works. Each selected
value is its own chip (`Tenant: data-eng`) that removes just that value; Clear all clears every filter.

- **Tenant**: every tenant of the organization (not only the caller's). Choosing some drops organization-level events (server rule).
- **User**: one option per person. An event's `actor` is a tenant-scoped user id, so the option is the person's first
  account; with tenants chosen it is their account in the first chosen tenant that has one. Changing the tenants carries chosen users to such an
  account, or drops them. A person with accounts in several tenants is one account per filter value (an API limit).
- **Action**: `available_actions`, readable, searchable by the raw code.

### Multiple values per filter

A selection of several values is one request with repeated params (`tenant_id=t1&tenant_id=t2&actor=...&action=...`), so the page pages
exactly like a single-value view: the server cursor, Next, Previous and the page trail, with a defined order for events sharing a timestamp.
"Events matching the current filters" exports with the same repeated params (`enterprise/auditexport`, same parsing and ordering).
Every `tenant_id` is validated as belonging to the organization (403 otherwise; 400 for an unknown one).

**Older servers.** A server that predates this ignores repeated params and answers for the first value only. The page detects that from the
response: `meta.multi_filter` is absent, so the first multi-value response is discarded and the old behaviour runs (`fetchMerged` in
`lib/queries/activity.ts`; the result is remembered for the session):

- one request per combination (the product of the selected lists, at most 24; more is an error), merged newest first and cut to one page;
- no Next and no cursor, and an info notice says it shows the newest N events across the streams (ties in `created_at` have no defined order);
- "Events matching the current filters" is unavailable (with the reason) while any filter has several values; "All events" still works.

A single-value request needs no detection and is identical on both.

- **Period**: the range picker. The default is the last 24 hours and the control says so ("Last 24 hours"); it is not an applied
  filter (no chip, no URL param, not counted). Presets write `period`; a custom range writes `from` and `to`, always UTC instants,
  so the URL means the same in every zone. Choosing Last 24 hours again, the Period chip's remove button and Clear all all return to the default.
  A relative period is **anchored** to the moment its result set began (`useState` anchor, floored to the minute): every page of the
  set uses the same `from`, and nothing shifts until a filter or the page size changes or **Refresh** (a toolbar action) is pressed, which
  re-anchors and refetches from the first page. A relative period sends `from` only (no upper bound), so newer events show on Refresh.
- **Time zone** (picker): Local (default), UTC, or any IANA zone (`Intl.supportedValuesOf`). It decides how typed start and end times and the
  calendar days are read and how the range is labelled ("... GMT+13"); it never changes an emitted instant. It is a search preference kept in
  this browser (`lib/use-time-zone.ts`, `localStorage`), not a URL param, because `from` and `to` are already unambiguous instants. The table's
  times always follow the browser's zone (below), not this preference. The control lives in the shared `datetime-picker` (see its HANDOFFS).
- Filters that do not fit collapse into the toolbar's Filters drawer by width (the toolbar's tiers); chips show what is applied and Clear all clears them.

There is no free-text search: the API has no `q`. The `query-input` was not used for that reason.

## Export

`GET /organizations/{org}/activity/export?format=ndjson|csv&tenant_id&actor&action&from&to` (the three repeatable) (`enterprise/auditexport`):
streams every matching event; `cursor` and `limit` are ignored. It needs the `audit_export` entitlement (an enterprise
capability; viewing the feed is OSS). The Export action opens a dialog: **Format** (NDJSON default, CSV) and **Events to
include** (the current filters, or all events; the first is disabled with a reason on an older server when a filter has several values). Like web/,
the file is fetched with the session cookie (`credentials: "include"`), buffered as a blob and saved through a temporary
link, named from `Content-Disposition`.

"The current filters" includes the period, resolved when Download is pressed (`from`, no `to`); "All events" ignores the period too.

States: Download shows the button spinner and one polite announcement ("Preparing the export..."); success closes the
dialog and toasts "Downloaded <file>"; failure stays in the dialog as an `inline-alert` with the server's reason (403 has its
own text) and Download is the retry. While the entitlement loads the button is busy; without it the button is
`aria-disabled` with the tooltip "Audit export is an enterprise feature. It is not included in this plan." (G-49, G-52).

## Access

The server needs `org_audit:read` (the feed and the export), an organization permission that only an organization role grants
(owner or auditor); `/me` lists it among the person's permissions. A tenant's own audit trail is `audit:read`, which this page
doesn't use. The page checks `org_audit:read` up front (no request without it) and treats a 403 as the same unavailable state
with the reason. The nav item needs `org_audit:read` too, so the menu hides it; a direct visit without it shows the
unavailable state.

## States

Row detail: the expanded row spans the whole row (a `description-list` grid, three columns at wide widths, fewer below) with the local time (the UTC time is its hover), the raw action code, the actor (copyable) and the ids (copyable), and the resource and detail as full-width blocks with a height limit and their own keyboard-reachable
scroll. The e2e measures it (right edge at the row's content edge, under 320px tall for a typical event). This needed a fix in `table.css`: the
detail `td` stayed a table cell inside a block row, shrank to its content and collapsed a full-width child to 0 wide (see the handoff notes).

Loading: the table's own skeleton after 300ms (G-62), toolbar disabled during the first load. Error: the table's alert with
Try again, a title and a reason written from the error code (never the server text). Empty: With the default period and no other filter it reads "No events in the last 24 hours" and offers "Show last 30 days". Filtered-empty: "No events match
your filters" with Clear filters. Next-page loads keep the last page visible (`refreshing`, `aria-busy`); the count of a
new page is announced politely.

## Deviations from the design system and web/ (deliberate)

- Export is a toolbar action opening a dialog, not a header button: VISUAL_IDENTITY 10.6 says "filter bar first, export at the right".
- The Action label is a plain-words event name; the raw code is in the detail. The spec's mono rule applies to the code.
- The single-choice filters are a button with a radio menu (the toolbar's own scaffold pattern), not `select` (its 5 to 12 option limit) or `combobox`.
- The page size select logs the `select` dev warning "holds 5 to 12 options, got 3" (a known pagination note).
- web/ used date inputs at UTC day boundaries and had no default period; the range picker gives times in a chosen zone and the page starts on the last 24 hours.
- Export scope "all events" is new: web/ always exported the current filters.
