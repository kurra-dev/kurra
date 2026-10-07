# Service principals page (`/access/service-principals`)

Route: `routes/_authenticated.access.service-principals.tsx` (search params `create`, `edit`, `principal`, `form`). Nav item
`access.service-principals` (`implemented: true`), section Access after Tokens, label "Service principals", permission
`service_principals:read`. No route guard: a direct visit without the key shows the page's own no-access state.

## What it is

A service principal is a tenant-owned machine identity for CI jobs and other automation. Its tokens belong to it, not to a
person, so they keep working when the member who set it up leaves. Its **role** is the ceiling of every one of its tokens,
checked at each request: `publisher`, `reader`, or a custom role whose every permission acts on a registry (catalog
`scope` is `registry`). Admin, auditor and security manager can't be a ceiling.

## API (`internal/api/service_principals.go`)

- `GET /tenants/{t}/service-principals` (`service_principals:read`): cursor paged, oldest first, `{data, meta: {has_more,
next_cursor}}`. Each principal (here and on `GET /{id}`) carries `token_count`, its live tokens (neither revoked nor
  expired; turning it off doesn't change it).
- `POST` (`service_principals:write`): `{name, description?, role}`. `422` with field `role` for a role that can't be a
  ceiling, field `name` or `description` for a bad value; `403 permission_escalation` (details `permissions`) when the role
  holds a registry permission the caller doesn't; `409` for a taken name (unique per tenant, ignoring case).
- `GET /{id}`, `PATCH /{id}` (`{name?, description?, role?, disabled?}`, only what is sent changes; same refusals),
  `DELETE /{id}` (soft delete; revokes every token of the principal in the same step).
- `GET /{id}/tokens` (live tokens, paged), `POST /{id}/tokens` (`{name, permissions, registry_scope: all|selected,
registry_ids?, expires_in_days | never_expires}`; plaintext returned once), `DELETE /{id}/tokens/{token_id}`.
- Mint refusals: `422` for a permission outside the principal's role (detail `"<key> is not granted by the service
principal's role"`) or not a registry permission; `403 permission_escalation` for a permission (details `permissions`) or
  every registry (detail `registry_scope`) the caller doesn't hold; `409` when the principal is turned off; `404` when gone.
- A build with no store answers `501` everywhere.

## Page

- **List** (`table`, registry variant): Name (a link that opens the principal in place, with the description under it),
  Role, Status (Active, or Turned off), Tokens (`token_count`, numeric, right aligned, folds before the identity columns), Created,
  and a row menu (View details, Edit, Turn off or Turn on, Delete service
  principal). Load more when the server has more pages. Header primary **Create service principal**, unavailable with the
  reason without `service_principals:write`; the first-use empty state carries it instead (EMP-02).
- **Create and edit** (`create-edit-form` dialog, `?create=true` and `?edit=<id>`): name (required, at most 100), description
  (optional, at most 1,000) and the role. The role choice offers publisher, reader and the tenant's custom roles of registry
  permissions only (radios up to 4, a select above). A role with a registry permission the caller doesn't hold stays in the
  list, unavailable with the reason, because the server would refuse it. Custom roles come from `GET /roles`, read with
  `roles:read`; it exists only on a build with custom roles, so elsewhere only publisher and reader are offered. Edit sends
  only what changed; nothing changed is a form error, not a request. Creating opens the new principal's page.
- **Turn off** (`confirm-dialog`, one click): its tokens stop working and are kept. **Turn on** is a plain dialog with a
  primary action, since it isn't destructive. "Turn off" is the content standard's word for "disable".
- **Delete** (`confirm-dialog`, typed name): says its tokens are permanently revoked and that trust policies naming it stop
  matching.
- **Principal page** (`?principal=<id>`, in place of the list): object header with breadcrumbs (Service principals > name),
  status badge and description; header actions Edit and an overflow with Turn off or on and Delete, always at the right.
  Create token is the Tokens section's own action, in the same place with or without tokens (the empty state carries a
  primary one too). The header's parts are direct children (arrays, never fragments or wrapper components), or the page
  header files them as body content. A turned off principal shows a warning with Turn on, and Create token is
  unavailable with the reason. The role links to its Roles page (`?role=<id>`, with `roles:read`, else text); a token's
  registries link to their Mirrors or Hosted drawer, and its permission keys are one mono pill each, grouped by verb class. Facts: role, status, tokens ("3 tokens", the server's `token_count`, so it is exact however
  many pages the token list has), created, turned off at, id (copy). Creating or revoking a token refreshes the principal and
  the list as well as its tokens, so both counts follow. Tokens table as on the
  Account page (name, scope, created, last used, expires) with Revoke (`confirm-dialog`, typed when used in the last 24 hours).
