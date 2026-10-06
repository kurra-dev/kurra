# Governance page (`/compliance/governance`)

Compliance > Governance: the tenant's manual decisions, quarantined and blocked, where people clear a decision or block a
quarantined package. Route: `routes/_authenticated.compliance.governance.tsx` (`validateSearch` =
`validateGovernanceSearch`). `Governance` takes plain props (`search`, `onSearchChange`), so it tests without a router. Nav:
`governance` is `implemented` in `layout/nav.ts`, so the menu, palette and go-to chain link into this page.

## 1. What the page does

**Data.** `GET /api/v1/tenants/{tenant}/artifacts/governance` returns `{data: GovernanceOverride[]}`: every manual decision of
the tenant. A row is `ecosystem`, `name`, `version?` (absent: every version), `decision` (`quarantine` | `block`), `reason?`,
`set_by?`, `set_at`. It has no id (the identity is ecosystem, name, version). `POST` the same path sets one (`{ecosystem, name,
version?, decision, reason?}`, replacing what was there); `DELETE ?ecosystem&name&version?` clears one. The routes live in
`enterprise/artifactgovernance` (an empty submodule on a plain clone), so the shapes come from `lib/api` and `lib/types`.
Section 3 is the server's current contract.

**Gates.**

- Plan: the `artifact_governance` entitlement (`GET /organizations/{org}/entitlements`). When it is off the page shows a
  locked state, never a missing page. Nothing is requested while locked. The plan is the organization's (`entitlements:read`, which
  only an organization role grants) or else the tenant's view (`GET /tenants/{t}/entitlements`, `tenants:read`, held by every
  system role), so a tenant admin without an organization role sees the locked state too. With neither readable the plan is
  unknown (not requested, `null` from `useEntitlements`), the queue loads and the server decides (a `404` list still reads as
  locked).
- Permission `governance:read` to see the section (the shell hides Compliance without it); `governance:write` for Clear and
  Block. A reader without it sees the list with no actions that would fail.

**Lists.** Two, **Quarantined** and **Blocked**, each with its count (counts are over the whole tenant list). One table per
list: Package, Ecosystem, Version ("All versions" when absent), Decision with its reason, Set by, Date set, Actions.

**Actions.**

- Quarantined row: **Block** (sets `block` with the same version and reason, after a confirmation) and **Clear** (a
  confirmation that says the package goes back to the automatic rules, then DELETE).
- Blocked row: **Clear** only. A blocked row with no `set_by` has no person recorded: the page offers no Clear for it, so
  it has no checkbox and no Clear.
- Bulk (needs write): header and row checkboxes (rows with no person recorded excluded), a bar with **Block** (quarantined list only) and
  **Clear**. The selection clears on a list or filter change. Failures are counted.
- Success and failure are toasts, and a toast carries Undo for a change that can be reversed. Mutations refresh every open
  package detail (the detail shows the decision) and the list.

**Also true.** The shell's Governance attention count is the quarantined total (`count: "governance"` in `nav.ts`). The same
query key (`["governance-overrides", tenantId]`) feeds it, so an action here updates the menu.

## 2. Layout

Page header (list variant: title, description naming the tenant; no actions) > **lens** (`segmented-control`: Quarantined n,
Blocked n; Quarantined is the default and is no URL param) > `filter-bulk` pattern (toolbar: search, Ecosystem, Set by,
applied chips with Clear; the bulk bar replaces the control row while rows are selected) > `table` (ledger, bounded to a
scroll region, sortable Package and Date set, expandable row detail).

| Element    | Component                                                                                                           |
| ---------- | ------------------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list)                                                                                                |
| Lens       | `segmented-control` with counts                                                                                     |
| Filter bar | `filter-bulk` (`FilterBulkToolbar`: `toolbar` + search, two `multi-select` filters from `screens/activity/filters`) |
| Bulk       | `FilterBulkBar` (`bulk-bar`): Block (danger), Clear; Undo toast                                                     |
| Table      | `table` ledger, `renderDetail`, `scroll="self"`, selection from `filter-bulk`                                       |
| Decision   | `verdict-pill` (Quarantined or Blocked glyph and label) with the reason beside it                                   |
| Row action | `button` ghost (Clear, Block), `confirm-dialog`, `toast` with Undo                                                  |
| Times      | `lib/timestamp.tsx` in the person's zone, exact UTC on hover and focus                                              |
| States     | `empty-state` `no-permission`, `locked`; table `empty` (`no-data`, `no-match`), error row with Try again            |

### Decisions

