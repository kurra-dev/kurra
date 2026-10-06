# Tenants page (`/organization/tenants`)

Route: `routes/_authenticated.organization.tenants.tsx` (search params `q`, `sort`, `dir`, `tenant`, `new`, `rename`, `grant`). Nav item
`organization.tenants` (`implemented: true`), section Organization, label "Tenants", permission `org_tenants:read`, count = the tenants of the
organization. No route guard: a direct visit without the key shows the page's own no-access state.

## Functional requirements

Sources: the old page `web/src/screens/tenants.tsx` and the per-tenant page it linked to (`web/src/screens/tenant-settings.tsx`), with
`web/src/lib/queries/org-tenants.ts`, `web/src/lib/slug.ts` and `web/src/components/org-member-picker.tsx`; and the current backend:
`internal/api/admin.go` (`listOrgTenantsHandler`, `createOrgTenantHandler`, `getEntitlementsHandler`), `internal/api/tenants.go`
(`updateOrgTenantHandler`, `deleteOrgTenantHandler`, `listOrgMembersHandler`, `grantOrgTenantMemberHandler`),
`internal/api/tenant_sessions.go` (`listMyTenantsInOrgHandler`, `createTenantSessionHandler`), `internal/api/router.go` (the route table),
`internal/tenancy` (`Tenant`, `ListTenantsForOrg`, `DeleteTenant`), `internal/org` (`Organization.MaxTenants`) and
`internal/audit/actions.go`.

### What a tenant is

A **tenant** is one workspace inside an organization: its own registries, upstream credentials, members, tokens, bucket and settings. People
get a role per tenant; organization roles (owner, auditor, viewer) sit above the tenants and are the only way to see or manage this list. A
person works in exactly one tenant at a time, the **current tenant** (`/me` `tenant`), and switches between the ones they have an account in.

The record (`tenancy.Tenant`, the whole list entry): `id`, `organization_id`, `name`, `slug`, `max_upstreams` (the tenant's mirror limit,
not shown), `created_at`, and `settings` (the tenant's own raw settings map, only when set; not shown here, it is the tenant's own Settings).
**Not in the API**: member counts, registry counts, last activity, created by, a deleted marker (a deleted tenant is simply gone from every
list). The members count column is derived from `GET .../members` (below), which is why it can be missing.

### Endpoints and gates

- `GET /organizations/{o}/tenants` (`org_tenants:read`): every live tenant of the organization, whether or not the caller has an account in
  it, cursor pagination ordered by `(name, id)` (`limit` default 50, at most 200). The page reads every page (200 at a time).
- `POST /organizations/{o}/tenants` (`org_tenants:write`, audited `tenant.create`): body `{name, slug}`. **The server derives nothing**: it
  stores the slug it is given, and does not validate the name (an empty name is accepted). The slug is **unique among live tenants and
  immutable**, and a collision is a plain `500` (the store does not translate a unique violation), so the client derives the slug from the name
  (lower case, runs of other characters become `-`, trimmed, at most 40 characters, or `tenant` when nothing is left) and **always adds a random
  8 hex suffix**, as the old page and `internal/githubauth` do. `403 quota_exceeded` ("organization has reached its tenant limit (N)") when
  the count of live tenants is at the limit. Seeds the tenant's default registries (best effort). **Creates no membership**: the creator has no
  account in the new tenant and cannot switch into it until someone grants one.
- `PUT /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.update`): rename, body `{name}`. `422` (field `name`) when empty,
  `404` when the tenant is gone or belongs to another organization. The slug cannot change.
- `DELETE /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.delete`): a **soft delete** (`deleted_at`): the tenant
  leaves every list, and its bearer tokens and browser sessions stop authenticating on their very next use. Nothing is purged and nothing is
  refused: members, tokens, registries, credentials and the bucket are not blocked on, not cascaded and not restorable from the API or the
  console. **The server does not stop you deleting your own current tenant** (your session then dies on its next request; the old page allowed
  it and signed you out). `404` when already gone. A deleted tenant frees its slug and its place in the tenant limit.
