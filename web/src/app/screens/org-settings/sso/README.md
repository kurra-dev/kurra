# Single sign-on (Organization > Settings, section `sso`, anchor `#sso`)

Identity provider connections (OpenID Connect and SAML) for the organization, and the sign-in rules (bindings in the API) that turn
what the provider says about a person into a role per tenant. Registered in `../sections.ts` as one entry:
`requires: { permission: "sso_connections:read", entitlement: "sso", edition: ["enterprise", "saas"] }`. Owners hold
`sso_connections:write`; auditors read. Without the plan flag the page draws the locked state (this component never renders, so it
requests nothing); on the open-source build the page shows the edition note instead; without the read permission the section is
left out. Enterprise code: `enterprise/sso` (handlers, store, login and provisioning).

The console is organized by perspective:

- **Organization** (this section): the connections and their inspector, with the organization roles the config file gives
  shown read-only in the config file's connection.
- **Tenant** (Organization > Tenants, a tenant's inspector): that tenant's rules, edited there and only there
  (`tenant-rules.tsx`, see `../../tenants/README.md`).

## What the person can do

| Where              | Does                                                                                                  | API                                                                                                    |
| ------------------ | ----------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| List               | Connections: name, type tag, status, created. Add OpenID Connect, Add SAML                            | `GET`, `POST .../sso-connections`                                                                      |
| Inspector          | Facts, the values to enter at the provider (copy controls), the config file's organization roles      | `GET .../{id}/org-role-rules` (config file's connection only)                                          |
| Edit               | Name and how kurra reaches the provider (issuer, client ID, scopes; SAML URL, entity IDs, cert)       | `PATCH .../sso-connections/{id}`                                                                       |
| Replace secret     | New client secret (OpenID Connect). Write-only: never shown, never cached (`gcTime: 0`)               | `POST .../{id}/rotate-secret`                                                                          |
| Enable and disable | A disabled connection refuses every sign-in                                                           | `PATCH .../{id}` (`enabled`)                                                                           |
| Delete             | Typed name; says what happens to the people it provisioned                                            | `DELETE .../{id}`                                                                                      |
| Tenant inspector   | One tenant's rules: add, edit, delete, move up or down, set or clear Anyone else                      | `POST`, `PATCH`, `DELETE .../{id}/bindings[/{binding}]`, `PUT .../{id}/tenants/{tenant}/binding-order` |
| Account links      | In the inspector: accounts waiting to be linked; Link an account (by email, optional subject), Revoke | `GET`, `POST .../{id}/pending-links`, `DELETE .../{id}/pending-links/{link}`                           |

## Account links

A new identity provider subject whose email names an existing account is refused unless an owner linked that account to the
connection first: an email match alone never grants an account. A link is used by one sign-in, then gone; it expires after 7 days;
with a subject (OpenID Connect `sub`, SAML NameID) only that identity may use it. Using it replaces the account's earlier identity on
the connection and ends its sessions and API tokens, which is also how an account whose identity provider user was re-created gets
back in. Links are runtime data, so they are editable on a config file's connection too. The dialog is the `ssoLink` param (the connection's id);
owners only. On a self-hosted server nobody may be able to sign in yet after a switch of login type: the operator arms the first
links with `kurra sso link --email ...` on the host.

This holds on every connection, made in the console or in the config file, and for accounts an admin added by email that have
never signed in. When there are such accounts (`GET .../{id}/pending-links/unclaimed`) and some have no live link on the
connection, the section says how many, with Link all (`POST .../{id}/pending-links/unclaimed`), which arms a link for each.

Overlays are search params of the page, owned by this section and prefixed `sso`: `sso` (inspector), `ssoNew` (`oidc` or `saml`),
`ssoEdit`, `ssoSecret` and `ssoDelete`. The page hands them to the section as `search` and `onSearchChange`
(`OrgSettingsSectionProps`); without a router (a test) the section keeps them itself (`sso-hooks.ts`, `useOverlay`). With several
connections a tenant's inspector shows a connection select; with one, its name.

