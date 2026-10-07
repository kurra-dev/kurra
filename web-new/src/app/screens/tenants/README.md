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
**Not in the API**: last activity, created by.

**Two server generations.** A newer server (this branch's Go changes) adds `member_count`, `registry_count` and `token_count` to every list
entry, `meta.total` to the list, `include_deleted`, a derived slug and `grant_creator` on create, the restore route and a `409` for deleting your
own current tenant. An older server has none of that. The page tells them apart **from the first list response: `meta.total` present means
newer** (`serverDerivesSlug` in `tenants-model.ts`). Until that response has arrived, and always against an older server, the page behaves as it
did before: it derives the slug itself, derives member counts from `GET .../members`, offers no "Add me as" field, no Registries column, no
removed-tenant filter and no Restore, and the delete confirmation says nothing can bring the tenant back. A newer server accepts the slug the
page sends when it is sent early, so the detection can only err toward the old behaviour.

### Endpoints and gates

- `GET /organizations/{o}/tenants` (`org_tenants:read`): every live tenant of the organization, whether or not the caller has an account in
  it, cursor pagination ordered by `(name, id)` (`limit` default 50, at most 200). The page reads every page (200 at a time). A newer server
  adds `member_count`, `registry_count` (registries that are not removed) and `token_count` (live, unexpired tokens) per tenant, computed in one
  grouped query, and `meta.total` (the tenants the request lists across all pages). `include_deleted=true` adds removed tenants, each with
  `deleted_at`; the page reads that as a second list only while "Show removed" is on, so toggling it never blanks the live list. The shell's menu
  count reads `meta.total` (or, from an older server, counts pages) through `lib/queries/org-tenants-api.ts`, which both the menu and this page
  import (the writes in `lib/queries/org-tenants.ts` import the shell's keys, so the shared reader lives apart to avoid an import cycle).
- `POST /organizations/{o}/tenants` (`org_tenants:write`, audited `tenant.create`): body `{name, slug?, grant_creator?}`. **Older server**: it
  derives nothing, stores the slug it is given, does not validate the name, and a slug collision is a plain `500`, so the client derives the
  slug from the name (lower case, runs of other characters become `-`, trimmed, at most 40 characters, or `tenant` when nothing is left) and
  **always adds a random 8 hex suffix**, as the old page and `internal/githubauth` do. **Newer server**: the name is trimmed, required and at
  most 80 characters (`422`, field `name`); `slug` may be omitted (the server derives it with the same rule and suffix, now shared as
  `tenancy.DeriveSlug`) and, when given, must be lower case letters, digits and inner hyphens, at most 63 (`422`, field `slug`); a slug in use
  is `409 conflict` (field `slug`). The page sends the name only (plus `grant_creator`) to a newer server. `grant_creator` is a system role the
  caller is added with in the same request; the caller may only grant a role whose permissions they hold (`403 permission_escalation`) and it
  counts against the seat limit (`403 quota_exceeded`); on any failure no tenant is created. The response carries `creator_role` when honoured.
  `403 quota_exceeded` ("organization has reached its tenant limit (N)") when the count of live tenants is at the limit. Seeds the tenant's
  default registries (best effort). **Without `grant_creator` it creates no membership**: the creator has no account in the new tenant and
  cannot switch into it until someone grants one.
- `PUT /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.update`): rename, body `{name}`. `422` (field `name`) when empty
  (a newer server also trims it and refuses more than 80 characters), `404` when the tenant is gone or belongs to another organization. The
  slug cannot change.
- `DELETE /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.delete`): a **soft delete** (`deleted_at`): the tenant
  leaves every list, and its bearer tokens and browser sessions stop authenticating on their very next use. Nothing is purged: members,
  tokens, registries, credentials and the bucket are kept as rows, not cascaded. **An older server does not stop you deleting your own current
  tenant** (your session then dies on its next request; the old page allowed it and signed you out) and has no way to restore. A newer server
  answers `409 conflict` (field `tenant_id`) for the tenant the caller's session or token is working in, whatever the caller type; a principal
  with no tenant binding may delete any tenant. `404` when already gone. A deleted tenant frees its slug and its place in the tenant limit.
- `POST /organizations/{o}/tenants/{t}/restore` (newer server; `org_tenants:write`, audited `tenant.restore`): brings a removed tenant back with
  its registries, artifacts and settings. Removed tenants are kept indefinitely (there is no purge yet). **Access is not restored**: its tokens
  and sessions are revoked and its memberships and pending invites removed in the same transaction. Optional body `{grant_creator}` adds the
  caller back (all or nothing). `404` for an unknown, other-organization or not-removed tenant, `409` (field `slug`) when another live tenant
  has taken the slug, `403 quota_exceeded` past the tenant limit.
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

