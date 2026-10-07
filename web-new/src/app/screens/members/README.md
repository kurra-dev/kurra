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
  `security_manager`, `publisher`, `reader`, `auditor`, or the name of one of the tenant's custom roles; never empty in practice), and
  `last_active_at` (omitted until the member has done anything: the later of their latest browser-session activity and their latest API-token
  use in this tenant).
- **Newer server** (additive; the page detects them by presence): `status` (`active`: signed in or used a credential; `pending`: neither yet;
  there is no disabled state), `auth_providers` (`github`, `sso`), `display_name` and `login` (from a linked sign-in identity), `last_login_at`
  (their latest session in this tenant began), `session_count` (live sessions here; absent when the deployment keeps sessions outside Postgres)
  and `token_count` (live API tokens attributed to them here).
- **Still not in the API**: an avatar, a created-by. An **older server** has none of the newer fields: the page then shows the email only and
  derives an Activity state from `last_active_at` (active in the last 30 days, inactive for longer, never).

### Endpoints and gates

- `GET /tenants/{t}/users` (`users:read`): cursor pagination ordered by the store. A **newer server** also takes `q` (substring of the email),
  `role` and `activity` (`active_30d`, `inactive`, `never`; repeatable or comma list, `422` when unknown), `sort` (`email`, `role`,
  `created_at`, `last_active_at`) and `dir`, keyset-pages on `(sort key, id)` (NULLs last for `last_active_at`; a cursor is bound to its sort),
  and answers `meta.total` (the filtered count). With neither `limit` nor `cursor` it returns the whole list (at most 1000); otherwise the page
  size is `limit` (default 50, at most 200). **`meta.total` is how the page tells a newer server from an older one**, which ignores every one of
  those parameters. The page sends `limit=100` plus the query and the sort (email ascending by default) on every request.
- `POST /tenants/{t}/users` (`users:write`, audited `tenant.user.create`): a newer server takes `{email, role?}` (default `reader`), answers
  `409` (field `email`) for an email that is already a member, `403 permission_escalation` for a role with permissions the caller lacks and
  `403 quota_exceeded` at the seat limit. An older server takes `{email}` only, grants the baseline role, and answers `201` for an existing member
  without changing anything: the page then sets the chosen role with a second `PUT .../role`. Creates no credential and sends nothing. `422` field
  `email` when empty, `400` for a malformed body.