Values to enter at the provider come from the server (`login_url`, `callback_url`, `acs_url`, `saml_sp_entity_id`,
`metadata_url`), built from the instance's own base URL, so a reverse proxy cannot make them differ from what login uses. On SaaS
the sign-in page does not list SSO connections: which organization a person belongs to is unknown before they sign in, so people
start from the connection's sign-in link. A self-hosted server's sign-in page offers its one configured connection.

## Self-hosted: set in the config file

Outside SaaS (the organization's `edition` from the entitlements is `oss` or `enterprise`) the server's config file defines the
connections (`auth.mode`, `auth.oidc` / `auth.saml`, `auth.mapping.org_roles`; changes apply on restart) and every connection
mutation answers 409 `config_managed`. The connection is then read-only: an info note says where it is set (and that tenant rules
are edited under Organization > Tenants); the Add buttons, the empty state's Add and the inspector footer (Delete, Disable or
Enable, Replace secret, Edit) are not drawn, and those dialogs do not open from the address. **Rules stay editable** on every
edition: they live in the database, not the config file. While the edition is unknown (loading, unreadable) the controls stay and
the server decides. A connection with `managed: true` carries a "From config file" badge in the list and the inspector, and its
inspector lists, read-only under "Organization roles (from the config file)", the attribute values the config file maps to an
organization role (owner, auditor or viewer); the inspector of a connection that is not managed shows no such section and never
requests them. Each rule's role name links to `/organization/members#organization-roles`, where that role's permissions are
listed (a plain click navigates in the app; the section takes focus).

## The rule model

A rule gives people whose IdP attribute (an OpenID Connect claim such as `groups`, or a SAML attribute) holds a value, matched
exactly (any entry of a list), one role in **one** tenant. Both attribute and value empty make the tenant's catch-all, "Anyone
else": everyone the connection signs in whom no other rule matches. Each tenant has its own ordered list; at sign-in the **first**
matching rule decides that tenant's role, and the catch-all applies only when none matched. Tenants are independent of each other.
Without any rule nobody gets a tenant (organization owners from the config file can still sign in to the organization).

Changes: deleting a rule, or changing what it matches, removes the access it granted at once; a new role applies at once; a new
order applies at each person's next sign-in. Access granted by hand, or also granted by another connection, is left alone. Server
checks, shown on the field they name: the role is a system role or one of that tenant's custom roles (by name), one value once per
tenant and one catch-all per tenant (409), at most 200 rules per connection (422; Add a rule is unavailable at the limit). Only
owners (`sso_connections:write`) write; the controls are not drawn for anyone else.

## Files

`sso.tsx` (section), `connection-drawer.tsx` (inspector, with the config file's organization roles), `sso-dialogs.tsx` (connection
dialogs), `tenant-rules.tsx` (a tenant's rules, used by the Tenants inspector), `binding-dialogs.tsx` (add, edit, Anyone else,
delete a rule), `sso-pickers.tsx` (connection select, tenant role picker), `sso-model.ts` (pure rules), `sso.messages.ts`
(connections) and `sso-rules.messages.ts` (rules and organization roles).

## Deviations worth knowing

- Each tenant offers its system and custom roles, read from the organization (`GET /organizations/{org}/tenants/{id}/roles`,
  `org_tenants:read`), so an owner adds a rule in any tenant without working in it. An existing rule keeps its role in the picker
  even when it is no longer listed.
- One rule is added per dialog, in one tenant: the API's multi-tenant add is not offered.
- No wildcard or prefix match, no domain claims, no enforcement (SSO-required), no SCIM, no "test connection" yet.

## Tests

`sso.test.tsx` (list, add OpenID Connect and SAML with per-field validation and server 422, edit, replace secret, delete, inspector
values, the config file's organization roles in the inspector and none for other connections, the config file, locked, edition
note, forbidden, the managed badge), `sso-model.test.ts` (validation, grouping, moving), `sso.pseudo.test.tsx` (no untranslated text), `../../tenants/tenants.sso.test.tsx` (a tenant's rules),
`e2e/app/org-settings-sso.spec.ts` with `e2e/app/fixtures/org-settings-sso.ts`. Go: `enterprise/sso` (`bindings_test.go`,
`mapping_test.go`, `provision_test.go`, `routes_test.go`, `postgres/postgres_test.go`).