- **A table, not the `governance-review` pattern.** `governance-review` (two panes, evidence, diff, Allow and Block with a
  required reason, Undo) is built for deciding one quarantined version with evidence. The data here is a flat list of manual
  decisions: no upstream, tenant column, age evidence or diff exists, and clearing a decision records only an optional
  reason, so the pattern's mandatory reason would be collected and thrown away. The parts that do apply are reused: the
  decision pill with its reason, and the Undo toast for a reversible change. The page for a single package, with its
  evidence, stays the package page, and every row links to it.
- **Lens, not tabs inside a card.** Two lists of one set, switched in place. `segmented-control` has the counts built in. The
  lens is in the URL (`decision=block`), so a link opens the blocked list.
- **Quarantined is oldest first** (what has waited longest is on top); blocked is newest first. Both are the default of the
  Date set column; clicking a header or the narrow Sort menu changes it (`sort`, `dir` in the URL), and changing the lens
  returns to that lens's default.
- **Filters:** search (name, version, reason, who set it, ecosystem), Ecosystem (the ecosystems present), Set by (people, plus
  "Not recorded" for entries with no person). All client side over the one response: the lens counts, the filter options and the
  selection all need the whole list, and a tenant's list of manual decisions is small next to a package list. `filter-bulk`
  clears the selection when any of them changes. Search commits to the URL after a pause and replaces the history entry, so
  typing is not a step Back undoes.
- **Selection and bulk.** Clear (secondary) and Block (danger, quarantined list only). Bulk writes finish with a toast carrying
  **Undo** (the exact inverse: Clear sets the decision again with its reason, Block puts the package back in quarantine;
  `set_by` becomes the person undoing, since the API stamps the caller). On a server with the batch route (section 3) bulk
  Clear confirms first (count in the title, an optional Reason). More than 100 matching rows asks for the confirmation on any
  server. Rows with no person recorded are counted as skipped, not as errors. Against an older server a partial failure keeps
  the failed rows selected; against the batch route the write is all or nothing: a failure changes nothing and keeps the whole
  selection.
- **Single-row Clear and Block keep a confirmation** that states the effect, and the toast carries Undo as well. Block carries
  the existing reason.
