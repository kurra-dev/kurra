# Members page (`/access/users`)

Route: `routes/_authenticated.access.users.tsx` (search params `q`, `role`, `activity`, `sort`, `dir`, `member`, `edit`, `new`). Nav item
`access.members` (`implemented: true`), section Access, label "Members", keyword "users", count = members on the first page. The nav entry has
no permission and no entitlement, exactly as before; the page itself gates on `users:read` (and the API).

## Functional requirements

Sources: the old page `web/src/screens/users.tsx` with `web/src/lib/queries/{users,invites}.ts` and `web/src/lib/api.ts`, and the current
backend: `internal/api/admin.go` (`createTenantUserHandler`, `listTenantUsersHandler`, `putTenantUserRoleHandler`,
`removeTenantUserHandler`, `revokeUserSessionsHandler`, `ValidateRoleName`), `internal/api/invites.go`, `internal/api/router.go` (the route
table), `internal/tenancy/tenancy.go` (`User`, `Membership`, `Invite`), `internal/githubauth` (how an invite is consumed), `internal/rbac/permissions.go`,
`internal/audit/actions.go`, and the Roles page (`screens/roles`, `lib/queries/roles.ts`, `lib/types-roles.ts`).

### What a member is

A **member** is a user with a membership in this tenant. A `User` row belongs to one organization and may be a member of several of its tenants;
the membership carries exactly **one role** in this tenant. This page is tenant-level: organization-level membership and the tenant switcher
belong to the Organization pages.

Fields the list returns (`tenantUserResponse`, the whole record):

