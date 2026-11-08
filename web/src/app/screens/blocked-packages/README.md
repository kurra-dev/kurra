# Blocked packages page (`/compliance/blocked`)

Compliance > Blocked packages: the package versions kurra refuses to serve (including ones never cached because the
refusal stopped the first pull), the exceptions that let some through, and the blocks people set by hand. A package is
blocked or it is not; there is no in-between state. Route: `routes/_authenticated.compliance.blocked.tsx`
(`validateSearch` = `validateBlockedSearch`, guard `requirePermission(..., "governance:read", "compliance.blocked")`).
`BlockedPackages` takes plain props (`search`, `onSearchChange`), so it tests without a router. Nav:
`compliance.blocked` in `layout/nav.ts`, right after Security advisories, gated on `governance:read`.

## Layout

Page header (title, description, primary action **Block a package**) > view switch (`segmented-control`) > the view.

| Element     | Component                                                                                  |
| ----------- | ------------------------------------------------------------------------------------------ |
| Header      | `page-header` (list variant) with `PageHeaderActions`                                      |
| Views       | `segmented-control`: Blocked, Exceptions, Manual blocks, History                           |
| Ledger      | `toolbar` (search, Gate, Ecosystem, Refresh, applied chips), `table` ledger, `pagination`  |
| Overrides   | `filter-bulk` (toolbar, bulk bar), `table` ledger                                          |
| Drawer      | `drawer` inspector, `description-list`, `link` (external) for advisory ids                 |
| Unavailable | `empty-state` `no-permission` and `locked`; empty and filtered-empty through table `empty` |

Files: `blocked-packages.tsx` (header, switch, gating), `ledger-view.tsx` (Blocked and History), `overrides-view.tsx`
(Exceptions and Manual blocks), `columns.tsx` / `override-columns.tsx`, `entry-drawer.tsx`, `exception-dialogs.tsx` (add
or remove an exception, block a package), `override-dialogs.tsx` (clear a manual block), `override-bulk.ts`,
`blocked-state.ts` and `override-state.ts` (URL and filter logic), `*.messages.ts` (copy).

## Views

`view` in the URL; Blocked is the default and has no param.

- **Blocked** (`status=active`): the ledger of versions refused now. Columns: Package (ecosystem tile and `name@version`,
  or `name (file)` when there is no version), Gate, Status, Last blocked, Blocked pulls (the exact `block_count`) and an
  Actions menu.
- **Exceptions**: governance overrides with decision `allow`. Columns: Package, Version ("All versions" when absent),
  Checks covered (scope), Accepted advisories, Expires, Reason, Set by, Date set. Row menu: View package, Remove exception
  (confirmation with an optional reason).
- **Manual blocks**: governance overrides with decision `block`. Same columns without the exception-only ones. Row menu:
  View package, Clear (confirmation with an optional reason, success toast with Undo). A block with no person recorded
  as setting it has no Clear. With `governance:write` rows have checkboxes and a bulk **Clear** (one atomic request to the batch
  route; Undo sets the blocks again).
- **History** (`status=resolved,excepted`): the ledger of blocks that no longer apply.

Exceptions and Manual blocks read the whole override list (`GET .../artifacts/governance?decision=allow|block`) and filter
client side: search (name, version, reason, who set it, ecosystem), Ecosystem, Set by (people, plus "Not recorded"). They
are sorted newest first. The ledger views page with a cursor and filter server side (search, Gate, Ecosystem).

