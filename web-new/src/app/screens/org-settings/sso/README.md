# Single sign-on (Organization > Settings, section `sso`, anchor `#sso`)

Identity provider connections (OpenID Connect and SAML) for the organization, the rules that map what the provider says about a
person to tenants and roles, and a tester for them. Registered in `../sections.ts` as one entry:
`requires: { permission: "sso_connections:read", entitlement: "sso", edition: ["enterprise", "saas"] }`. Owners hold
`sso_connections:write`; auditors read. Without the plan flag the page draws the locked state (this component never renders, so it
requests nothing); on the open-source build the page shows the edition note instead; without the read permission the section is
left out. Enterprise code: `enterprise/sso` (handlers, store, login and provisioning).

## What the person can do

| Where                | Does                                                                                              | API                                                                       |
| -------------------- | ------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| List                 | Connections: name, type tag, status, created. Add OpenID Connect, Add SAML                        | `GET`, `POST .../sso-connections`                                         |
| Inspector            | Facts, the values to enter at the provider (copy controls), the mapping editor, the access tester | `GET .../mapping-rules`, `POST .../mapping-preview`                       |
| Edit                 | Name and how kurra reaches the provider (issuer, client ID, scopes; SAML URL, entity IDs, cert)   | `PATCH .../sso-connections/{id}`                                          |
| Replace secret       | New client secret (OpenID Connect). Write-only: never shown, never cached (`gcTime: 0`)           | `POST .../{id}/rotate-secret`                                             |
| Default access       | None (refuse) or one tenant and role, used only when no rule matches                              | `PATCH .../{id}` (`default_tenant_id`, `default_role`; both empty clears) |
| Enable and disable   | A disabled connection refuses every sign-in                                                       | `PATCH .../{id}` (`enabled`)                                              |
| Delete               | Typed name; says what happens to the people it provisioned                                        | `DELETE .../{id}`                                                         |
| Add mapping          | One attribute value to one to three (tenant, role) pairs, saved together                          | `POST .../{id}/mapping-rules`                                             |
| Remove mapping       | One tenant and role off a value, after a confirmation                                             | `DELETE .../{id}/mapping-rules/{rule}`                                    |
| What would they get? | `name=value` lines, evaluated by the server without changing anything                             | `POST .../{id}/mapping-preview`                                           |

Overlays are search params of the page, owned by this section and prefixed `sso`: `sso` (inspector), `ssoNew` (`oidc` or `saml`),
`ssoEdit`, `ssoDefault`, `ssoSecret`, `ssoDelete`, `ssoMap` (+ `ssoMapAttr`, `ssoMapValue` to add a tenant to an existing value),
`ssoUnmap`. The page hands them to the section as `search` and `onSearchChange` (`OrgSettingsSectionProps`); without a router
(a test) the section keeps them itself (`sso-hooks.ts`, `useOverlay`).

Values to enter at the provider come from the server (`login_url`, `callback_url`, `acs_url`, `saml_sp_entity_id`,
`metadata_url`), built from the instance's own base URL, so a reverse proxy cannot make them differ from what login uses. The
sign-in page does not list SSO connections: which organization a person belongs to is unknown before they sign in, so people
start from the connection's sign-in link.

## The mapping model

One IdP attribute (an OpenID Connect claim such as `groups`, or a SAML attribute, matched by name or friendly name) maps to one
or many (tenant, role) pairs. A rule is one row: `connection`, `attribute`, `match` (`exact`), `value`, `tenant_id`, `role`.
Several rows may share an attribute and value (one value, many tenants); the same attribute, value and tenant twice is a 409.

At every sign-in the server:

1. Reads the values of every attribute the rules name (a list claim contributes each member; a dotted name such as `realm.roles`
   reads a nested claim when no claim has that exact name).
2. Takes every rule whose attribute holds exactly the rule's value (case sensitive, no wildcards). The person gets the **union**
   of all their (tenant, role) pairs.
