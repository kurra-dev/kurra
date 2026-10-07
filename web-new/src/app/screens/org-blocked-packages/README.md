# Organization blocked packages page (`/organization/blocked`)

Organization > Blocked packages: every package version a gate refused in any tenant of the organization, as one
read-only ledger. The tenant-level screen (`screens/blocked-packages/`, Compliance > Blocked packages) is where entries
are acted on. Route: `routes/_authenticated.organization.blocked.tsx` (`validateSearch` = `validateOrgBlockedSearch`,
guard `requirePermission(..., "org_security:read", "organization.blocked")`). `OrgBlockedPackages` takes plain props
(`search`, `onSearchChange`), so it tests without a router. Nav: `organization.blocked` in `layout/nav.ts`, between
Activity and Background jobs, gated on `org_security:read` (organization owner and auditor).

## Layout

Same as the tenant screen, reusing its columns (`useBlockedColumns(zone, tenantNames)` adds a Tenant column after
Package), decision pill, messages and filters: Page header > toolbar (name search, Status, Tenant, Gate, Decision and
Ecosystem filters, Refresh, applied chips) > ledger (cursor pagination). A row opens a read-only drawer.

The Tenant column and filter use the organization's tenants (`useOrgTenantList`, needs `org_tenants:read`). Without that
permission, or while it loads, a tenant shows as its id and the Tenant filter is hidden. Once the tenants are known, a
`tenant` id in the URL that is not one of them is dropped before the request (the server answers 422 for it).

## Data

`GET /api/v1/organizations/{org}/security/blocked-artifacts?status&gate&decision&ecosystem&tenant&q&cursor&limit`
(comma lists, newest refusal first). Query: `lib/queries/org-blocked-artifacts.ts`, keyed under
`["org-blocked-artifacts", orgID]`. Each entry carries `tenant_id`. There is no org-level get, re-check or exception
endpoint, so the drawer is built from the row (`EntryDetail`, no actions) and shows only while its entry is on the
current page; a stale `entry` id opens nothing.

## URL

The tenant screen's params (`status`, `gate`, `decision`, `ecosystem`, `q`, `after`, `limit`, `entry`) plus `tenant`
(comma list of tenant ids). With no `status` the page shows active blocks only (not counted as an applied filter). A
filter, search or page-size change drops `after`. Pure logic is in `org-blocked-state.ts`.
