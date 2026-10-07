# Blocked packages page (`/compliance/blocked`)

Compliance > Blocked packages: every package version a gate refused (blocked or quarantined), including ones that were
never cached because the refusal stopped the first pull. Route: `routes/_authenticated.compliance.blocked.tsx`
(`validateSearch` = `validateBlockedSearch`, guard `requirePermission(..., "governance:read", "compliance.blocked")`).
`BlockedPackages` takes plain props (`search`, `onSearchChange`), so it tests without a router. Nav:
`compliance.blocked` in `layout/nav.ts`, right after Security advisories, gated on `governance:read`.

## Layout

Page header > toolbar (name search, Status, Gate, Decision and Ecosystem filters, Refresh, applied chips) > ledger
(cursor pagination in the footer). A row opens an inspector drawer.

| Element     | Component                                                                                      |
| ----------- | ---------------------------------------------------------------------------------------------- |
| Header      | `page-header` (list variant)                                                                   |
| Filter bar  | `toolbar` (sticky), `ToolbarSearch`, four `ToolbarFilter`s with the shared multi-select        |
| Entries     | `table` ledger, `pagination` (cursor, page size), `VerdictPill` (`decision-pill.tsx`), `badge` |
| Drawer      | `drawer` inspector, `description-list`, `link` (external) for GitHub advisory ids              |
| Unavailable | `empty-state` `no-permission`; empty and filtered-empty through the table's `empty`            |

Columns: Package (ecosystem tile and `name@version`, or `name (file)` when there is no version), Gate, Decision (block is
the blocked verdict, quarantine the quarantined one, with the gate as its reason), Status (subtle badge), Last blocked,
Blocked pulls ("About N": the server records a refused pull at most once a minute per artifact and gate).

## Data

`GET /api/v1/tenants/{tenant}/security/blocked-artifacts?status&gate&decision&ecosystem&q&cursor&limit` (comma lists,
newest refusal first) and `GET .../blocked-artifacts/{id}` (`internal/api/blocked_artifacts.go`). Queries:
`lib/queries/blocked-artifacts.ts`, keyed under `["blocked-artifacts", tenantID]`. Types are hand-written in
`lib/types-blocked.ts`. An unknown status, gate or decision is a 422 and a bad cursor a 400; the URL validation drops
unknown values first, so neither happens from a link.

## Access

`governance:read`. The route guard sends a person without it to the no-access page; the screen also shows its own
no-access state on a 403.

## URL

`status`, `gate`, `decision`, `ecosystem` (comma lists), `q` (name substring), `after` (cursor), `limit` and `entry`
(the open drawer's id). The drawer is URL state, so a link opens it and Back closes it. A filter, search or page-size
change drops `after`. The search text commits after a pause and replaces the entry.

With no `status` the page shows active blocks only; that default is not counted as an applied filter and has no chip.
Emptying the Status filter means "any status", written out as all three values (an empty value would fall back to
active). Clear all returns to the default view.

## Gates

`blocked-packages.messages.ts` names each gate and gives the drawer's one-line explanation: governance (manual
decision), advisory, advisory_unavailable (the check failed and the tenant fails closed), license, reputation and
min_age. A gate the app does not know shows as the server sent it. Pure helpers (`referenceHref`, `packageIdentity`)
are in `blocked-logic.ts`: only `GHSA-` ids link out (to github.com/advisories, new tab); other ids are plain text.