3. A membership holds one role, so when two matching rules name different roles for the same tenant the role with **more
   permissions** wins; equal counts go to the role name that sorts first. The result is ordered by tenant id, so it is
   deterministic.
4. If **no rule matches**, the connection's **default access** applies when it has one. Otherwise the sign-in is refused (HTTP 403
   page, audited `sso.login.denied`): **no match means no access**. The default never adds to what rules grant. A connection
   created before mappings existed keeps its old default tenant and role as its default access, so it behaves as before until
   rules are added.
5. Drops any grant whose tenant is gone or belongs to another organization, or whose role no longer resolves in that tenant
   (audited, never fatal to the others).
6. Creates the user and the memberships (counting against the organization's seat limit: a new person at the limit is refused;
   someone already in the organization takes no new seat) and starts the session in the connection's default tenant if granted,
   else the first granted tenant.

**Reconciliation.** Memberships the connection granted are recorded (`sso_memberships`), and every later sign-in compares them
with what the rules now say: a grant no longer earned is removed, a role the rules changed is updated, a new one is added. It
touches **only what SSO granted**: a membership that exists without a record was granted by hand and is never changed or removed
(even when a rule also names it); a role changed by hand after SSO granted it is left alone and its record dropped; a membership
another connection also grants stays; the only admin of a tenant is not removed (retried at the next sign-in). Deleting a
connection deletes its rules and records but keeps the access it gave, which then counts as granted by hand. Removing a member
ends their sessions and tokens in that tenant (`RemoveMember`); an existing session is otherwise not cut at the moment a rule is
deleted, it changes at the next sign-in.

**Writing a rule** (server checks, shown on the field they name): the tenant must belong to the connection's organization; the
role must be a system role or one of that tenant's custom roles (custom roles are tenant-scoped, so the role list follows the
tenant picked); the caller must hold every permission of each role (403 `permission_escalation`, explained in the dialog); a
connection holds at most 200 rules; one request holds at most 20 targets and each tenant once. Rules, default access changes,
connection changes and secret rotation are audited (`sso.mapping_rule.create|delete|create_refused`, `sso.connection.*`,
`sso.provision.grant|revoke`), never with a secret.

## Layout and states

Section: intro and login-link note, the Add buttons (the primary steps back to secondary while the empty state carries its own),
a ledger table (`scroll="self"`, `isolate`). The inspector is a non-modal panel at wide widths and a dialog at narrow ones
(`dismissOnOutsidePress`, header X, wrapping footer: Delete, Disable or Enable, Replace secret, Edit). A connection that is
disabled says so in a banner. States: loading, list error (with Try again except on 403), empty, read-only (controls
unavailable with the reason), locked, edition note.

## Deviations worth knowing

- The add mapping dialog holds up to three pairs; the design system warns in development (DLG-11) that a dialog holds at most
  five fields, which a second pair passes. Further tenants are added to the value afterwards ("Add tenant"), one dialog at a
  time. A drawer form would hold more but would stack a second drawer on the inspector.
- Custom roles are tenant-scoped, so a role is stored by name and resolved per tenant at write and at sign-in. Renaming or
  deleting a custom role a rule uses makes that grant skipped (audited) until the rule is fixed.
- No wildcard or prefix match, no domain claims, no enforcement (SSO-required), no SCIM, no "test connection" yet.

## Tests

`sso.test.tsx` (list, add OpenID Connect and SAML with per-field validation and server 422, edit, default access, replace
secret, delete, inspector values, mapping one value to many tenants, escalation and conflict errors, removal, the tester, locked,
edition note, forbidden), `sso-model.test.ts` (validation, grouping, claim lines), `sso.pseudo.test.tsx` (no untranslated text),
`e2e/app/org-settings-sso.spec.ts` with `e2e/app/fixtures/org-settings-sso.ts` (axe light and dark with the inspector open,
narrow width, outside press, add, mapping, tester, locked, read-only). Go: `enterprise/sso` (`mapping_test.go`,
`provision_test.go`, `admin_test.go`, `routes_test.go`, `postgres/postgres_test.go`).
