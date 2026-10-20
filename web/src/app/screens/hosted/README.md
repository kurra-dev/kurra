# Hosted page (`/registry/hosted`)

Route: `routes/_authenticated.registry.hosted.tsx` (search params `tab`, `q`, `eco`, `state`, `sort`, `dir`, `registry`, `edit`, `new`). Nav item
`registry.hosted` (`implemented: true`), section Registry, entitlement `hosted_registry` (shown locked with "Hosted registry is not included in this plan." on a plan
without it; the page still opens, because reading and cleaning up stay available), no nav permission (the list needs `registries:read`, which the page checks).

## Functional requirements (the model, from the Go code)

Sources: `internal/api/registries.go`, `ever_hosted.go`, `registry_reservations.go`, `internal/registries/*`, `internal/reservations`, `internal/entitlement`
(`FeatureHostedRegistry`), `internal/rbac/permissions.go`, the `internal/*hosted` packages and `docs/<ecosystem>/*.md`, `docs/openapi/swagger.json`. The registry
resource, its fields, errors and lifecycle are described in `../mirrors/README.md`; what is specific to **hosted** is below.

**What a hosted registry is.** A registry with `kind: "hosted"`: kurra is the origin. Clients publish packages to it (with the ecosystem's own client, or through
kurra's admin upload API where the ecosystem has no push protocol) and install from it. kurra stores the content in the **tenant's bucket** under the prefix
`<registry id>/` (`registries.StoragePrefix`) and serves it from there. Every one of the 14 ecosystems can be hosted.

- **Publish and install routes**: path-addressed ecosystems are served at `<base>/<ecosystem>/<slug>/` on kurra's host; Docker, Terraform and OCI Helm
  (`settings.oci`) on their own host `https://<slug>.<registry base domain>` (the deployment needs `KURRA_REGISTRY_BASE_DOMAIN`, else `422` on `ecosystem`).
  Native client publish: npm, PyPI (`/legacy/`), Maven (PUT), NuGet (`/v3/push`), Cargo, RubyGems, Docker/OCI push, OCI Helm push, classic Helm (`POST
/helm/<slug>/api/charts`). Admin API upload (`POST /api/v1/tenants/{t}/registries/{id}/<kind>`, multipart): `go-modules`, `composer-packages`,
  `terraform-modules`, `terraform-providers`, `apt-packages`, `rpm-packages`, `apk-packages`, `helm-charts`. Auth is a kurra token (Bearer, or Basic with the token as the password;
  Cargo and RubyGems send it raw) holding the ecosystem's publish permission, `<ecosystem>:publish` in every ecosystem (`npm:publish`, `pypi:publish`,
  `maven:publish`, `nuget:publish`, `cargo:publish`, `rubygems:publish`, `oci:publish`, `helm:publish`, and for the admin uploads `go:publish`, `composer:publish`,
  `terraform:publish`, `apt:publish`, `rpm:publish`, `apk:publish`). Removing content from a hosted registry is `<ecosystem>:delete` (admin only); restoring and
  the registry's own lifecycle are `registries:admin`.
- **Create** (`POST`, `registries:admin`, **and a plan that includes hosted registries**, entitlement `hosted_registry`): `ecosystem`, `kind: "hosted"`, `slug`,
  optional `display_name`, `retention_days` (1 to 3650, default 30), `settings`. A hosted registry takes **no** `upstream_url` or `upstream_credential_id`
  (`422`). `strict_mode` is not accepted at creation: it starts **on**. Without the plan the server answers `403 quota_exceeded` ("creating a hosted registry
  requires a license that includes hosted registries", the server's own wording). The slug is immutable and never reused.
- **Strict mode** (`PATCH strict_mode`, needs the plan): on (the default), only names a **reservation** of this registry covers can be published (anything else is
  `403` on the first publish); off, any name can be published except a name one of the tenant's mirrors already serves. So a new registry publishes nothing until a
  name is reserved or strict mode is turned off.
- **Reservations** (`GET/POST/DELETE /registries/{id}/reservations`, `registries:admin`; adding needs the plan): a name pattern in the ecosystem's unit (npm
  scope `@acme` or a name or glob, Maven groupId prefix, NuGet id prefix, Composer vendor, Terraform namespace, Go module path prefix, Docker repository prefix,
  Helm chart name prefix, a name or glob for apt, rpm, apk, PyPI, Cargo and RubyGems). Reservations are unique across the organization: an overlap is `409` naming the
  other reservation only when it is the tenant's own. A pattern that covers a package another hosted registry of the tenant holds is `409`; the other tenants' registries count only for an organization-wide reservation, whose `409` names nothing. For one exact name a public mirror
  already serves the server answers `409` unless `shadow_public_override: true` (recorded in the audit log); a scope, vendor, namespace or glob only returns
  `warnings` in the `201`. The list response carries `strict_mode`.
