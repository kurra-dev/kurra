# Access > Workload identity (CI)

`/access/workload-identity` (`WorkloadIdentityPage`). Workload identity lets a CI job trade the identity token its own
platform issues (an OIDC token) for a short-lived kurra token, so no secret is stored in CI. A trust policy names the jobs
that may do that and what the token they get can do. A policy belongs to a tenant and runs as one of its service
principals. Nav entry `access.workload-identity` with `permission: workload_identity:read` and
`entitlement: workload_identity`. Enterprise feature: the API is in `enterprise/internal/workloadidentity`.

## What the person can do

| Action            | API                                                                       | Needs                                                            |
| ----------------- | ------------------------------------------------------------------------- | ---------------------------------------------------------------- |
| See the ledger    | `GET /tenants/{t}/workload-identity/trust-policies`                       | `workload_identity:read` (admin, security_manager, auditor)      |
| Pick a provider   | `GET /tenants/{t}/workload-identity/providers`                            | `workload_identity:read`                                         |
| Add a policy      | `POST /tenants/{t}/workload-identity/trust-policies`                      | `workload_identity:write` and `service_principals:write` (admin) |
| Edit a policy     | `PATCH .../trust-policies/{id}`                                           | the same                                                         |
| Test a policy     | `POST .../trust-policies/test` (a dry run: mints and records nothing)     | `workload_identity:read`                                         |
| Delete a policy   | `DELETE .../trust-policies/{id}`                                          | `workload_identity:write`                                        |
| Read the lifetime | `GET /organizations/{o}/settings` (`workload_identity_token_ttl_seconds`) | `org_settings:read`; edited under Operational limits             |

The form also reads the tenant's service principals, the permission catalog, the roles and the registries.

Matching runs across the organization: an exchange picks the most specific policy of any tenant. So the dry run says when
another tenant's policy would win (`winner_in_other_tenant`) without naming it, and a policy that ties another tenant's is
refused (409) without naming that one either.

## The ledger

Newest first, a page of 50 with Load more (keyset cursor), `meta.total` for the result announcement. Columns: policy
(repository, provider tag, a "Pattern" tag for wildcards, "Principal deleted"), what it trusts in words (any branch or tag,
only `refs/heads/main`, refs matching a pattern, the environment), runs as (service principal), what the token can do
(permission count, all or N registries) and who added it and when (`Timestamp`). Search and the Provider filter are server
filters (`q`, `provider`) kept in the URL. The token lifetime is the organization's, one sentence above the ledger with a
link to Operational limits when the person can read the organization's settings: it is not per policy.

States: loading, empty (what workload identity is, with Add), no match, read only (Add unavailable with the reason), no
provider on this server, load error with retry, forbidden (403), and locked (a server that answers 403 "not licensed").

## Overlays (search params, all prefixed `wi`)

| Param               | Opens                                                |
| ------------------- | ---------------------------------------------------- |
| `wiPolicy`          | the inspector (non-modal beside the ledger at 1280+) |
| `wiNew=add`         | the Add form (a drawer)                              |
| `wiEdit`            | the Edit form                                        |
| `wiDelete`          | the typed delete confirmation                        |
| `wiQ`, `wiProvider` | the ledger's filters                                 |

The route validates them with `validateWorkloadIdentitySearch`. Opening one overlay clears the others; closing replaces the
history entry.

## The inspector

Facts (provider, the platform's own names for repository, ref and environment, bound ids, tenant, service principal,
permissions, registries by name, who and when, the id with copy), then "Use it from CI" (the organization's exchange
address, the provider id to send, the audience every token must be requested with, the issuer, an example subject, each
with copy), then "Test this policy": sample repository, ref and environment (prefilled from the policy, wildcards filled
in) are sent to the dry run, and the answer reads as used, a more specific policy wins (or one of another tenant), or the
first condition that fails ("it wants ref refs/heads/main, the job has refs/heads/dev"). Edit and Delete are in the footer.

## The form

Provider (from the providers endpoint, fixed when editing), the repository, ref and environment in the provider's own words
and examples, with a live hint (matches anything, exactly this, or every value that fits), optional numeric repository and
owner ids (GitHub Actions), the tenant (read only), the service principal (turned-off ones are listed but not choosable),
the registry scope (all, or chosen registries) and the permissions. Only registry permissions that the person holds and the
principal's role grants are offered; "Start from" fills the usual sets and re-applies when the principal changes until the
person edits the list. Client checks mirror the server's (repository required and not only wildcards, no spaces, brackets
or backslashes, 255 characters, no wildcard in an environment, numeric ids). Server refusals land where they can be fixed:
422 details on their field, 403 `permission_escalation` lists the keys, a 422 for permissions outside the role lists them,
409 explains the overlap with another policy, or with another tenant's.

Edit sends only what changed. Changing the repository without touching the ids drops the old binding on the server.

## Delete

Typed confirmation of the repository. It says CI jobs that match stop getting tokens, tokens already issued keep working
until they expire (within the lifetime), a less specific policy would apply instead, and that it is audited.

## Tests

`workload-identity-model.test.ts` (params, patterns, drafts, requests, refusals, dry-run verdicts),
`workload-identity.test.tsx` (ledger, paging and search, states, inspector, the dry run, add per provider with validation
and refusals, edit, delete, read only), `workload-identity.pseudo.test.tsx` (no untranslated text). End to end:
`e2e/app/access-workload-identity.spec.ts` with `e2e/app/fixtures/workload-identity.ts` (axe light and dark, narrow width,
add, edit, delete, test, states, and that the organization settings have no such section).

Known dev warning: the Add and Edit form is a drawer with more than five fields (DRW-10). It stays a drawer so the ledger
stays in view.