Entries and overrides name a package by its plain `ecosystem` plus `hosted` (true for one published to a hosted
registry). A hosted package and the mirrors' package of the same name are different rows (the override row id includes
`hosted`), and a hosted row says "Hosted" after its name, as the package browser's results do. The Ecosystem filter
covers both, on the server for the ledger and on the client for the overrides. Every write about an entry or a row
(exception, block, clear, the batch's entries) sends `hosted: true` for a hosted package (`hosted=true` on a DELETE).

The table's `onRowActivate` fires on Enter only, never on a click, so a click needs a real control. The Package cell is
a link to the package browser (a plain click navigates through the router, a modified one opens a new tab).

## Block a package

The header action (needs `governance:write` and the `artifact_governance` entitlement; unavailable with a reason on a
plan without it) opens a form: Ecosystem, Package name, optional Version (empty blocks every version) and a required
Reason (at most 1000 characters). It POSTs `decision: "block"` to `.../artifacts/governance` and refreshes the ledger and
override lists. A 422's `details` show inline on the matching field. The form blocks the mirrors' package of that name;
it has no way to name a hosted one.

## Data

`GET /api/v1/tenants/{tenant}/security/blocked-artifacts?status&gate&ecosystem&q&cursor&limit` (comma lists, newest
refusal first) and `GET .../blocked-artifacts/{id}` (`internal/api/blocked_artifacts.go`). Every entry is a block, so there
is no decision field. Queries: `lib/queries/blocked-artifacts.ts`, keyed under `["blocked-artifacts", tenantID]`;
overrides: `lib/queries/governance.ts` (list per decision, set, clear, batch) and `governance-exceptions.ts` (add and
remove an exception, block a package). Types are hand-written in `lib/types-blocked.ts` and `lib/types-shell.ts`. An
unknown status or gate is a 422 and a bad cursor a 400; the URL validation drops unknown values first, so neither happens
from a link.

## Access

`governance:read` to see the page (the route guard sends a person without it to the no-access page; the screen also shows
its own no-access state on a 403). `governance:write` for every action. The `artifact_governance` entitlement gates the
Exceptions and Manual blocks views and the Block a package action: with it off those views show the locked empty state
(also when the list answers 404, as on a build without the routes), while Blocked and History keep working. Nothing is
requested for the overrides before the plan is known.

## URL

`view`, `gate` (ledger), `ecosystem`, `by` (overrides, comma list of user ids; `-` for no one recorded), `q` (name
substring or search text), `after` (cursor), `limit` and `entry` (the open drawer's id). The drawer is URL state, so a link
opens it and Back closes it. Changing the view drops `gate`, `by`, `after` and `entry`. A filter, search or page-size
change drops `after`. The search text commits after a pause and replaces the entry. Clear all returns to the view's
unfiltered list.

## Exceptions

A false positive is let through with an exception, an `allow` override on the governance API (pure logic in
`exception-logic.ts`, dialogs in `exception-dialogs.tsx`). The drawer footer and the Blocked row menu offer, only with
`governance:write`:

- **Add exception** (status active; every gate): a form with Applies to (this version, or every version; the whole
  package when the entry has no version), Checks covered (only this check, or all; the narrow scopes are advisory,
  license, min_age, reputation and signature, so governance and advisory_unavailable only offer "all"; "all" also covers
  release age, reputation and upstream verification), for an advisory exception a switch to accept only the listed advisories (all checked; off accepts any
  and omits `accepted_advisory_ids`), Expires (never, 30 days, 90 days default, 1 year, a custom number of days from 1 to
  3650, or a custom date that must be in the future) and a required reason (at most 1000 characters). Each advisory shows
  as its id (a new-tab link when the server gave a url) plus its title and severity; the dialog fetches the entry detail
  for the `references`, and shows bare ids until it loads. `POST .../artifacts/governance`.
- **Remove exception** (status excepted, or a row of the Exceptions view): the covering exception is read with
  `GET .../artifacts/governance?q=<name>&decision=allow&ecosystem=&hosted=` (hosted `true` or `false`, so only the
  entry's own package's exceptions come back) and matched to the entry (same ecosystem and hosted, its exact version,
  else the whole-package row) and shown under "Exception" in the drawer. Remove asks for an optional reason, then
  `DELETE .../artifacts/governance` with the exception's own version (and `hosted=true` for a hosted package).
- A gate this app does not know cannot be excepted: the footer shows a muted note instead.

The server flips matching entries to excepted (or back to active), so each write invalidates the blocked-artifacts,
governance and artifact queries. Excepted rows show an outline "Excepted" badge in the table.

## Re-check

"Re-check now" (governance:write; active or excepted entries on governance, advisory, advisory_unavailable, license,
reputation and signature; `recheckSupported`) calls `POST .../blocked-artifacts/{id}/recheck`, which re-runs the refusing gate against
current advisories, policy and overrides and returns the entry with its new status: resolved, excepted or active. A 502
means the advisory data could not be read. The same re-check runs hourly (`blockindex.recheck`), and entries resolved more
than 30 days ago are pruned daily (`blockindex.prune`).

Release-age (min_age) entries have no re-check (the server answers 422): they resolve by themselves, hourly, once their
`available_at` passes. While active the drawer shows "Clears the release-age policy" with that time and the note
"Resolves automatically once it clears."

An upstream verification (signature) re-check reads only what kurra kept when the file was cached, and contacts no upstream.
It resolves an entry once the policy no longer requires signatures or the kept record now verifies, marks it excepted
when an exception covers it, and leaves it active while the record still fails. A version refused on its first pull was
never cached, so there is no record to read: the entry stays as it is until the policy is relaxed or a later pull verifies
it, and the re-check answers with the entry unchanged.

## Who blocked and who unblocked

The drawer shows "Blocked by" and, once the entry is no longer active, "Unblocked by" (`ActorFacts` in
`actor-facts.tsx`, logic `blockedBy`/`unblockedBy` in `blocked-logic.ts`). Blocked by is the person who set a manual
block (`blocked_by_name`, else `blocked_by_id`) for the governance gate, and "Policy, automatically" for every other gate.
Unblocked by is the person whose action ended the block or let it through (`resolved_by_name`, else `resolved_by_id`,
which may be a service principal or token reference) with what they did (`resolution`: cleared the block, added an
exception, ran a re-check), or "Automatically" with why (a scheduled re-check, or the release age passing). Entries
recorded or changed before the server kept this say "Not recorded"; nothing is guessed.

## Drawer link and listings

The drawer's "View package" link opens the package browser (`/packages?ecosystem&name&version`, plus `hosted=true` for a
hosted package) for the entry's package;
the browser handles a package that was never cached. The entry JSON carries `tenant_id` (always) and `available_at`.
Versions refused by the governance, advisory and license gates stay in package listings and are refused when
downloaded, with the reason in the response (an npm packument marks them deprecated with it).

## Gates

`blocked-packages.messages.ts` names each gate and gives the drawer's one-line explanation: governance (manual block),
advisory, advisory_unavailable (the check failed and the tenant fails closed), license, reputation, min_age and signature
(shown as "Upstream verification": what the version's registry publishes for it, a signature such as npm's or a checksum
such as Go's, is missing, does not match, or could not be checked; not specific to one ecosystem, and not hidden from
package listings, like release age). A gate the
app does not know shows as the server sent it. Pure helpers (`referenceViews`, `packageIdentity`) are in
`blocked-logic.ts`: the single-entry response's `references` (id, title, severity, url) describe each reference id; a
reference with a web url links out in a new tab, one without shows id and title as text.