- **Settings** per ecosystem (hosted): `attestations` (`ignore`, `accept` default, `require-valid`) for PyPI, npm and Maven (shown as the PEP 740 attestations for PyPI and as Provenance for npm and Maven), and `attestation_publishers` for the same three (a list of signer patterns, shown as Allowed publishers right after the policy); Maven `version_policy` (`release`, `snapshot`, `mixed` default)
  and `signature_policy` (`verify` default, `require`); RPM, apk and apt `signing` (`none` default, `tenant`), apk also `repositories` and `architectures`, apt also `architectures`, `origin`, `label`,
  `valid_until_days` (1 to 365); Docker and Helm `gc_grace_hours` (1 to 720, default 24) and `untagged_retention_days` (1 to 3650); Helm `signature_policy` (`verify` default, `require`; shown as Provenance policy, ahead of the garbage collection settings) and `oci` at creation. Terraform has
  none for hosted. Registered signing keys (`/signing-keys`) and pending Release or repomd signatures are separate endpoints not on this page.
- **Lifecycle**: soft delete with `retention_days` restorable, `POST restore`, `POST purge` (`registries:hard_delete`, irreversible), exactly as for mirrors. Removing,
  restoring and purging are allowed whatever the plan; so is releasing a previously published name and removing a reservation. The retention job purges what is past
  retention.
- **Previously published names** (`GET /tenants/{t}/ever-hosted`, `DELETE ...?ecosystem=&name=&confirm=`, `registries:admin`): every name ever published to a hosted registry of
  the tenant: `ecosystem`, `name` (normalised; Maven `groupId:artifactId`), `first_published_at`, `first_registry_id`. The tenant's **mirrors refuse to serve these
  names** (hostname-addressed registries and classic Helm excepted): this is the dependency-confusion guard. The list is cursor paged (`ecosystem` filter only). Release
  removes a name so mirrors can serve it again: allowed outright when every version was purged from every hosted registry, else `409 conflict` with a `confirm` detail until
  `confirm=true`; `404` when the name is not in the record; `422` for a bad ecosystem or name. The audit event records `all_versions_purged` and `confirmed`. A reservation
  that covers the name keeps denying it.
- **Gates**: read `registries:read`; create, edit, remove, restore, reservations and previously published names `registries:admin`; purge `registries:hard_delete`; entitlement
  `hosted_registry` for create, strict mode and adding a reservation (a lapsed plan keeps everything else).
- **Storage**: the bucket is the tenant's own (`GET /tenants/{t}/bucket`, `bucket:read`, `404` = none configured). Per-registry usage (object or byte counts) is not in
  the API.

Not in the API (so not on the page): `strict_mode` at creation, per-registry storage or artifact counts (the public base URL and registry base domain come from `GET /api/v1/discovery`, and a registry's own `hostname` is
shown as it is), a list of what is published in a registry (only per-ecosystem endpoints such as `helm-charts`), a
publisher or token scope for a hosted registry.

## Design

One page, two sections as **tabs** (`Registries`, `Previously published names`; the tab is `?tab=names`), so only one self-scrolling ledger is on screen: two page-scroll tables on
one page stack their sticky headers (the earlier bug), and each ledger here is `scroll="self"` and `isolate`. The first use of the shared `Tabs` (panel variant).

