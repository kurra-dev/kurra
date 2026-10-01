# Governance page (`/compliance/governance`)

Compliance > Governance: the tenant's manual artifact overrides as a review queue. Route:
`routes/_authenticated.compliance.governance.tsx` (`validateSearch` = `validateGovernanceSearch`). `Governance` takes plain
props (`search`, `onSearchChange`), so it tests without a router. Nav: `governance` is `implemented` in `layout/nav.ts`, so the
menu, palette and go-to chain link into this app.

## 1. Functional requirements (from `web/src/screens/governance.tsx`, its queries, and the API as the console uses it)

Everything the old page does, so the list can be checked against the new one.

**Data.** `GET /api/v1/tenants/{tenant}/artifacts/governance` returns `{data: GovernanceOverride[]}`: every override of the
tenant, no filters, no cursor, no total. A row is `ecosystem`, `name`, `version?` (absent: every version), `decision`
(`quarantine` | `block`), `reason?`, `set_by?`, `set_at`. It has no id (the identity is ecosystem, name, version).
`POST` the same path sets one (`{ecosystem, name, version?, decision, reason?}`, replaces what was there);
`DELETE ?ecosystem&name&version?` clears one. The routes live in `enterprise/artifactgovernance` (an empty submodule here), so the
shapes come from `web/src/lib/{api,types}.ts` and the package page's own use of them.

**Gates.**

