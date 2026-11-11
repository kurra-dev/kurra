# Tenants page (`/organization/tenants`)

Route: `routes/_authenticated.organization.tenants.tsx` (search params `q`, `sort`, `dir`, `tenant`, `new`, `rename`, `grant`, `restore`, `purge`, `removed`). Nav item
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

The record (`tenancy.Tenant`, the whole list entry): `id`, `organization_id`, `name`, `slug`, `created_at`, and `settings` (the tenant's own raw settings map, only when set; not shown here, it is the tenant's own Settings).
**Not in the API**: last activity, created by.

Every list entry carries `member_count`, `registry_count` and `token_count`, and the list answers `meta.total`, takes `include_deleted`, derives
the slug on create, takes `grant_creator`, restores removed tenants (the restore route) and refuses with `409` to delete your own current tenant.

### Endpoints and gates

- `GET /organizations/{o}/tenants` (`org_tenants:read`): every live tenant of the organization, whether or not the caller has an account in
  it, cursor pagination ordered by `(name, id)` (`limit` default 50, at most 200). The page reads every page (200 at a time). Each tenant
  carries `member_count`, `registry_count` (registries that are not removed) and `token_count` (live, unexpired tokens), computed in one
  grouped query, and the list answers `meta.total` (the tenants the request lists across all pages). `include_deleted=true` adds removed
  tenants, each with `deleted_at` (and `purge_started_at` once a purge has begun); the page reads that as a second list only while "Show removed" is on, so toggling it never blanks the live
  list. The shell's menu count reads `meta.total` through `lib/queries/org-tenants-api.ts`, which both the menu and this page import (the
  writes in `lib/queries/org-tenants.ts` import the shell's keys, so the shared reader lives apart to avoid an import cycle).
- `POST /organizations/{o}/tenants` (`org_tenants:write`, audited `tenant.create`): body `{name, slug?, grant_creator?}`. The name is
  trimmed, required and at most 80 characters (`422`, field `name`); `slug` may be omitted (the server derives it from the name with a random
  suffix, `tenancy.DeriveSlug`) and, when given, must be lower case letters, digits and inner hyphens, at most 63 (`422`, field `slug`); a
  slug in use is `409 conflict` (field `slug`); a slug held by a deleted tenant of the same organization is the same `409`, and its
  message names that tenant (id and name) and says to restore or purge it. The page sends the name only (plus `grant_creator`). `grant_creator` is a system role the
  caller is added with in the same request; the caller may only grant a role whose permissions they hold (`403 permission_escalation`) and it
  counts against the seat limit (`403 quota_exceeded`); on any failure no tenant is created. The response carries `creator_role` when honoured.
  `403 quota_exceeded` ("organization has reached its tenant limit (N)") when the count of live tenants is at the limit. Seeds the tenant's
  default registries (best effort). **Without `grant_creator` it creates no membership**: the creator has no account in the new tenant and
  cannot switch into it until someone grants one.
- `PUT /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.update`): rename, body `{name}`. `422` (field `name`) when empty
  (it also trims the name and refuses more than 80 characters), `404` when the tenant is gone or belongs to another organization. The
  slug cannot change.
- `DELETE /organizations/{o}/tenants/{t}` (`org_tenants:write`, audited `tenant.delete`): a **soft delete** (`deleted_at`): the tenant
  leaves every list, and its bearer tokens and browser sessions stop authenticating on their very next use. Nothing is purged: members,
  tokens, registries, credentials and the bucket are kept as rows, not cascaded. It answers `409 conflict` (field `tenant_id`) for the tenant
  the caller's session or token is working in, whatever the caller type; a principal with no tenant binding may delete any tenant. `404` when
  already gone. A deleted tenant frees its place in the tenant limit but **keeps its slug**, however long it stays deleted: only a purge
  frees the slug. Its mirrors and hosted registries answer `404`.
- `POST /organizations/{o}/tenants/{t}/restore` (`org_tenants:write`, audited `tenant.restore`): brings a removed tenant back with
  its registries, artifacts and settings, at any time. **Access is not restored**: its tokens
  and sessions are revoked and its memberships and pending invites removed in the same transaction. Optional body `{grant_creator}` adds the
  caller back (all or nothing). `404` for an unknown, other-organization or not-removed tenant, `409 conflict` when a purge of the tenant has
  started (`purge_started_at`), `403 quota_exceeded` past the tenant limit. There is no slug conflict: the slug is held.
- `POST /organizations/{o}/tenants/{t}/purge` (`org_tenants:write`, audited `tenant.purge`): irreversible and **asynchronous**. It marks the removed tenant as purging
  and answers `202 {purge_started_at}`; a background job then deletes the tenant's stored objects, then the tenant and everything belonging
  to it (audit events are kept, the slug is freed). Repeating it on a tenant already purging answers `202` again. `404` for an
  unknown or other-organization tenant, `409 conflict` when the tenant is not deleted, `501 not_implemented` when storage cannot delete by
  prefix, `500` otherwise. Progress is read from the removed list (`include_deleted=true`): the tenant carries `purge_started_at` while the
  purge runs and is absent from the list once it has finished.