- **Header**: title "Hosted", description, primary "Create hosted registry" (unavailable with "Requires registries:admin", or with the plan reason when the plan lacks hosted
  registries; secondary while the first-use state carries its own, EMP-02).
- **Above the tabs**: a plan note when the plan lacks hosted registries (what stays available and what does not), and the storage line: "Everything published is kept in
  the tenant's bucket <name>" (read with `bucket:read`), or a warning with a link to configure the bucket when there is none (a `404`). The bucket itself is configured in the
  tenant page of the previous web console until a Settings page exists in this app.
- **Registries tab**: the toolbar (search, Ecosystem and Show multi-filters as `FilterMulti`, Refresh, applied chips) and a ledger: Status (icon, same states as Mirrors), Name
  (opens the drawer), Ecosystem tile, **Publish and install at** (the URL, mono, with a `CopyControl`), Strict mode (a tag when on), Retention, Created, row menu (Open,
  Copy address, Edit, Remove or, when removed, Restore and Purge content; each unavailable with its permission).
- **Create dialog** (CEF-01, four controls): Ecosystem (a select; Helm twice for OCI vs chart repository), Name (optional), Slug (the hint says before submit that it **cannot be
  changed and is never reused, even after removal**, with the live URL; hostname-addressed ecosystems say they need the registry base domain), Retention. A note says strict
  mode starts on and names must be reserved after creating it. Without the plan the primary is unavailable with the reason (and a server `403 quota_exceeded` is shown in the
  summary if it still happens). `409` lands on the slug, `422` details on their fields.
- **Drawer** (inspector, DRW-08): banners for removed or purged, the server's warnings, facts (status, ecosystem, **address with Copy**, strict mode with what it means, retention,
  **stored at `<bucket>/<registry id>/`**, slug "Fixed and never reused", settings, created, updated, removed, id), then **Publish and install**: a tabbed code block with
  Configure, Publish and Install for the registry's ecosystem (14 ecosystems, from `registry-common/snippets.ts`, unit tested; tokens are `$KURRA_TOKEN` or `<KURRA_TOKEN>`, never a
  literal), a note when the ecosystem uploads through the admin API instead of a native client, and a strict-mode note; then **Reserved names**: the list, an add form (name or prefix
  with an ecosystem-specific hint, an override checkbox for one exact name a mirror already serves, warnings from the server shown after adding), remove per row with a note that it
  deletes nothing already published. An empty list with strict mode on says nothing can be published. Footer: Edit, Remove, Restore, Purge content (no Close button: the header X, Escape and a press outside close it; the footer wraps).
- **Edit page** (shared with Mirrors; always a page, whatever the control count, so every registry is edited the same way): name, **strict mode** (a switch; fixed with the reason when the plan lacks hosted registries), retention, and the ecosystem's settings
  (PyPI, npm and Maven attestations and allowed publishers; Maven version and signature policy; apt, RPM and apk signing and apt Release validity; Docker and Helm garbage collection). Only changed fields are sent.
  Saving a list of allowed publishers that accepts more signers than before (a pattern added to a list that has some, or the list cleared) asks first, in the same confirmation the Policies screen uses for a looser tenant setting ("Accept more publishers?", Cancel keeps the form as it is); a first entry, a removed entry and an untouched list save without asking, because an empty list accepts every signer.
- **Remove, Restore, Purge**: as for mirrors (`registry-common/lifecycle-dialogs.tsx`), with hosted copy: removal states the restore window and that the slug stays taken; purge says
  the published packages are deleted and that **their names stay in the previously published names list** until released.