- Entitlement `artifact_governance` (`GET /organizations/{org}/entitlements`): off shows a locked panel (blurred preview, "Not
  included in your current plan", `mailto:sales@kurra.dev` link), never a missing page. Nothing is requested while locked.
- Permission `governance:read` to see the section (the shell hides Compliance without it); `governance:write` for Release and
  Escalate (an auditor sees the list with no working-looking buttons that would 403).

**Views.** Two tabs, **Isolated** (`quarantine`) and **Denylisted** (`block`), each with its count (counts are over the whole
tenant list). One table per tab: Ecosystem (badge), Name (link to the package), Version ("all versions" when absent), Reason
(truncated, full in the tooltip, en dash when none), Set by, Set at (local date time), Actions.

**Actions.**

- Isolated row: **Escalate** (POST `block` carrying the same version and reason, no confirmation, toast) and **Release** (a
  confirmation "will be served again on its next fetch", DELETE, toast).
- Denylisted row: **Release** only (undoing a mistaken denylist). A denylist row with no `set_by` is an automated block (an OSV
  advisory match): it has no manual override to clear, so no checkbox, no Release, and the text "No manual override to clear".
- Bulk (needs write): header and row checkboxes (automated rows excluded), "N selected" bar with **Escalate** (isolated tab only),
  **Release** (confirmation with the count) and Cancel; the selection clears on tab change. Failures are counted ("Released 2 of
  3; 1 failed").
- Success and failure are toasts. Mutations also refresh every open package detail (the detail inlines the verdict) and the list.

**States.** Loading skeleton, empty per tab ("Nothing isolated" / "Nothing denylisted" with a sentence), locked, and (implicitly)
no list error handling at all in web/ (a failed load shows the empty state).

**Also true.** The shell's Governance attention count is the Isolated total (`count: "governance"` in `nav.ts`): the same
query key (`["governance-overrides", tenantId]`) feeds it, so an action here updates the menu.

**What the API offers that the old page did not surface.** `reason` is settable on `POST` (the package page sets it; the queue
only echoed it); the audit log records every change (Organization > Activity); nothing else (no search, sort, paging, per-version
history, or "previous approved version" evidence: none exists in the response).

## 2. The new page

### Layout

Page header (list variant: title, description naming the tenant; no actions) > **lens** (`segmented-control`: Isolated n,
Denylisted n; Isolated is the default and is no URL param) > `filter-bulk` pattern (toolbar: search, Ecosystem, Set by, applied
chips with Clear; the bulk bar replaces the control row while rows are selected) > `table` (ledger, bounded to a scroll region,
sortable Package and Set, expandable row detail).

| Element    | Component                                                                                                           |
| ---------- | ------------------------------------------------------------------------------------------------------------------- |
| Header     | `page-header` (list)                                                                                                |
| Lens       | `segmented-control` with counts                                                                                     |
| Filter bar | `filter-bulk` (`FilterBulkToolbar`: `toolbar` + search, two `multi-select` filters from `screens/activity/filters`) |
| Bulk       | `FilterBulkBar` (`bulk-bar`): Release, Escalate (danger), Clear; Undo toast                                         |
| Table      | `table` ledger, `renderDetail`, `scroll="self"`, selection from `filter-bulk`                                       |
| Verdict    | `verdict-pill` (Isolated or Denylisted glyph and label) with the reason beside it (VDP-04)                          |
| Row action | `button` ghost (Release, Escalate), `confirm-dialog` one-click, `toast` with Undo                                   |
| Times      | `lib/timestamp.tsx` in the person's zone, exact UTC on hover and focus                                              |
| States     | `empty-state` `no-permission`, `locked`; table `empty` (`no-data`, `no-match`), error row with Retry                |

### Decisions (and the rules behind them)

- **A queue table, not the `governance-review` pattern.** `governance-review` (two panes, evidence, diff, Approve and Block with
  a required reason, Undo) is built for deciding one Quarantined version with evidence. The data here is a flat override list: no
  upstream, tenant column, age evidence, previous approved version or diff exists, and **Release cannot record a reason**
  (`DELETE` has no body), so the pattern's mandatory reason (GVR-01) would be collected and thrown away. It would be dishonest
  UI. The two parts of the pattern that do apply are reused: the **verdict pill with its reason** and the **Undo toast for a
  reversible decision** (GVR-03, G-59). The review of a single artifact with its evidence stays on the package page (Trust, Block,
  Quarantine, Escalate and Clear actions there), and every row links to it.
- **Lens, not tabs inside a card.** Two states of one list, switched in place (the counts are the "needs review" figure the nav
  also shows). `segmented-control` has the counts built in. The lens is in the URL (`decision=block`), so a link opens the
  denylist; Isolated, the review queue, is the default.
- **Isolated is oldest first** (the queue reads like a backlog: what waited longest is on top); the denylist is newest first (an
  audit of recent decisions). Both are the default of the `Set` column; clicking a header or the narrow Sort menu changes it
  (`sort`, `dir` in the URL), and changing the lens returns to that lens's default.
- **Filters:** search (name, version, reason, who set it, ecosystem), Ecosystem (the ecosystems present), Set by (people, plus
  "Automated" for entries nobody set). All client side over the one response. `filter-bulk` owns clearing the selection when any of
  them changes (FBA-04). Search commits to the URL after a pause and replaces the history entry, so typing is not a step Back undoes.
- **Selection and bulk.** Release (secondary) and Escalate (danger, isolated lens only). Bulk writes run immediately and finish
  with a toast carrying **Undo** (the exact inverse: Release is set again with its decision and reason, Escalate puts the artifact
  back in isolation; `set_by` becomes the person undoing, since the API stamps the caller). More than 100 matching rows would ask
  for a one-click confirmation (the pattern's rule); in practice the whole list is loaded, so "all matching" is the page. Automated
  denylist entries are counted as skipped, not errors ("1 was skipped: automated decisions have no manual override").
  A partial failure keeps the failed rows selected with Retry.
- **Single-row Release and Escalate keep a confirmation** (as the package page's Clear override and Escalate do, and as the old
  page's Release did): the effect is stated ("is blocked for every client until someone releases it"), one click, and the toast
  carries Undo as well. Escalate carries the existing reason, as before.
- **Automated entries** show "Automated" as the setter, no row action, no way to release (the detail explains why). They are
  selectable (the table cannot disable one row's checkbox) but skipped by bulk Release with a message.
- **Row detail** (expand): the whole reason (clipped in the table), scope (this version or every version), source (manual or
  automated), who and when, and a link to the package page.

### Gating, entitlement, errors

- No `governance:read` (or a 403): `empty-state` `no-permission` with the permission named and the unavailable reason. Nothing is
  requested.
- `artifact_governance` off, or the list answers 404 (the enterprise routes are not in this build): `empty-state` `locked`,
  "Artifact governance isn't in your plan", with a Contact sales link. The list is never requested while the plan says no.
- Entitlements loading or failing: a loading or error table with Retry; nothing is drawn before the plan is known.
- `governance:read` without `write`: the list, filters, detail and links only; no checkbox column, no actions.
- List error: the table's error row with Retry. Mutation errors: the confirmation stays open with the server's message; a bulk
  failure is an inline alert with Retry (and an Undo toast for what did change).
- Empty: per lens, with a "Find a package" link (isolating starts on a package page); filtered empty with Clear filters.

### Announcer

One message, one announcer: toasts announce themselves (success and failure), the bulk bar announces its count, and the page
announces only the filtered count after a lens or filter change (`governance:count`, polite). Nothing is announced on first load.

### Attention count (shell)

`nav.ts` gives the Governance item `count: "governance"` and `buildSections` renders it as the amber attention count (Isolated
overrides only). `queries/shell.ts` fetches it only when the menu is visible, `governance:read` is held and
`artifact_governance` is on. `lib/queries/governance.ts` uses **the same key and fetcher**, so one request serves both, and the
page's writes invalidate that key: releasing the last isolated artifact removes the amber count at once. Verified unchanged:
`nav.test.ts` (attention and zero) and `e2e/app/shell.spec.ts` ("Governance, 2 need review").

### URL

`decision` (`block`; Isolated is the absence), `q`, `eco` and `by` (comma lists; `-` in `by` is Automated), `sort` (`name` or
`set_at`) with `dir`. Lens, filter and sort changes push history entries; a malformed value is dropped by `validateSearch`.

## What is not here, and why

- **Pagination.** The API returns the whole list, so the table is a bounded scroll region (`scroll="self"`, virtualised above 200
  rows) like the Account tables, not a paged table.
- **Creating an override here.** Isolating or denylisting starts from a package page (it needs a package and a version); the empty
  state links to Search. Cost note: this adds no upstream traffic (a local decision), unlike credential writes.
- **A reason on Release.** `DELETE` takes none; the audit log records who and when.
- **"Ask for more information"** (VISUAL_IDENTITY 10.4): there is no such endpoint.
- **Evidence, diff, upstream, tenant, age in quarantine.** Not in the response (see Decisions).

## API gaps and recommendations (no Go change was made)

- `GET .../artifacts/governance` could take `decision`, `ecosystem`, `q` and a cursor (and return a total) so a tenant with
  thousands of overrides does not ship them all to the browser and the shell count does not need the whole list. Today the
  Isolated count is computed client side.
- A reason (and an optional `reason` in `DELETE`'s query) on release would let the audit log hold why something was released;
  then the `governance-review` pattern's mandatory reason would fit.
- `set_by` is a string; an id and display name would let the Set by filter be by person.
- A `DELETE`/`POST` batch route would make bulk actions one request and atomic.

## Files

`governance.tsx` (gating and page), `queue.tsx` (lens, filters, table, bulk), `columns.tsx`, `row-detail.tsx`, `row-dialogs.tsx`
(single Release and Escalate), `bulk.ts` (bulk actions, `perform`, Undo), `governance-state.ts` (URL search, filtering, sort),
`governance.messages.ts` (all copy); `lib/queries/governance.ts`. Tests: `governance-state.test.ts`, `governance.test.tsx` (mocked
API: load, lens, filters, single and bulk actions, undo, failures, read only, locked, no permission, error and retry, axe);
`e2e/app/governance.spec.ts` with `e2e/app/fixtures/governance.ts` (mocked API).