- `id`, `organization_id`, `email`, `created_at` (the user row's creation, shown as "Added"), `role` (a system role name `admin`,
  `security_manager`, `member`, `read_only`, `auditor`, or the name of one of the tenant's custom roles; never empty in practice), and
  `last_active_at` (omitted until the member has done anything: the later of their latest browser-session activity and their latest API-token
  use in this tenant).
- **Not in the API**: a display name or login, an avatar, how they sign in (GitHub, SSO, none), a status or disabled flag, the number or list of
  their sessions, per-user token counts, an inviter, a created-by. The page therefore shows the email only and derives an Activity state from
  `last_active_at` (active in the last 30 days, inactive for longer, never).

### Endpoints and gates

- `GET /tenants/{t}/users` (`users:read`): cursor pagination, `limit` default 50 and at most 200, ordered by the store; **no search, filter or
  sort parameter**, no total. The page asks for 200.
- `POST /tenants/{t}/users` (`users:write`, audited `tenant.user.create`): body `{email}` only. Finds or creates the organization's user for the
  email and **grants the `read_only` baseline** unless they already have a membership (then nothing changes and it still answers `201`).
  Creates no credential and sends nothing. `422` field `email` when empty, `400` for a malformed body.
- `PUT /tenants/{t}/users/{id}/role` (`users:write`, audited `tenant.user.role_update`): body `{role}`; a system role or a custom role of this
  tenant, else `422` (field `role`). `404` when the user is unknown or not a member here. Upserts the membership.
- `DELETE /tenants/{t}/users/{id}` (`users:write`, audited `tenant.user.remove`): removes this tenant's membership only; the user row is deleted
  too if that was their last membership in the organization. **`403` for your own account.** `404` when not a member. It does **not** end their
  sessions or revoke their API tokens.
- `DELETE /tenants/{t}/users/{id}/sessions` (`sessions:revoke`, audited `session.revoke_all`): ends every browser session the member has in this
  tenant; never touches API tokens. `404` for a non-member. **Registered only when the deployment keeps sessions**, otherwise the path is a plain `404`.
- `POST /tenants/{t}/invites` (`users:write`, audited `tenant.invite.create`): body `{github_login, role}`. Pre-authorizes that GitHub login
  (case-insensitive) to join under the role on its **first GitHub sign-in**, bypassing the otherwise closed sign-up; used up by that sign-in, no
  acceptance step, expires after 14 days. `409` when the tenant already has a live invite for the login, `422` for an empty login or a bad role.
- `GET /tenants/{t}/invites` (`users:read`): a bare array of live (unconsumed) invites `{id, tenant_id, github_login, role, invited_by?,
expires_at, created_at}`; not paginated. `DELETE .../invites/{id}` (`users:write`, audited `tenant.invite.revoke`): `404` when gone.
- `GET /tenants/{t}/tokens` (`tokens:read`): the page reads up to five pages to show which tokens are attributed (`created_by`) to a member.
- Roles for the pickers: the five system roles are fixed; custom roles come from `GET /tenants/{t}/roles` (`roles:read`, enterprise, the
  `custom_roles` entitlement), as the Roles page does. Without them the picker offers the system roles only.

### Rules the server enforces, and the ones it does not

- Enforced: a role must exist for the tenant; you cannot remove your own account (`403`); a duplicate pending invite is a `409`; tenant scope
  (a member of another tenant is a `404`); the permission on each route.
- **Not enforced (the page covers them where it can, the rest is recommended for Go)**: demoting or removing the **last admin**; changing your
  own role (allowed, and can lock you out); granting a role higher than your own (anyone with `users:write` can grant `admin`: no escalation
  rule); POST `/users` for an email that is already a member silently keeps their current role; no seat or member limit exists in the code
  (the page still handles a `403 quota_exceeded`, should one appear); no quota on invites; role changes do not end live sessions (the page says
  so and offers Sign out everywhere).
- Page rules: the only admin (when every page was read) cannot be demoted or removed from the page; your own account cannot be removed; adding
  by email for an address that is already a member is refused before sending; a duplicate invite is refused before sending.

### Views and actions the page has

1. **Ledger** of members: Member (avatar and email, "You" tag on your own row), Role (a tag with the role name), Last active, Added, row menu
   (Open details, Copy email, Change role, Sign out everywhere, Remove member). Search (email and role), Role filter, Activity filter, sort by
   member (default), role, last active, added; all in the URL. Search, filters and any sort read the remaining pages first (bounded to 25
   pages, said when it stops) and run client side; without them, "Load more" reads the next page.
2. **Inspector** (`?member=<id>`): email with copy, role tag with a link to the Roles page for it (`/access/rbac/roles?role=<id>`, only when the
   roles list could be read), last active, added, the API tokens attributed to them (name, role, last used; "Manage tokens" link) when `tokens:read`,
   and the member id with copy. Footer: Remove member, Sign out everywhere, Change role (wrapping, no Close button).
3. **Add member** (`?new=github` or `?new=email`): a tab for how they are identified, then one identifier and the role. Invite by GitHub login
   (what the old page called "Invite by GitHub", the only path that grants a sign-in) or Add by email (the old "Add user", which creates the
   record and the `read_only` baseline, then a second call sets the chosen role). Role defaults to `read_only`.
4. **Change role** (`?edit=<id>`): the role picker alone, the current role stated. A grouped select for up to 12 roles, a searchable combobox
   beyond (custom roles may be many).
5. **Sign out everywhere**: a one-click confirmation stating the effect (all browser sessions in this tenant end; tokens keep working).
6. **Remove member**: a typed confirmation of the email, with the consequences (access ends now; the account is deleted if this was their only
   tenant; sessions and tokens are not ended by removal) and a checkbox, on by default when `sessions:revoke`, to sign them out first.
7. **Pending invites** (below the ledger, shown when there are any): GitHub login, role, invited by (their email when that member is loaded),
   expires (or Expired), Revoke invite (one-click confirmation).
8. Gates: no `users:read` is a no-permission state (also an API `403`); Add, Change role and Remove need `users:write`, Sign out everywhere needs
   `sessions:revoke`, tokens in the inspector need `tokens:read`: each is unavailable with the permission named (G-48, G-49), never hidden.
9. States: loading, error with Retry, first-run empty (an Add action, EMP-02), no match (Clear filters), forbidden, a member link for someone who is
   not in the tenant ("That member isn't in this tenant"), invites error with Retry, truncated read warning.

### Audit

The server records `tenant.user.create`, `tenant.user.remove`, `tenant.user.role_update`, `tenant.invite.create`, `tenant.invite.revoke` and
`session.revoke_all`, each with the tenant, the actor and a detail (target user id, email or login, role). The confirmations end "Recorded in
the audit log". The page does not link to Activity today (its actor and action filters are the way to look them up).

### Kept, changed, dropped against the old page

- Kept: the list with role, added and last active; add by email and invite by GitHub (two actions, as the API has two); change role; sign out
  everywhere; remove; pending invites with revoke; every permission gate; the "no role" and "(you)" cases.
- Changed: members, not "users", and a role is one tag that links to what it allows (Roles page) instead of a bare badge or a pointer to RBAC; a
  row opens an inspector; a role is chosen from system plus custom roles (the old page offered raw names with a "(custom)" suffix, and used
  the server roles only for the invite); the remove confirmation is a typed email and can end sessions first; "Last active" is a shared
  timestamp (exact time on hover) and a filter; search and filters are new; one Add dialog replaces two buttons; role change, remove and invite
  errors land on the field or in the dialog instead of a toast; the only admin and your own account are guarded in the UI.
- Dropped: **bulk select, bulk role change and bulk remove** (the old page ran N requests with partial failures and no session handling; each
  member is handled in its inspector so sessions and tokens are considered, and a server bulk endpoint would be the right base); the
  "Select all" checkboxes; the wireframe-driven "No role, assign in RBAC" link (every member has a role, the roles page link replaces it).

## Design

One workspace on one path: ledger, inspector drawer (closes with the header X, Escape or a press outside; the footer wraps), dialogs.
Overlays are **search state**, not paths (the overlay stack closes overlays on a pathname change): `?member=<id>`, `?edit=<id>`,
`?new=github|email`. Sign out, Remove and Revoke invite are local state (confirmations), as on Credentials and Mirrors.

- **Header** (list variant): title, description, primary "Add member" (unavailable with "Requires users:write"; secondary while the first-run
  empty state carries its own Add, EMP-02).
- **Toolbar** (shared `Toolbar`, compact, sticky): search, Role and Activity multi-filters (`FilterMulti`, summary display), Refresh; applied
  filters are removable chips with Clear all; typing replaces the history entry, filters push one.
- **Ledger** (`Table variant="ledger"`, `scroll="self"`, `max-h-[36rem] isolate`: bounded, sticky header in its own stacking region). Member
  (identity column: avatar paired with the email link), Role (tag), Last active and Added (shared `Timestamp`; "Never" muted), row menu.
  Priority 1: member, role, actions; Added drops first at narrow widths, then Last active (activity matters more than the join date).
- **Invites** (`SectionHeader` with the exact count, a second bounded ledger below): a separate table because an invite is not a member (no
  email, no id on the user list, no sessions).
- **Dialogs**: Add has three controls (tab, identifier, role; CEF-01 caps five), Change role one. Every dialog carries the tenant scope chip.
- **Roles**: shown as the same names the Roles page lists, in a tag; system roles first in product order then custom ones A to Z; the picker
  groups them and becomes a combobox when there are more than 12; the role tag links through the drawer to the Roles page, which is the only
  place that says what a role can do.

## Tests

`members-model.test.ts` (activity buckets, filters, sort, role options, sole admin, login and email checks, search state), `members.test.tsx`
(mocked fetch, no router: list, gates, search, filters, paging, add by GitHub and by email with validation and server errors, role change with the
rule violations, sign out, typed remove with sign out first, drawer, invites, locked/forbidden/error/empty states, axe). Mocked e2e with axe in
both themes: `e2e/app/members.spec.ts` with `e2e/app/fixtures/members.ts`.

## API gaps and recommended Go changes

Not done in Go (this page changes none); recommended: a last-admin guard on `PUT .../role` and `DELETE
.../users/{id}`, an escalation rule (cannot grant a role with permissions the caller lacks), a role-aware create (`role` on `POST .../users`),
`q`, `role` and `activity` filters, sort and `total` on the list, per-user `auth_providers`, `status`, `last_login_at` and `session_count`,
`GET .../users/{id}/sessions` with per-session revoke, tokens counted per user, an `expires_at`/`consumed` filter on invites and an
`invited_by_email`, and a seat entitlement if plans are to limit members.
