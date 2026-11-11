# Organization members page (`/organization/members`)

Route: `routes/_authenticated.organization.members.tsx` (search params `grant` and `edit`). Nav item `organization.members`
(`implemented: true`), section Organization, label "Organization members", permission `org_memberships:read`. No route guard: a
direct visit without the key shows the page's own no-access state, which says where organization access comes from.

## What it is

Who holds which **organization role**. An organization role is separate from a person's role in each tenant: tenant roles hold no
organization keys, so organization settings, tenants, activity and members are reachable only through one of these roles.

- **owner**: every organization key, read and write (billing on SaaS).
- **auditor**: what a viewer has, plus `org_memberships:read`, `sso_connections:read`, `network_allowlist:read`,
  `workload_identity:read` and `org_audit:read`.
- **viewer**: `organizations:read`, `org_tenants:read`, `org_settings:read` and `entitlements:read`.

Owner works on every plan; auditor and viewer need the advanced RBAC entitlement (`advanced_rbac`).

## API

- `GET /organizations/{o}/memberships` (`org_memberships:read`): `{user_id, organization_id, role, created_at}` per membership.
- `POST /organizations/{o}/memberships` (`org_memberships:write`): `{user_id, role}`; `201` new, `200` role changed. `409` when it
  would demote the last owner; `403` with a `role` field detail when auditor or viewer isn't licensed; `422` (`user_id`) when the
  user isn't in the organization. Audited `organization.membership.grant`.
- `DELETE /organizations/{o}/memberships/{user_id}` (`org_memberships:write`): `204`; `409` for the last owner; `404` when gone.
  Audited `organization.membership.remove`.
- Names: `GET /organizations/{o}/members` (`org_tenants:read`, shared with Activity as `useOrgMembers`): one entry per email with a
  user id per tenant. A user belongs to one organization (unique by email), so the user id joins a membership to its email. People
  with no account in any tenant have no user id there and can't be picked.
- Plan: `useEntitlements` (`entitlements:read`, held by every organization role).
- Roles: `GET /organizations/{o}/roles` (`organizations:read`, `useOrgRoles`): `{role, permissions, licensed}` for owner, auditor
  and viewer, keys sorted; `licensed` says whether this organization may assign the role. Descriptions come from
  `GET /permissions` (`usePermissionCatalog`); a key the catalog doesn't describe shows "This permission isn't in the permission list."

## Page

- Header: title, description naming the organization, primary **Grant role** (unavailable with the reason without
  `org_memberships:write`, when nobody is left to grant to, or when the people list didn't load).
- Ledger: Member (avatar, email or the user id when names are unknown, "You" on your own row), Organization role, Tenants (where
  they have an account), Granted, row menu (Change role, Remove role). Owners first, then auditors and viewers, by email.
- **Grant role** (`?grant=true`): a person (radios up to 4, a select up to 12, a searchable combobox above, as the design system sizes
  them; only people with an account and no organization role) and the role as three radios with what each does. Least access by
  default (viewer); on a plan without advanced RBAC auditor and viewer are unavailable, the reason is in view under the choice,
  and nothing is preselected.
- **Change role** (`?edit=<user id>`): the role radios with the current role stated; your own owner role warns that you lose
  management. The only owner can't be changed (warning in the dialog, validation before sending).
- **Remove role**: a confirmation that says tenant access stays; an owner's removal is typed. The only owner's Change role and Remove
  are unavailable in the menu with the reason.
- Server refusals land inline: the last-owner `409` (in both dialogs: "The organization would be left without an owner..."), an
  unlicensed role on the role field, a user outside the organization on the person field.
- States: loading, error with retry, no access (no `org_memberships:read`, or a `403`), people unavailable (warning, ids shown),
  a link to someone without a membership.
- **Organization roles** (`org-roles-section.tsx`, anchor `#organization-roles`): read-only, below the ledger, for anyone who can
  open the page. Laid out like Access > Roles: a list of the roles (System tag, permission count, "Requires the Enterprise plan."
  when `licensed` is false) and the selected role's detail panel with its description and its keys grouped as Roles groups them. Opening the page with the hash scrolls to and focuses the section; the SSO
  inspector links its rules' role names here.

## Organization access elsewhere

The same rule applies across the app: every organization route is called only when `/me` lists its key.

- Shell: `useEntitlements` reads the organization's plan with `entitlements:read` (with seats and `max_tenants`), else the
  tenant's view `GET /tenants/{t}/entitlements` with `tenants:read` (flags and `max_mirrors`, no seats), so plan-locked states
  show for a tenant admin without an organization role. It returns `null` with neither key (nothing requested) or when the
  tenant view answers `403` or `404`; `null` is an unknown plan, never a locked one (`planAllows`, `planLacks` in
  `lib/queries/shell.ts`), so tenant pages load and the server decides. The tenants count
  and the scope switcher's Tenants link need `org_tenants:read`; `tenants/mine` needs nothing.
- Menu: every Organization item has a key (Settings `org_memberships:write`, Organization members `org_memberships:read`, Tenants
  `org_tenants:read`, Activity `org_audit:read`, Usage and plan `entitlements:read`), so a tenant admin with no organization role
  sees no Organization section.
- Pages: Activity and this page show the no-access state; Policies at organization level falls back to the tenant with an info
  alert; the hosted and cold-start bucket warnings link to the tenant's page only with `org_tenants:read`.

`/me` returns the caller's organization role as `org_role` (`owner`, `auditor`, `viewer` or null). Gates still use the resolved
keys; the role is display only: the Account page's profile names it ("None" when null), in the same words as this page. This
page's own row already shows it from the memberships, marked "You", so it doesn't read `org_role`.

## Tests

`org-members-model.test.ts` (join, candidates, last owner, search state), `org-members.test.tsx` (list, gates, grant, plan-gated roles,
change, remove, last-owner refusals, the roles section, axe), `org-members.pseudo.test.tsx`, and `../../org-access.test.tsx` (the whole app for a tenant
admin, a viewer, an auditor and an owner). Mocked e2e: `e2e/app/org-members.spec.ts` with `e2e/app/fixtures/org-members.ts`.