- Enforced: the permission on each route; organization scope (a tenant of another organization is a `404`); the tenant limit on create and
  restore (`403 quota_exceeded`); a non-empty name on rename; on a newer server also the name bounds, the slug format, slug uniqueness (`409`)
  and the current-tenant guard on delete.
- **Not enforced by an older server** (so the page does it): a name on create, a name length, **any protection of the current tenant on delete**,
  slug uniqueness as anything but a `500`, any minimum number of tenants, any check that a delete is safe.
- Page rules: Add is unavailable at the limit with the reason (the server's `403` is still handled in the dialog); the **current tenant cannot be
  deleted from the page** (the page's own guard, kept even though a newer server now refuses too: the action is unavailable with the reason to
  switch to another tenant first, and a server `409` that still gets through, say from a stale view, is shown with the same words); you can
  only switch into a tenant you have an account in (from `tenants/mine`); the current tenant has no switch; removed tenants do not count toward
  "N of M tenants".
- **Add me as** (newer server, `org_tenants:write`, a person rather than a machine token): a select of "Don't add me" and the roles the person
  may grant. With the roles list readable (`roles:read`; that route exists only on some builds) it is the system roles whose permissions the
  person holds, as the server's escalation rule would judge; without it, the holder of the system admin role (exempt from the rule) gets all
  five and anyone else none. The server remains the judge: a refusal is shown in the dialog.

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
3. **Add tenant** (`?new=add`): a dialog with the name (one field), and on a newer server "Add me as" (two). The slug is derived by the server,
   or by this page for an older one. On success the tenant's inspector opens (with "Give access" and "Switch" in view when the creator did not
   add themselves). Server refusals land in the dialog: `403 quota_exceeded` (tenant limit, or the seat limit for "Add me as"), a `409` slug
   conflict as "try again", any other failure as the failure line.
4. **Rename** (`?rename=<id>`): a dialog with the name (the slug stays, said in the help). Unchanged is refused before sending.
5. **Give access** (`?grant=<id>`): a dialog with two fields: the person (an existing organization member without an account in that tenant,
   by email) and their role in that tenant (the five system roles, least access first). The old page offered this right after create and on
   the tenant's own page; it is the only way for an organization owner to get into a new tenant. People who are new to the organization are
   invited from the tenant's own Members page, not here (the endpoint would accept any email, but this page does not invite strangers).
6. **Switch to this tenant**: from the row menu or the inspector. Re-scopes the session and reloads the page. Unavailable for the current
   tenant (already here) and for a tenant without an account (with the reason: give access first).
7. **Delete tenant**: a confirmation with a typed name. It states what the server really does: the tenant is removed from the organization, its
   sessions and tokens stop working at once, its members lose access (the count, when known), the tenant's registries, credentials and bucket
   are no longer reachable, and the slug and the place in the tenant limit are freed. Against an older server it says they **cannot be
   restored from kurra**; against a newer one it says the tenant can be restored by an organization owner, without anyone's access. The
   current tenant has no delete: the action is unavailable with the reason. `404` closes the dialog as already done.
   7a. **Show removed** (newer server): a toolbar filter, `?removed=show`, with an applied chip. Removed tenants are listed after the live ones'
   names (same order), tagged **Removed** and ghosted, with `deleted_at` in the inspector. Their row menu and inspector offer only Restore.
   7b. **Restore tenant** (`?restore=<id>`, newer server): a dialog saying what comes back (the tenant, registries and settings) and what does not
   (tokens stay revoked, members are removed: nobody has access until it is granted again) and that it counts toward the tenant limit again;
   optionally "Add me as". On success the tenant's inspector opens. `404`, `409` (slug reused) and `403 quota_exceeded` are said in the dialog.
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
`tenants.newer.test.tsx` (a newer server: counts, name-only create, Add me as, the 409, removed tenants and restore; the default stub in
`tenants-stub.ts` is the older server, `newer: true` the newer one), `tenants.pseudo.test.tsx` (every string comes from the catalog),
`lib/queries/org-tenants-api.test.ts` (the shared reader and the menu count). Mocked e2e: `e2e/app/tenants.spec.ts` with
`e2e/app/fixtures/tenants.ts` (`newer: true` for the newer server; the shell fixture's owner persona holds `org_tenants:write`, as the real
owner role does).
