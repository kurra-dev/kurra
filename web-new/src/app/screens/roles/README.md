# Roles page (`/access/rbac/roles`)

Route: `routes/_authenticated.access.rbac.roles.tsx` (search params `role`, `q`, `form`, `from`). Nav item `access.roles`
(`implemented: true`), section Access, gated by the `custom_roles` entitlement exactly as before (no nav permission). The other Access
pages (Members, Tokens, Permissions) are not part of this page.

## Functional requirements (from web/ and the API)

**Old console** (`web/src/screens/custom-roles.tsx`, `custom-role-form.tsx`, `rbac.tsx`, `access-layout.tsx`, `lib/queries/roles.ts`,
`lib/permission-groups.ts`). The Access area had four tabs; Roles was `/access/rbac/roles` (list), `/roles/new` and `/roles/$roleId`
(form pages). Everything below was on those screens or is in the API they call.

Views and data

- Two tables, each inside an enterprise panel: **System roles** (name, `System` badge, description, first three permission keys plus
  "+N more") and **Custom roles** (same plus Edit and Delete). Nothing showed who holds a role, when it changed, or what a role grants
  beyond three keys.
- Role fields (`GET /tenants/{t}/roles`, `GET .../roles/{id}`): `id`, `tenant_id` (absent for a system role), `name`, `description`,
  `is_system`, `permissions` (keys), `created_at`, `updated_at`. The list is every system role plus the tenant's own custom roles.
- Permission catalog (`GET /permissions`): `{key, description, verb_class, scope, registry_scoped}` for every permission, available
  to any signed-in principal at any tier. `verb_class` is one of pull, publish, delete, read, write, action, admin; `scope` is
  registry, tenant or org. The page reads a key's kind only from these fields, never from its name.
- System roles: `admin`, `security_manager`, `publisher`, `reader`, `auditor` (fixed order in `SYSTEM_ROLE_ORDER`, display name
  and one-line meaning in `roles.messages.ts`). Reader pulls from every registry and sees what the tenant holds; publisher also
  publishes; auditor reviews access, policy and activity and pulls nothing; security manager owns governance, license policy and
  provenance and pulls nothing; admin holds every tenant permission, including `<ecosystem>:delete`.

Actions

- Create (`POST`), edit (`PUT`, a full replace: permissions left out are removed), delete (`DELETE`). Create had "Start from": Blank or a
  system role (copies its permissions, minus organization-scoped keys). No duplicate action on the list; no edit of a system role.
- Form: name (required), description (optional), one checkbox per permission in six hand-built groups with an Enterprise tag,
  "N selected of M" counter, Save and Cancel. No dirty guard.

Validation and rules

- Name: required (client and server `422`). The server also refuses a name equal to a system role or another custom role of the same tenant
  (`409`). There is no length or character rule server side.
- Permissions: only real catalog keys (`422` for an unknown key) and never an organization-scoped key (`422`): any key whose
  catalog `scope` is `org` (for example `org_audit:read`, `org_memberships:read`, `sso_connections:read`). Those come only from an
  organization role. The picker leaves out what the catalog marks `org`, so it keeps no list of its own.
- No dependency rules exist (write without read is accepted). **There is no check that the caller holds what they grant**: anyone with
  `roles:write` can build a role with any tenant-scoped permission.
- System roles are immutable at every tier (`409` on PUT and DELETE). Deleting a custom role still held by a member or a token is `409`.

Gates and states

- Entitlement `custom_roles` gates the **whole** page, reads included: on a build without the enterprise routes the endpoints answer 404
  (`cmd/kurra/customroles_*.go`, build tags), so the old UI fetched roles only after the entitlement check. Locked: an enterprise panel with an upsell.
  The plan is read with `entitlements:read`, an organization key, or else from the tenant's view (`GET /tenants/{t}/entitlements`,
  `tenants:read`). A caller with neither has an unknown plan (nothing requested), so the roles are fetched and a `404` reads as locked.
- `roles:read` for the GETs, `roles:write` plus the Enterprise plan for POST, PUT and DELETE (the plan is checked again server side, `403`).
  Without `roles:write` the old UI hid Create, Edit and Delete; a direct visit to the form showed a "no permission" alert.
- Loading skeleton; empty custom list ("No custom roles yet"); form errors from the API shown in an alert; a role from another tenant or a
  missing id is `404` ("doesn't exist, or belongs to another tenant"); system role opened in the form: "immutable" alert.
- Delete confirmation: a destructive confirm dialog that says deletion is blocked while the role is in use.

Not in the old page and not in the API

- Member count per role, tokens per role, a "last changed by", audit entries for role changes (the roles handlers do not write audit
  events), role history, a name rule, an escalation check, an "in use" flag on the role. The old page showed none of them.
- What the API _can_ give that the old page ignored: members per role by counting the tenant's users (`GET /tenants/{t}/users`, role name on
  each row, needs `users:read`). The new page uses it; tokens cannot be counted.

## Design

A master list beside a detail pane (master-detail), and a separate full page for the form.

- **Header** (list variant): title, description, one primary action "Create role" (unavailable with the reason when the person lacks
  `roles:write`; hidden while locked or forbidden). While the form is open the header names the form (object variant) and has no action.