- **Entries with no person recorded** show "Not recorded" as the setter and have no row action (the detail explains why). They are selectable
  (the table cannot disable one row's checkbox) but skipped by bulk Clear with a message.
- **Row detail** (expand): the whole reason (clipped in the table), scope (this version or every version), the effect on
  clients, who set it and when, and a link to the package page.

### Gating and errors

- No `governance:read` (or a 403): `empty-state` `no-permission` with the permission named. Nothing is requested.
- `artifact_governance` off, or the list answers 404 (the enterprise routes are not in this build): `empty-state` `locked`,
  with a Contact sales link. The list is never requested while the plan says no.
- Entitlements loading or failing: a loading or error table with Try again; nothing is drawn before the plan is known.
- `governance:read` without `write`: the list, filters, detail and links only; no checkbox column, no actions.
- List error: the table's error row with Try again. Mutation errors: the confirmation stays open with the reason from the
  server's error code; a bulk failure is an inline alert (and an Undo toast for what did change).
- Empty: per lens, with a "Find a package" link (setting a decision starts on a package page); filtered empty with Clear
  filters.

### Announcer

One message, one announcer: toasts announce themselves (success and failure), the bulk bar announces its count, and the page
announces only the filtered count after a lens or filter change (`governance:count`, polite). Nothing is announced on first
load.

### Attention count (shell)

`nav.ts` gives the Governance item `count: "governance"` and `buildSections` renders it as the amber attention count
(quarantined decisions only). `queries/shell.ts` fetches it only when the menu is visible, `governance:read` is held and
`artifact_governance` is on. It asks `GET ...?decision=quarantine&limit=1` and uses `meta.total` (one row over the wire, the
server counts); a server without the filtered list ignores the params and answers the whole list with no `meta.total`, and
the count is then the quarantined rows of that list. Its key (`["governance-overrides", tenant, "isolated-count"]`) is under
the list's key prefix, so every governance write, here or on a package page, refreshes the menu.

### URL

`decision` (`block`; quarantined is the absence), `q`, `eco` and `by` (comma lists; `-` in `by` is no person recorded), `sort` (`name`
or `set_at`) with `dir`. Lens, filter and sort changes push history entries; a malformed value is dropped by
`validateSearch`.

## What is not here, and why

- **Pagination.** The page reads the whole list (the server can page it, section 3), so the table is a bounded scroll region
  (`scroll="self"`, virtualised above 200 rows), not a paged table.
- **Setting a decision here.** Quarantining or blocking starts from a package page (it needs a package and a version); the
  empty state links to Search. This adds no upstream traffic (a local decision).
- **A reason on Clear against an older server.** It takes none, so the Reason field is only offered when the list's `meta`
  advertises the newer API (section 3); the audit log still records who and when.
- **"Ask for more information".** There is no such endpoint.
- **Evidence, diff, upstream, tenant, age in quarantine.** Not in the response.

## 3. The server's governance API (enterprise/artifactgovernance)

All additive: with none of the new parameters the list is the original `{data: [...]}` of every manual decision, plus a `meta`.

- **`GET /tenants/{t}/artifacts/governance`**
  - Filters: `decision` (`block`, `quarantine`, `allow`), `ecosystem`, `set_by` (user ids and the word `automated`), each a
    comma list or repeated (the convention of `GET .../packages`' `ecosystem`); `q` (case-insensitive substring of name or
    reason; LIKE characters are literal).
  - Order: `sort` = `set_at` (default) or `name`, `dir` = `asc` or `desc` (default `desc`; `order` is accepted as an alias,
    contributing/api.md names it so). Ties break on the row id, so the order is total.
  - Paging: rows are only truncated when `limit` (default 50 once paging, max 200) or `cursor` is sent, with the opaque keyset
    cursor in `meta.next_cursor`; the cursor is bound to the sort it was made under (another sort answers 400 `invalid
cursor`). Filters or sort alone return every match.
  - `meta`, always: `total` (all rows matching the filters, whatever the cursor and limit), `has_more`, `next_cursor`,
    `batch: true` (the batch route exists: the capability the web app detects; an older server sends no `meta`).
  - A bad `decision`, `set_by`, `sort` or `dir` is 422 `validation_error` with the field named.
  - A cheap count: `?decision=quarantine&limit=1` and read `meta.total` (what the shell does).
  - A row adds `set_by_id` (the same value as `set_by`, the setter's user id) and `set_by_name` (their email, the only display
    name a user has). Both are absent when nobody set it. Limitation: a deleted user's rows lose `set_by`
    (`ON DELETE SET NULL`), so they read as not recorded; a `POST` response has no `set_by_name`.
- **`DELETE ...?ecosystem&name&version?&reason?`**: `reason` is optional (query, or a JSON body `{"reason"}` if the query one
  is absent; max 1000 characters, else 422) and becomes the audit event's detail. Without it nothing changes.
- **`POST /tenants/{t}/artifacts/governance/batch`** `{entries: [{action: "set" | "clear", ecosystem, name, version?,
decision?, reason?}]}`, 1 to 200 entries, `governance:write` like the single routes (the entitlement check is in the fetch
  path, not on these routes, for the single and the batch alike). Every entry is validated first: any fault is a 422 listing
  each as `entries[i].field` and **nothing is applied**. Otherwise all run in one transaction (all or nothing; a 500 changed
  nothing; a `clear` of a row that is not there is not an error) and the answer is `{data: [{index, action, ecosystem, name,
version?, status: "applied", override?}]}`. One audit event per entry (`artifact.<decision>` or
  `artifact.governance_clear`, the entry's reason as the detail), and the gateway cache is invalidated per entry after the
  commit.

The web app uses: `meta.total` for the menu, `meta.batch` to choose the batch route and to offer the Reason on Clear (single
and bulk), `set_by_id` and `set_by_name` for the Set by column, filter and chips, and `DELETE ...&reason=`. An older server
has none of these: the list has no `meta`, so Clear has no Reason field, bulk actions are one call per row with the
partial-failure behavior, and the menu counts the list.

## Files

`governance.tsx` (gating and page), `queue.tsx` (lens, filters, table, bulk), `columns.tsx`, `row-detail.tsx`,
`row-dialogs.tsx` (single Clear and Block), `bulk.ts` (bulk actions, `perform`, Undo), `governance-state.ts` (URL search,
filtering, sort), `governance.messages.ts` (all copy); `lib/queries/governance.ts` (list, batch capability, writes) and the
menu count in `lib/queries/shell.ts`. The shared `confirm-dialog` has a `fields` slot, and `filter-bulk` has `confirmFields`
and an action's `confirm` flag (always confirm, whatever the count; its title and label name the selected count). Tests:
`governance-state.test.ts`, `governance.test.tsx` (mocked API: load, lens, filters, single and bulk actions, undo, failures,
read only, locked, no permission, error and retry, axe, plus an older server without `meta` and a newer one with the batch
route, the reason and the people); `e2e/app/governance.spec.ts` with `e2e/app/fixtures/governance.ts` (mocked API; `batch:
true` is the newer server, the default is the older one).
