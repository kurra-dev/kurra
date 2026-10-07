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
| Drawer      | `drawer` inspector, `description-list`, `link` (external) for advisory ids                     |
| Unavailable | `empty-state` `no-permission`; empty and filtered-empty through the table's `empty`            |

Columns: Package (ecosystem tile and `name@version`, or `name (file)` when there is no version), Gate, Decision (block is
the blocked verdict, quarantine the quarantined one, with the gate as its reason), Status (subtle badge), Last blocked,
Blocked pulls (the exact `block_count`: refused downloads of the version), and a last Actions column. The drawer also
shows "Hidden from listings" (`hidden_count`: times a package listing left the version out, so clients picked another).

The table's `onRowActivate` fires on Enter only, never on a click, so a click needs a real control. The Package cell is
a link to the package browser (a plain click navigates through the router, a modified one opens a new tab). The row
menu has View details (opens the drawer), Re-check now, Add exception, Remove exception (opens the
drawer, which holds the fetched exception) and Block this version. Which items show is `rowActions` in
`blocked-logic.ts`; Block (an active quarantine only) opens a confirmation with a required reason and POSTs
`decision: "block"` to `.../artifacts/governance`, omitting the version when the entry has none (then every version is
blocked). The drawer footer offers the same Block button; it has no Close button (the drawer's own close, Escape and an
outside click close it).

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

With no `status` the page shows every status; that default is not counted as an applied filter and has no chip.
Emptying the Status filter means "any status", which is the same default. Clear all returns to the default view.

## Exceptions

A false positive is let through with an exception, an `allow` override on the governance API
(`lib/queries/governance-exceptions.ts`; pure logic in `exception-logic.ts`, dialogs in `exception-dialogs.tsx`).
The drawer footer offers, only with `governance:write`:

- **Add exception** (status active; every gate): a form with Applies to
  (this version, or every version; the whole package when the entry has no version), Checks covered (only this check,
  or all; the narrow scopes are advisory, license, min_age and reputation, so governance and advisory_unavailable only
  offer "all"; "all" also covers release age and reputation), for an advisory exception a switch to accept only the
  listed advisories (all checked; off accepts any and omits `accepted_advisory_ids`), Expires (never, 30 days, 90 days
  default, 1 year, a custom number of days from 1 to 3650, or a custom date that must be in the future) and a required
  reason (at most 1000 characters). Each advisory shows as its id (a new-tab link when the server gave a url) plus its
  title and severity; the dialog fetches the entry detail for the `references`, and shows bare ids until it loads.
  `POST .../artifacts/governance`; a 422's `details` show inline on the matching field.
- **Remove exception** (status excepted): the covering exception is read with
  `GET .../artifacts/governance?q=<name>&decision=allow&ecosystem=` and matched to the entry (its exact version, else
  the whole-package row) and shown under "Exception" (reason, applies to, checks, accepted advisories, expiry, who and
  when). Remove asks for an optional reason, then `DELETE .../artifacts/governance` with the exception's own version.
- A gate this app does not know cannot be excepted: the footer shows a muted note instead.

The server flips matching entries to excepted (or back to active), so each write only invalidates the blocked-artifacts,
governance and artifact queries. Excepted rows show an outline "Excepted" badge in the table.

## Re-check

"Re-check now" (governance:write; active or excepted entries on governance, advisory, advisory_unavailable, license and
reputation; `recheckSupported`) calls
`POST .../blocked-artifacts/{id}/recheck`, which re-runs the refusing gate against current advisories, policy and
overrides and returns the entry with its new status: resolved, excepted or active. A 502 means the advisory data could
not be read. The same re-check runs hourly (`blockindex.recheck`), and entries resolved more than 30 days ago are pruned
daily (`blockindex.prune`).

Release-age (min_age) entries have no re-check (the server answers 422): they resolve by themselves, hourly, once their
`available_at` passes. While active the drawer shows "Clears the release-age policy" with that time and the note
"Resolves automatically once it clears."

## Drawer link and listings

The drawer's "View package" link opens the package browser (`/packages?ecosystem&name&version`) for the entry's package;
the browser handles a package that was never cached. The entry JSON carries `tenant_id` (always) and `available_at`.
Versions refused by the governance, advisory and license gates are also hidden from package listings (such as an npm
packument), so a blocked version does not show up in a client's version list.

## Gates

`blocked-packages.messages.ts` names each gate and gives the drawer's one-line explanation: governance (manual
decision), advisory, advisory_unavailable (the check failed and the tenant fails closed), license, reputation and
min_age. A gate the app does not know shows as the server sent it. Pure helpers (`referenceViews`, `packageIdentity`)
are in `blocked-logic.ts`: the single-entry response's `references` (id, title, severity, url) describe each reference id;
a reference with a web url links out in a new tab, one without shows id and title as text.