- **Master** (left, 16 to 22rem, stacks above the detail under 960): one search field, then a `list` with `selectionMode="single"` in two
  groups, System roles and Custom roles. Each row: name, a System or Custom badge, and "N permissions · N members". An empty custom group
  says so and offers "Create the first one". The **search matches role names, descriptions and the permission keys a role grants**, so
  "who can write tokens?" is one query; the same text narrows the open role's permissions (and says so, with a clear action).
- **Detail** (right, one `panel`): the role name with its tag, the description (a system role shows what it is for), actions Duplicate and
  Edit plus an overflow menu with Delete role (danger), a fact list (members, updated, created as the shared `Timestamp`), and the
  permissions the role **grants**, grouped by resource with a count per group, each key in mono with the catalog's sentence. A system role is a
  read-only view with a note ("duplicate it as a custom role"): no Edit or Delete is drawn for it (not disabled controls that only fail).
- **Form page** (`create-edit-form`, page container): name, description, **Start from** (blank, any system role or custom role, so
  "duplicate" is the same form arrived at from the detail pane with `from=<id>`), then the **permission picker**: a filter, and every
  assignable permission in compact group cards (the old console's group titles and order; a bordered fieldset with the title as its legend
  on the top border, a two-column grid of keys with their descriptions) with a "Select all" / "Clear" button per group (acts on the rows the
  filter leaves visible) and "x of y" on the legend line. A summary line gives "N of M selected" and the **difference** against the saved role (edit) or the starting role
  (create): "3 added, 1 removed". Two advisories (not blockers, as the API allows both): a `write` without its `read`, and permissions the
  person does not hold themselves. A sticky action bar carries Cancel and the primary; leaving with edits asks first (also for Back or a
  link, through the router blocker); an edit with no changes has the primary unavailable ("No changes to save").
- **URL state**: `role` (selected id), `q`, `form` (`new` or `edit`) and `from` (the role a new one starts from). Selecting and opening the
  form push a history entry; typing in the search and closing the form replace it. A stale `role` shows "That role doesn't exist".
- **Delete**: a confirm dialog naming the role, the scope chip and the consequence. The menu item is unavailable (with the reason and the
  count) while the member count says someone holds the role; the server's `409` (a token holds it) is shown in the dialog.
- **States**: loading spinner; entitlement still unknown draws nothing yet; locked (no entitlement, or the routes answer 404) empty state with
  Contact sales; forbidden (no `roles:read`) no-permission empty state; error alert with retry (one retry for 5xx, none for 4xx); roles with no
  permissions say so; no search matches has a clear action. Read-only people see everything and get Create, Duplicate, Edit and Delete as
  unavailable controls with the reason.
- **Announcements**: toasts for created, saved and deleted (the pattern raises them once); the search field announces its result count; the
  summary line under the picker is not a live region.

Spec rules that drove this: PGH (one h1, document title), LST (list, group, single selection), PNL (panel, at most two actions plus an
overflow, no nested panel), DSC (fact list), CEF-01 and DRW-10 (a form with more than five controls is a page, not a dialog or drawer),
CEF-07 (unsaved guard), CHK-07 (a parent checkbox is mixed from its children), SRC-01 (one search landmark per view: the picker's filter is a
plain search input, the page has the one `SearchField`), CFM and DCF (destructive confirm names the object and the scope), EMP
(locked, no-permission, no-results states), the unavailable-with-reason pattern for permissions, shared `Timestamp` for every time.

Kept: system and custom distinction, read-only system roles, Start from, catalog-driven picker (nothing offered the API refuses), delete
blocked while in use, entitlement and permission gating, immutable-role handling. Changed: two tables and two form routes became one
workspace and one form page; three-key summaries became full grouped permissions; picker groups are the old console's curated groups for tenant permissions, widened to today's keys, plus one group per registry verb class (Pull packages, Publish packages, Delete packages, from `verb_class` on `scope: registry` keys, every ecosystem together), with a fallback group per resource (a new catalog key appears by itself); organization-scoped keys follow the catalog's `scope`; "Edit" for a system role is
not drawn. Added: duplicate, diff against the starting role, member and token counts (server `member_count` and `token_count`; client-side members on an older server), the server's escalation and name errors on the picker and the name field, search over permissions, unsaved guard, advisories.
Dropped: the per-key Enterprise badges (the catalog carries no tier, and a client copy goes stale; the whole page needs the Enterprise plan), the
"preview" upsell strip, the three-key summary.

## Files

`roles.tsx` (page: gates, data, layout, delete), `role-list.tsx`, `role-detail.tsx`, `permission-groups.tsx` (read-only grouped view),
`role-form.tsx` (form page), `permission-picker.tsx`, `roles-model.ts` (grouping, filtering, diff, advisories, name rules; unit tested),
`roles-state.ts` (`validateSearch`), `use-draft.ts`, `roles.messages.ts`, queries in `lib/queries/roles.ts`, types in `lib/types-roles.ts`.
Tests: `roles-model.test.ts`, `roles.test.tsx`, `e2e/app/roles.spec.ts` (fixtures in `e2e/app/fixtures/roles.ts`).