- `GET /organizations/{o}/members` (`org_tenants:read`): one entry per email with a `{tenant_id, tenant_name, user_id, role}` per tenant account.
  The page picks who can be given access from it (the Members column comes from `member_count`).
- `POST /organizations/{o}/tenants/{t}/members` (`org_tenants:write`, audited `tenant.member.grant`): `{email, role}`: creates the account in the
  organization when the email has none, then grants the role in that tenant, or changes it (upsert). A system role, or a custom role of that
  tenant, else `422` (field `role`); `422` (field `email`) when empty. This is the only way to put someone into a tenant you are not in.
- `GET /organizations/{o}/tenants/mine` (no key): the tenants the caller has an account in, i.e. the ones they can switch to (the shell's
  switcher uses it). `POST /tenants/{t}/sessions` (browser session only): re-scopes the session to that tenant, `403` when there is no account
  there. Every cached query is tenant scoped, so the page reloads after a switch (as the scope switcher and Terraform authorize do).
- Quota: `GET /organizations/{o}/entitlements` (`entitlements:read`, held by every organization role) answers `max_tenants`, the
  effective tenant limit; the organization record itself carries no limit. **Zero means unlimited** (`createOrgTenantHandler`). The page
  shows "N of M tenants" from the count it read and that limit.

### Rules the server enforces

- The permission on each route; organization scope (a tenant of another organization is a `404`); the tenant limit on create and
  restore (`403 quota_exceeded`); a non-empty name on rename; the name bounds, the slug format, slug uniqueness (`409`) and the current-tenant
  guard on delete. The server has no minimum number of tenants.
- Page rules: Add is unavailable at the limit with the reason (the server's `403` is still handled in the dialog); the **current tenant cannot be
  deleted from the page** (the page's own guard, kept even though the server refuses too: the action is unavailable with the reason to
  switch to another tenant first, and a server `409` that still gets through, say from a stale view, is shown with the same words); you can
  only switch into a tenant you have an account in (from `tenants/mine`); the current tenant has no switch; removed tenants do not count toward
  "N of M tenants".
- **Add me as** (`org_tenants:write`, a person rather than a machine token): a select of "Don't add me" and the roles the person
  may grant. With the roles list readable (`roles:read`; that route is an enterprise one) it is the system roles whose permissions the
  person holds, as the server's escalation rule would judge; without it, the holder of the system admin role (exempt from the rule) gets all
  five and anyone else none. The server remains the judge: a refusal is shown in the dialog.

### Views and actions the page has

1. **Ledger** of tenants: Name (a link that opens the inspector, with a **Current** tag on the tenant you are working in), Slug (mono), Members
   (accounts in the tenant, the server's `member_count`), Registries (`registry_count`), Created (shared timestamp), row menu
   (Open details, Copy slug, Rename, Switch to this tenant, Give access, Delete tenant). Search (name and slug, client side: the whole list is
   loaded) and sort by name (default), slug, created, members, in the URL. "N of M tenants" chip in the header when a limit applies; a refresh
   action in the toolbar.
2. **Inspector** (`?tenant=<id>`): name, slug with copy, id with copy, created, members count and the **current** state; the quota context
   ("N of M tenants in the organization"); a **room for what comes next** (sections are a description list, so organization-level sections such
   as the group-to-tenant mapping of single sign-on can be added without changing the layout). Footer: Delete tenant, Switch to this tenant, Give
   access, Rename (wrapping, no Close button; the header X closes, as does a press outside).
3. **Add tenant** (`?new=add`): a dialog with the name (one field), and "Add me as" (two). The slug is derived by the server.
   On success the tenant's inspector opens (with "Give access" and "Switch" in view when the creator did not
   add themselves). Server refusals land in the dialog: `403 quota_exceeded` (tenant limit, or the seat limit for "Add me as"), a `409` slug
   conflict as the server's own slug message (which names the deleted tenant holding the slug, when there is one) or "try again" when it
   gives none, any other failure as the failure line.
4. **Rename** (`?rename=<id>`): a dialog with the name (the slug stays, said in the help). Unchanged is refused before sending.
5. **Give access** (`?grant=<id>`), offered only while no single sign-on connection is enabled (with one, each tenant's sign-in
   rules decide who gets in, and a grant by hand would contradict them; the row action, the inspector button and `?grant` all go):
   a dialog with two fields: the person (an existing organization member without an account in that tenant,
   by email) and their role in that tenant (the five system roles, least access first). The old page offered this right after create and on
   the tenant's own page; it is the only way for an organization owner to get into a new tenant. People who are new to the organization are
   invited from the tenant's own Members page, not here (the endpoint would accept any email, but this page does not invite strangers).
6. **Switch to this tenant**: from the row menu or the inspector. Re-scopes the session and reloads the page. Unavailable for the current
   tenant (already here) and for a tenant without an account (with the reason: give access first).
7. **Delete tenant**: a confirmation with a typed name. It states what the server really does: the tenant is removed from the organization, its
   sessions and tokens stop working at once, its members lose access (the count), the tenant's registries, credentials and bucket
   are no longer reachable, and the place in the tenant limit is freed. It says the tenant can be restored by an organization
   owner at any time, without anyone's access, and that it keeps its slug while deleted (only a purge frees it). The
   current tenant has no delete: the action is unavailable with the reason. `404` closes the dialog as already done.
   7a. **Show removed**: a toolbar filter, `?removed=show`, with an applied chip. Removed tenants are listed after the live ones'
   names (same order), ghosted, with a **status chip** next to the name (a glyph and the word, in the tone the registries' status uses:
   **Removed** in the warning tone, **Purging** muted once `purge_started_at` is set), and with the same chip and `deleted_at` in the inspector.
   Their row menu and inspector offer Restore and Purge; a purging tenant offers only Purge (a repeat is harmless).
   While any listed tenant is purging, the removed list is read again every 5 seconds (paused in a hidden tab, stopped when none is
   purging). When a tenant that was purging drops out of the list the page announces "<name> purged" and closes its inspector.
   7b. **Restore tenant** (`?restore=<id>`): a dialog saying what comes back (the tenant, registries and settings) and what does not
   (tokens stay revoked, members are removed: nobody has access until it is granted again) and that it counts toward the tenant limit again;
   optionally "Add me as". On success the tenant's inspector opens. `404`, `409` (a purge of the tenant has started, so it cannot be
   restored) and `403 quota_exceeded` are said in the dialog.
   7c. **Purge tenant** (`?purge=<id>`, removed tenants only): a confirmation with a typed name and Cancel. It states what is irreversible:
   the tenant's registries, artifacts, credentials, tokens, members and settings and the objects stored for its registries are deleted, in the
   background and with no undo or stop, its audit events are kept, its slug becomes free once the purge finishes, it can never be
   restored, and the tenant's own bucket itself is not touched. On success (`202`) it closes, announces that the purge has started and will
   finish in the background, and the tenant stays in the removed list with the Purging chip (the inspector stays open) while the list is
   polled. `404` is treated as already gone (closes with a notice and refreshes), `409` says the tenant is not deleted, `501` says
   storage cannot delete a tenant's content here, anything else is the generic failure plus "try again in a moment".