- **Previously published names tab**: a short explanation (the dependency-confusion guard), the toolbar (search, Ecosystem filter, Refresh) and a ledger: Ecosystem, Name (mono), First published
  (shared `Timestamp`), First published to (the registry's name when it is in the list, else "A registry that no longer exists"), row menu "Release name". Search and the ecosystem filter
  are client side (the endpoint filters one ecosystem only); every page is read. **Release** is a typed confirmation (G-57): it says what releasing lets mirrors do (serve a package of
  that name again) and the dependency-confusion risk, that a reservation keeps denying it, and that the release is recorded in the audit log with who confirmed it (the API has no free-text
  reason, so the audit event is the note). The first attempt does not send `confirm`; a `409` turns the same dialog into "Versions may still be hosted" with the button "Release anyway",
  and the same typed name then sends `confirm=true`.
- **States**: loading skeleton; list failing: the table's error with Try again; one state failing: the rows that loaded stay, with a warning above; empty tenant: **first-use state that explains
  what a hosted registry is** (kurra is the origin, not a cache; pipelines push, teams install) with Create, or the plan wording when the plan lacks it; no `registries:read` or `403`:
  no-permission with the reason and no request; names tab without `registries:admin`: its own no-permission state (the tab trigger is unavailable with the reason); read-only: everything visible.
- **Announcements**: the table's count line, the result count after a filter change announced once (politely, per tab), one toast per action.

Spec rules that drove this: PGH, TLB, TBL (ledger, identity, status column, sort, priorities, empty, error), TAB (panel tabs, unavailable tab with the reason), ECO-01, CEF-01, G-12, G-39,
G-44, G-49 (unavailable with the reason), G-52 (the locked feature named), G-53 (nothing secret shown or typed), G-57/CFM (typed confirm for remove, purge and release), DRW-08, MNU-02, EMP
(first-use explains, no-match, no-permission, error, locked), OVS-16 (overlays and the tab in the URL), FLD-04, CPY (copy control for every address), COD (code block with tabs, placeholders
marked), shared `Timestamp` for every time.

## Decisions

- **Plan-locked is a state, not a hidden page.** The nav item is marked locked (entitlement `hosted_registry`), but the page opens: the API keeps reading, removing, restoring, purging and releasing
  names available when a plan lapses, so hiding the page would strand a downgraded organization's content. The entitlement is read from `GET /organizations/{o}/entitlements` (`hosted_registry`,
  added to `Entitlements`), or, for a caller without an organization role, from the tenant's view `GET /tenants/{t}/entitlements`
  (`tenants:read`); while it loads, and when neither is readable, nothing is locked and the server decides.
- **The bucket link needs an organization role.** The bucket is configured on the tenant's page under Organization
  (`org_tenants:read`), so without that key the no-bucket warning has no link and says an organization owner can set it.
- **Strict mode is edited, not chosen at creation** because the API has no field for it on create (it defaults on). The create dialog says so, and the drawer says what an empty reservation list means.
- **Reserved names live in the drawer**, not a separate page: with strict mode on they are the registry's publish allowlist, and the person who creates a registry needs them at once.
- **Storage is one line plus a drawer fact**, not a column: every registry of the tenant is in the same bucket, so a column would repeat one value. The drawer shows the exact prefix.
- **Snippets are per ecosystem and per kind** (Configure, Publish, Install), derived from the docs and the hosted handlers. Where an ecosystem has no push protocol (Go, Composer, Terraform, apt, RPM, apk) the
  Publish tab is the admin upload call and a note says it needs an admin token. The base URL is the deployment's public base URL (`GET /api/v1/discovery`, the browser's origin until it answers) for path-addressed registries; hostname-addressed ones use
  their own host from the registry.
- **No signing keys, pending Release or repomd, tombstones, per-version remove, yank, deprecate or abandoned UI**: these are per-ecosystem operations on content, a later task. The page covers the
  registry resource, reservations and the previously published names.

## Files

`hosted.tsx` (page: gates, data, tabs, toolbar, ledger, overlays), `columns.tsx`, `hosted-drawer.tsx`, `reservations-section.tsx`, `ever-hosted.tsx` (the previously published names tab and the release dialog),
`hosted-model.ts` (filter, sort, hrefs; tested through the page), `hosted-state.ts` (`validateSearch`), `hosted.messages.ts`; shared in `../registry-common/` (create and edit dialogs, remove and purge,
snippets, settings model, status icon); queries in `lib/queries/registries.ts` and `lib/queries/hosted.ts`; types in `lib/types-registries.ts`.
Tests: `hosted.test.tsx`, `../registry-common/snippets.test.ts`, `../registry-common/registry-model.test.ts`, `e2e/app/hosted.spec.ts` (fixtures in `e2e/app/fixtures/registries.ts`).