- **Create token page** (`?principal=<id>&form=token`): the personal token form (`account/token-form.tsx`) with a narrower
  catalog: only registry permissions within the principal's role and held by the caller are offered. The role's permissions
  come from its record in `GET /roles`, or, for publisher and reader on a build without it, from the catalog's verb classes
  (pull, plus publish for publisher). A custom role that can't be read leaves the list unnarrowed with a note; the server
  then checks. Registries: none chosen sends `registry_scope: "all"`. Lifetime follows the tenant default and ceiling like a
  personal token (`GET /me`). The new token's secret is shown once in the shared reveal dialog, back on the principal's page.
  Leaving with changes asks first (router blocker); Cancel and a successful create don't.

## Errors, inline

- Create or edit: role `422` on the role field ("This role can't limit a service principal..."), `403 permission_escalation`
  on the role field with the refused keys in the form error, `409` name on the name field, `403` and `404` in the form error.
- Create token: outside the role (`422`) and not a registry permission (`422`) name the keys in the form error; turned off
  (`409`) says to turn it on; every registry not held (`403`, `registry_scope`) lands on the registries field; anything
  else (`403` permissions, registry, lifetime) is the personal token form's own handling.
- Turn off, turn on, delete and revoke keep their dialog open with the reason.

## Access

Reads need `service_principals:read` (admin, auditor): without it the page shows the no-permission state and requests
nothing. Every write and the create token page need `service_principals:write` (admin); without it each control is drawn
unavailable with the reason, and the create token page explains instead of drawing the form. A `403` from the server shows the
same no-access state; a `501` says the deployment keeps no service principals.

## Activity

The feed labels `service_principal.create`, `.update`, `.delete`, and names a principal actor (`service_principal:<id>`) by
name from this tenant's principals when the caller holds `service_principals:read`, otherwise by the start of its id. A
workload identity exchange made as a principal adds the CI actor from the event's `metadata.ci_actor`. See
`../activity/README.md`.

## API gaps

- `GET /roles` exists only with custom roles; without it only publisher and reader can be chosen.
- "Service principal" isn't in the glossary (`contributing/glossary.md`) yet.

## Files

`service-principals.tsx` (page: list, principal, create token page, dialogs, reveal), `columns.tsx`, `principal-dialogs.tsx`
(create and edit, turn off, turn on, delete), `principal-detail.tsx` (header parts, facts, tokens and revoke), `mint-token.tsx`,
`service-principals-model.ts` (ceiling roles, the create token catalog, reading refusals), `service-principals-state.ts`,
`service-principals.messages.ts`; `lib/queries/service-principals.ts`, `lib/types-service-principals.ts`.

## Tests

`service-principals-model.test.ts`, `service-principals.test.tsx` (list, gates, create with role rules and refusals, edit,
turn off and on, delete, principal page, revoke, create token with permission limits, the secret once, refusals),
`service-principals.pseudo.test.tsx`. Mocked e2e: `e2e/app/service-principals.spec.ts` with
`e2e/app/fixtures/service-principals.ts`.