8. **Gates**: no `org_tenants:read` (or a `403`) is the no-access state. Add, Rename, Give access, Delete, Restore and Purge need
   `org_tenants:write`: unavailable with the permission named, never hidden. Switch needs nothing beyond an account in the target tenant.
9. **States**: loading, error with Retry, first run (an organization always has the tenant it was created with, so it is rare: an Add action),
   no match (clear search), forbidden, a link to a tenant that is gone ("That tenant isn't in this organization"), the limit reached,
   a tenant that is removed or purging (status chip, banner in the inspector).
10. **Single sign-on access** (in the inspector of a live tenant): the tenant's sign-in rules from one SSO connection, in match order
    ("1 groups contains kurra-admins → Admin"), then "Anyone else → No access" (or the catch-all's role), under one line saying the
    first match wins. A connection select when the organization has several, else its name. Owners (`sso_connections:write`) move a rule
    up or down, edit, delete, set or clear Anyone else (clearing deletes the catch-all) and **Add a rule** for this tenant only (attribute,
    default `groups`; value; a role of this tenant). Everyone else reads it. Drawn only with `sso_connections:read` and at least one
    connection (a failing list, such as an unlicensed organization, draws nothing). The component lives with the SSO screen
    (`../org-settings/sso/tenant-rules.tsx`, see its README); its dialogs are local state, not search params.

### Audit

The server records `tenant.create` (name and slug), `tenant.update` (renamed to), `tenant.delete`, `tenant.restore`, `tenant.purge` and `tenant.member.grant`, each with the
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

`tenants-model.test.ts` (validation, limit, rows, filter and sort), `tenants.test.tsx` (list, search, create with its
failures, quota, rename, give access, switch, delete and every refusal, current-tenant protection, gates, error and empty states, axe),
`tenants.newer.test.tsx` (counts, name-only create, Add me as, the 409 and the slug held by a deleted tenant, removed and purging tenants with their status chip, restore, purge and its refusals), both over the fake in
`tenants-stub.ts`, `tenants.sso.test.tsx` (the single sign-on section: this tenant's ordered rules only, add, move, delete,
set and clear Anyone else, read-only, the connection select, left out without the permission or a connection),
`tenants.pseudo.test.tsx` (every string comes from the catalog),
`lib/queries/org-tenants-api.test.ts` (the shared reader and the menu count). Mocked e2e: `e2e/app/tenants.spec.ts` with
`e2e/app/fixtures/tenants.ts` (the shell fixture's owner persona holds `org_tenants:write`, as the real owner role does).