- `GET /organizations/{o}/members` (`org_tenants:read`): one entry per email with a `{tenant_id, tenant_name, user_id, role}` per tenant account.
  The page counts entries per tenant for the Members column and the delete consequences, and picks who can be given access.
- `POST /organizations/{o}/tenants/{t}/members` (`org_tenants:write`, audited `tenant.member.grant`): `{email, role}`: creates the account in the
  organization when the email has none, then grants the role in that tenant, or changes it (upsert). A system role, or a custom role of that
  tenant, else `422` (field `role`); `422` (field `email`) when empty. This is the only way to put someone into a tenant you are not in.
- `GET /organizations/{o}/tenants/mine` (no key): the tenants the caller has an account in, i.e. the ones they can switch to (the shell's
  switcher uses it). `POST /tenants/{t}/sessions` (browser session only): re-scopes the session to that tenant, `403` when there is no account
  there. Every cached query is tenant scoped, so the page reloads after a switch (as the scope switcher and Terraform authorize do).
- Quota: `GET /organizations/{o}/entitlements` (`entitlements:read`, held by every organization role) answers `max_tenants`, the licensed
  limit (`0` means no override), and `GET /organizations` (no key) answers the organization's own `max_tenants`. **The effective limit is
  the licensed one when above zero, else the organization's own, and zero means unlimited** (`createOrgTenantHandler`). The page shows
  "N of M tenants" from the count it read and that limit.

### Rules the server enforces, and the ones it does not

- Enforced: the permission on each route; organization scope (a tenant of another organization is a `404`); the tenant limit on create
  (`403 quota_exceeded`); slug uniqueness (as a `500`); a non-empty name on rename.
- **Not enforced** (so the page does it): a name on create, a name length, **any protection of the current tenant on delete**, any minimum
  number of tenants, any check that a delete is safe.
- Page rules: Add is unavailable at the limit with the reason (the server's `403` is still handled in the dialog); the **current tenant cannot be
  deleted from the page** (a guard of this page, not of the server: ending your own session mid-task by deleting the tenant you are standing in
  is never what someone wants; the reason says to switch to another tenant first); you can only switch into a tenant you have an account in
  (from `tenants/mine`); the current tenant has no switch.

### Views and actions the page has

1. **Ledger** of tenants: Name (a link that opens the inspector, with a **Current** tag on the tenant you are working in), Slug (mono), Members
   (accounts in the tenant, from the people list; "Not available" text when that list could not be read), Created (shared timestamp), row menu
   (Open details, Copy slug, Rename, Switch to this tenant, Give access, Delete tenant). Search (name and slug, client side: the whole list is
   loaded) and sort by name (default), slug, created, members, in the URL. "N of M tenants" chip in the header when a limit applies; a refresh
   action in the toolbar.
2. **Inspector** (`?tenant=<id>`): name, slug with copy, id with copy, created, members count and the **current** state; the quota context
   ("N of M tenants in the organization"); a **room for what comes next** (sections are a description list, so organization-level sections such
   as the group-to-tenant mapping of single sign-on can be added without changing the layout). Footer: Delete tenant, Switch to this tenant, Give
   access, Rename (wrapping, no Close button; the header X closes, as does a press outside).
3. **Add tenant** (`?new=add`): a dialog with the name only (one field). The slug is derived. On success the tenant's inspector opens (with
   "Give access" and "Switch" in view, because the creator has no account in it yet). Server refusals land in the dialog: `403 quota_exceeded`
   in the dialog, any other failure as the failure line (a slug collision, which the random suffix makes astronomically unlikely, is a `500`).