- `PUT /tenants/{t}/users/{id}/role` (`users:write`, audited `tenant.user.role_update`): body `{role}`; a system role or a custom role of this
  tenant, else `422` (field `role`). `404` when the user is unknown or not a member here. A newer server answers `409` when the change would leave
  the tenant without an admin, `403 permission_escalation` for a role (or a member's current role) beyond the caller's own permissions, and, when
  the role changes, revokes the member's tokens in this tenant that carry permissions the new role lacks (the count is in the audit event).
- `DELETE /tenants/{t}/users/{id}` (`users:write`, audited `tenant.user.remove`): removes this tenant's membership only; the user row is deleted
  too if that was their last membership in the organization. **`403` for your own account.** `404` when not a member. A newer server also answers
  `409` for the only admin and `403 permission_escalation` for a more powerful member, and **revokes the member's browser sessions and API tokens
  in this tenant in the same transaction** (never another tenant's). An older server does not end sessions or revoke tokens.
- `DELETE /tenants/{t}/users/{id}/sessions` (`sessions:revoke`, audited `session.revoke_all`): ends every browser session the member has in this
  tenant; never touches API tokens. `404` for a non-member. **Registered only when the deployment keeps sessions**, otherwise the path is a plain `404`.
- Newer server, same registration condition: `GET /tenants/{t}/users/{id}/sessions` (`users:read`): the member's live sessions here, `{id,
created_at, last_seen_at, user_agent, user_agent_summary, ip?, is_current}` (`ip` only for callers with `sessions:revoke` or `users:write`);
  `DELETE /tenants/{t}/users/{id}/sessions/{session_id}` (`sessions:revoke`, audited `session.revoke`): ends one, `404` for another tenant's.
- `POST /tenants/{t}/invites` (`users:write`, audited `tenant.invite.create`): body `{github_login, role}`. Pre-authorizes that GitHub login
  (case-insensitive) to join under the role on its **first GitHub sign-in**, bypassing the otherwise closed sign-up; used up by that sign-in, no
  acceptance step, expires after 14 days. `409` when the tenant already has a live invite for the login, `422` for an empty login or a bad role;
  a newer server adds `403 permission_escalation` and `403 quota_exceeded` (a live invite holds a seat).
- `GET /tenants/{t}/invites` (`users:read`): a bare array of unconsumed invites `{id, tenant_id, github_login, role, invited_by?,
expires_at, created_at}` (a newer server adds `invited_by_email` and `expired`, expired invites still listed); not paginated. `DELETE
.../invites/{id}` (`users:write`, audited `tenant.invite.revoke`): `404` when gone.
- `GET /tenants/{t}/tokens` (`tokens:read`): an older server: the page reads up to five pages to show which tokens are attributed (`created_by`)
  to a member. A newer server filters with `?created_by=<user id>`: one request.
- `GET /organizations/{o}/entitlements`: a newer server adds `max_members` (the effective seat limit, `0` unlimited) and `member_count` (seats in
  use: distinct members across the organization's tenants plus live invites). The page shows "N of M members" when `max_members > 0`.
  Reading it needs `entitlements:read`, an organization key. A tenant admin without an organization role reads the tenant's view instead
  (`GET /tenants/{t}/entitlements`, `tenants:read`): the plan's flags, so a plan without custom roles shows the system roles only, but no
  seats, so there is no seat chip (the page never guesses a limit). With neither readable the plan is unknown and the custom roles are
  still asked for (the server decides).
- Roles for the pickers: the five system roles are fixed; custom roles come from `GET /tenants/{t}/roles` (`roles:read`, enterprise, the
  `custom_roles` entitlement), as the Roles page does. Without them the picker offers the system roles only.

### Rules the server enforces, and the ones it does not

- Enforced by every server: a role must exist for the tenant; you cannot remove your own account (`403`); a duplicate pending invite is a `409`;
  tenant scope (a member of another tenant is a `404`); the permission on each route.
- **Enforced by a newer server only** (the page shows its refusals inline and keeps its own checks as a fast path): the last admin cannot be
  demoted or removed (`409`, race-safe under a row lock; also when the caller is that admin); a caller cannot grant a role, or change or remove a
  member, whose permissions go beyond their own (`403 permission_escalation`, the offending keys in `details`; the system admin is exempt); an
  existing email on create is a `409`; a seat limit (`403 quota_exceeded`, unlimited when unset); removal revokes the member's sessions and tokens
  in this tenant; a role change applies to sessions at once (the role is resolved from the membership on every request) and revokes tokens that
  outrank the new role.
- **An older server enforces none of that**: anyone with `users:write` can grant `admin`, demote the last admin, and POST `/users` for an existing
  email silently keeps their role; role changes and removal do not end sessions or revoke tokens (the page says so and offers Sign out
  everywhere, and a sign-out-first checkbox on Remove).
- Page rules (fast paths, and the only protection on an older server): the only admin (when every page was read, and no filter hides any) cannot
  be demoted or removed from the page; your own account cannot be removed; adding by email for an address that is already a member is refused
  before sending; a duplicate invite is refused before sending.

### Views and actions the page has

1. **Ledger** of members: Member (avatar and email, the display name when there is one, "You" tag on your own row), Role (a tag with the role
   name, shown as its display name for the system roles), Last active, Added, row menu (Open details, Copy email, Change role, Revoke sessions,
   Remove member). Search, Role filter, Last active filter, sort by member (default), role, last active, added; all in the URL. **Newer server**: those go to the server (`q` searches the email
   only, the placeholder says so), the ledger shows what it returns, "Showing N of M members" with Load more pages by cursor (100 a page), and
   three more columns: Status (Active, or "Not signed in yet"), Sign-in method (provider tags: GitHub, Single sign-on) and, hidden by default,
   Sessions and Tokens counts. **Older server**: search, filters and any sort read the remaining pages first (bounded to 50 pages, said when it stops) and
   run client side; without them, "Load more" reads the next page.
2. **Inspector** (`?member=<id>`): email with copy, role tag with a link to the Roles page for it (`/access/rbac/roles?role=<id>`, only when the
   roles list could be read; otherwise the drawer says it needs `roles:read` and the Enterprise plan), last active, added, the tokens attributed
   to them (name, role, last used; "Manage tokens" link) when `tokens:read`,
   and the member id with copy. Newer server: name and login, status with provider tags, last sign-in, the live token count, and **Active
   sessions** (browser summary, last seen, IP when allowed, a per-session Revoke session button gated by `sessions:revoke`; a 404 says the
   deployment keeps no sessions to list). Footer: Remove member, Revoke sessions, Change role (wrapping, no Close button).
3. **Add member** (`?new=github` or `?new=email`): a tab for how they are identified, then one identifier and the role. Invite GitHub username
   (creates an invite, which is the only path that gives a way to sign in; kurra sends nothing) or Add by email (creates the member record now,
   sends nothing and doesn't invite them to sign in; an email address is not an invitation). A newer server takes
   the role in the one create call; an older one creates the baseline role and a second call sets the chosen role. Role defaults to
   `reader` (`BASELINE_ROLE`, the least privilege). Server refusals land inline: an existing email on the email field, a role beyond your permissions on the role field (naming the
   keys), the seat limit in the dialog.
4. **Change role** (`?edit=<id>`): the role picker alone, the current role stated. A grouped select for up to 12 roles, a searchable combobox
   beyond (custom roles may be many).
5. **Revoke sessions**: a one-click confirmation stating the effect (all browser sessions in this tenant end; tokens keep working).
6. **Remove member**: a typed confirmation of the email, with the consequences (access ends now; the account is deleted if this was their only
   tenant). Newer server: their sessions and the tokens attributed to them in this tenant are revoked with the removal (said in the dialog; no
   checkbox), and a `409` for the only admin or a `403` escalation shows in the dialog. Older server: sessions and tokens are not ended by
   removal, with a checkbox, on by default when `sessions:revoke`, to sign them out first.
7. **Pending invites** (below the ledger, shown when there are any): GitHub login, role, invited by (the server's `invited_by_email`, else their
   email when that member is loaded), expires, with an **Expired** tag when the invite has lapsed (the server's `expired`, else worked out
   here), Revoke invite (one-click confirmation).
8. **Seat limit** (newer server): a chip in the header, "N of M members" (pending invites count toward the limit), when `max_members > 0`; at the limit the
   Add action is unavailable with the reason, and a `403 quota_exceeded` is still handled in the dialog.
9. Gates: no `users:read` is a no-permission state (also an API `403`; there is no Request access button); Add, Change role and Remove need `users:write`, Revoke sessions needs
   `sessions:revoke`, tokens in the inspector need `tokens:read`: each is unavailable with the permission named (G-48, G-49), never hidden.
10. States: loading, error with Retry, first-run empty (an Add action, EMP-02), no match (Clear filters), forbidden, a member link for someone who is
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
`?new=github|email`. Revoke sessions, Remove and Revoke invite are local state (confirmations), as on Credentials and Mirrors.

- **Header** (list variant): title, description, primary "Add member" (unavailable with "Managing members needs the users:write permission."; secondary while the first-run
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
(an **older server**, mocked fetch, no router: list, gates, search, filters, paging, add by GitHub and by email with validation and server errors,
role change with the rule violations, sign out, typed remove with sign out first, drawer, invites, locked/forbidden/error/empty states, axe),
`members-server.test.tsx` (a **newer server**: the query sent to the server and the rows shown as returned, Showing N of M with Load more by
cursor, status and provider columns, sessions listed and ended, the one filtered token request, add with the role in one call and the 409,
escalation and quota refusals, role change and removal wording and refusals, seat chip and Add at the limit, invited by and Expired, axe).
Mocked e2e with axe in both themes, for both server generations: `e2e/app/members.spec.ts` with `e2e/app/fixtures/members.ts` (`enhanced: true`
makes the fixture a newer server).

## Server versions and what the page does without them

The Go side of the guards, filters and sessions is in `internal/api/members.go`, `internal/tenancy/postgres/members.go` and
`contributing/api.md`. The page feature-detects, so a newer web build keeps working against an older server: `meta.total` on the list
(`enhanced`: server-side filter, sort and paging, the one-call create, the revoking removal, sessions, filtered tokens), `status` and the other
member fields (columns and drawer rows appear only when sent), `invited_by_email` and `expired` on invites, `max_members` on the entitlements.
Remembering an older server: the first answer without `meta.total` is cached per tenant for the session, and from then on the list is read in
full pages and filtered here, as before. Known limits: with sessions kept outside Postgres (Valkey) `session_count` is absent and ordering by
last active uses the table's session figures; `q` does not search role names on a newer server (use the Role filter).