4. **Rename** (`?rename=<id>`): a dialog with the name (the slug stays, said in the help). Unchanged is refused before sending.
5. **Give access** (`?grant=<id>`): a dialog with two fields: the person (an existing organization member without an account in that tenant,
   by email) and their role in that tenant (the five system roles, least access first). The old page offered this right after create and on
   the tenant's own page; it is the only way for an organization owner to get into a new tenant. People who are new to the organization are
   invited from the tenant's own Members page, not here (the endpoint would accept any email, but this page does not invite strangers).
6. **Switch to this tenant**: from the row menu or the inspector. Re-scopes the session and reloads the page. Unavailable for the current
   tenant (already here) and for a tenant without an account (with the reason: give access first).
7. **Delete tenant**: a confirmation with a typed name. It states what the server really does: the tenant is removed from the organization, its
   sessions and tokens stop working at once, its members lose access (the count, when known), the tenant's registries, credentials and bucket
   are no longer reachable and **cannot be restored from kurra** (a soft delete that nothing in the API or console can undo), and the slug and
   the place in the tenant limit are freed. The current tenant has no delete: the action is unavailable with the reason. `404` closes the
   dialog as already done.
8. **Gates**: no `org_tenants:read` (or a `403`) is the no-access state. Add, Rename, Give access and Delete need `org_tenants:write`: unavailable
   with the permission named, never hidden. Switch needs nothing beyond an account in the target tenant.
9. **States**: loading, error with Retry, first run (an organization always has the tenant it was created with, so it is rare: an Add action),
   no match (clear search), forbidden, members unavailable (the column says so, with a warning), a link to a tenant that is gone ("That
   tenant isn't in this organization"), the limit reached.

### Audit

The server records `tenant.create` (name and slug), `tenant.update` (renamed to), `tenant.delete` and `tenant.member.grant`, each with the
actor. The confirmations end with "Recorded in the audit log". The page does not link to Activity today.

### Kept, changed, dropped against the old page

- Kept: the list with name, slug and the Current tag; create by name with a derived slug; the quota handling; rename; delete with a typed name;
  switch into a tenant; give an existing organization member access to a tenant; the permission gates.
- Changed: **one page, not two** (the old per-tenant "Settings" page held rename, delete, members and bucket; here a row opens an inspector
  with the tenant facts and its actions, and tenant-scoped settings stay where they live, in the current tenant's own pages); rename and delete
  are actions, not a form; a members column and a "N of M tenants" chip are new; the delete confirmation now says what actually happens and
  **blocks the current tenant** instead of signing you out; granting access is a dialog (person and role), not an inline list with per-row
  pickers; the name field now validates (required, at most 80) because the server does not.
- Dropped: the **raw JSON tenant settings editor and the per-ecosystem toggles** (tenant settings, which are tenant-scoped and belong to the
  tenant's own Settings page; the unmerged settings read `GET /tenants/{id}/settings?include=own` is not used here), the **bucket section**
  (tenant-scoped; it lives on Storage), and bulk anything (the API has none).

## Page layout and rules

- Header: title, "N of M tenants" chip (when a limit applies), description naming the organization, primary **Add tenant**. At first run the
  empty state carries the primary and the header's steps back to secondary (EMP-02).
- Toolbar (compact, sticky): search, Refresh. Ledger: `scroll="self"` with a bounded height and `isolate`, a sticky header, 44px touch targets
  (G-21), compact density (G-20), one announcer for the result count.
- Overlays are URL search params (a pathname change would close them): the inspector is a non-modal inspector drawer that closes on an outside
  press; dialogs follow the create-edit and confirm patterns (CEF-01: five fields at most; destructive confirm with the typed name).

## Tests

`tenants-model.test.ts` (slug derivation, validation, limit, counts, filter and sort), `tenants.test.tsx` (list, search, create with its
failures, quota, rename, give access, switch, delete and every refusal, current-tenant protection, gates, error and empty states, axe),
`tenants.pseudo.test.tsx` (every string comes from the catalog). Mocked e2e: `e2e/app/tenants.spec.ts` with `e2e/app/fixtures/tenants.ts`.
