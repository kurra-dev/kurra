# Mirrors page (`/registry/mirrors`)

Route: `routes/_authenticated.registry.mirrors.tsx` (search params `q`, `eco`, `state`, `sort`, `dir`, `mirror`, `edit`, `new`).
Nav item `registry.mirrors` (`implemented: true`), section Registry, no nav permission and no entitlement.

## Functional requirements (the new model, from the Go code)

Sources: `internal/api/registries.go`, `ever_hosted.go`, `upstream_credentials.go`, `artifact_upstream.go`, `internal/registries/*`
(`registries.go`, `settings.go`, `seed.go`, `slug.go`, `warnings.go`, `domain.go`), `internal/rbac/permissions.go`, `internal/entitlement`,
`enterprise/upstreamaccess/routes.go`, `docs/openapi/swagger.json`, and the commits `8fefe1d8`, `47901b94`, `d5eec949` that removed the old stores.

**What a mirror is now.** The old split (docker/helm `upstreams`, `apt-upstreams`, `composer-upstreams`, `rpm-upstreams`, the per-ecosystem
credentials, the `npm_upstream_url` tenant setting, the one-fixed-public-registry-per-ecosystem rule) is gone. One resource, a **registry**
(`/api/v1/tenants/{t}/registries`), covers all 14 ecosystems and has a `kind`: **mirror** (pull through and cache an upstream; what this page
manages) or **hosted** (kurra is the origin; see Registry > Hosted).

- Fields: `id`, `tenant_id`, `ecosystem`, `kind`, `addressing`, `slug`, `display_name`, `hostname` (hostname-addressed only), `settings`,
  `upstream_url`, `upstream_credential_id`, `retention_days`, `seed_key`, `state`, `created_at`, `updated_at`, `deleted_at`, `purged_at`,
  `content_deleted_at`, and two computed read-only fields: `credential_recommended` (a Docker Hub mirror with no credential) and `warnings`
  (strings: anonymous Docker Hub pull limit, anonymous Packagist dist downloads).
- **Addressing is decided by the server** from the ecosystem: `path` (served at `<base>/<ecosystem>/<slug>/`) for everything except Docker,
  Terraform and OCI Helm (`settings.oci = true`), which are `hostname` (served at `https://<slug>.<registry base domain>`, the full host in
  `hostname`). A deployment without a registry base domain refuses a hostname-addressed registry with `422` on field `ecosystem`.
- **Default mirrors.** Every tenant is given a mirror of each ecosystem's public upstream (`seed_key`: npm, PyPI, Maven Central, NuGet, Go module proxy,
  crates.io, RubyGems, Packagist, Docker Hub, Terraform Registry). They are ordinary rows: they can be edited and removed, and a removed
  default is never recreated. There is no default for apt, rpm, apk or helm. This replaces the old "built-in registries" table.
- **Identity is immutable.** `slug`, `ecosystem`, `kind`, `addressing` and `hostname` cannot change (`422` if sent on PATCH) because lockfiles
  record the URL. The slug is **never reused**, not even after the registry is removed (`409` "slugs are never reused").

Create (`POST`, `registries:admin`, audited as `registry.create`)

- `ecosystem` (one of 14), `kind: "mirror"`, `slug` (required; a lowercase DNS label: a-z, 0-9, hyphen, 1 to 63, no leading or trailing hyphen;
  a hostname-addressed slug also may not start with `xn--`, have hyphens at positions 3 and 4, or be a platform label such as `www`, `api`,
  `registry`), `display_name` (1 to 100, defaults to the slug), `upstream_url` (required for a mirror: absolute http(s), at most 2048, no userinfo,
  and not a loopback, link-local, private or unresolvable host unless the organization allowlisted it), `upstream_credential_id` (optional, must
  be a credential of this tenant: `422` on field `upstream_credential_id`), `retention_days` (1 to 3650, default 30), `settings` (per ecosystem,
  below).
- Errors: `409 conflict` with field `slug` ("already in use"), `422 validation_error` with `details[{field, message}]` for `ecosystem`, `kind`,
  `slug`, `display_name`, `upstream_url`, `upstream_credential_id`, `retention_days`, `settings.<key>`, `body`. The private-network refusal is
  a `422` on `upstream_url` ("must be a public, resolvable host: not loopback, link-local, or a private address"); a malformed URL is a `422`
  on the same field with a different message. The tenant's mirror limit is the effective `max_mirrors` the entitlements endpoints
  report (the tenant record carries no limit); `403 quota_exceeded` is that limit being reached.
- `settings` that apply to mirrors: Docker `blob_fetch_mode` (`cache_first`, the only choice offered: every layer is stored and checked before it is served; the
  retired `direct` is still accepted, means the same, and is reported as `cache_first`), Terraform `module_passthrough` (`allow` default or `block`), Helm `oci` (fixed at creation:
  OCI chart registry on its own hostname, or a classic chart repository at `/helm/<slug>/`), and for a classic Helm mirror
  `merge_pruned_versions` (bool) and `chart_hosts` (up to 32 hosts). Anything else is `422 settings.<key>`.

List and read (`GET`, `registries:read`)

- `GET /registries?kind=&ecosystem=&state=&cursor=&limit=`: `state` is one of `active` (default), `removed`, `purged`; 50 a page, 200 at most, a
  cursor. There is no server search or sort. `GET /registries/{id}` returns one in any state.

Update (`PATCH`, `registries:admin`, audited as `registry.update` with the changed field names, never values)

- Patchable: `display_name`, `upstream_url` (same checks as create), `upstream_credential_id` (empty string detaches), `retention_days`, `settings`
  (replaces the whole object; Helm `oci` cannot change), `strict_mode` (hosted only). A removed registry is `404`. An empty body is `422`.
- An upstream rate limit is not a mirror field: it is set on the upstream credential and shared by every mirror using it. The details
  panel shows the credential's limit, with its name, when this person can list credentials.

Remove, restore, purge

- `DELETE /registries/{id}` (`registries:admin`, audited `registry.delete`) is a **soft delete**: the registry stops serving at once, the row and
  its slug are kept, it stays restorable for `retention_days` from `deleted_at`. Removing a removed registry is a `204` no-op. When retention ends
  a background job purges the content for good.
- `POST /registries/{id}/restore` (`registries:admin`): `200` with the registry; `409` when it is active, its retention ended, or it was purged.
- `POST /registries/{id}/purge` (`registries:hard_delete`, irreversible): needs a removed registry (`409` if active), deletes the content under
  the registry's storage prefix and marks it `purged`; `501` when the tenant's storage cannot delete by prefix.

Credentials (`/tenants/{t}/upstream-credentials`, `credentials:read` to list)

- A credential is now one named object (`id`, `name`, `description`, `scheme` basic|bearer|raw, `username`, timestamps; the secret is write-only)
  that any number of mirrors reference through `upstream_credential_id`. It replaces the per-ecosystem and per-upstream credential. Deleting a
  credential a registry references is a `409` listing the registry ids. A mirror without a credential fetches anonymously.

Registry client IP ranges (enterprise, `enterprise/upstreamaccess`)

- `GET/POST/DELETE /registries/{id}/access/allowlist` (`upstream_access:write` for all three; `DELETE` takes `?cidr=`): CIDR entries that may use
  a mirror or a hosted registry. `422` field `cidr` for an invalid CIDR. The routes exist only in a
  build with the enterprise module (`404` otherwise); enforcement is part of advanced RBAC (`advanced_rbac`). Token scopes (`/access/token-scopes`)
  belong to Registry > Access, not here.

How a mirror is reported on a cached artifact (`artifact_upstream.go`)

- `upstream: {id?, name, host, well_known}`: a mirror's cached rows carry the **registry id**, so a custom upstream is a mirror with an id (the
  npm tenant-setting branch is gone). `well_known` is true when the mirror points at a public host kurra knows (npm, PyPI, Docker Hub, ghcr.io,
  Quay, Packagist, ...); `name` is then the registry's own name. The package page links a custom upstream to this page's drawer.

Gates

- Read: `registries:read` (list, get). Write: `registries:admin` (create, patch, delete, restore). Hard delete: `registries:hard_delete`.
  Credentials list: `credentials:read`. Allowlist: `upstream_access:write`.
- Entitlements: none gate the page; `max_mirrors` (the tenant's active-mirror ceiling, the license's when it sets one, else the
  deployment's; 0 is unlimited) feeds the header chip and the Add and Restore gates.

Not in the API (so not on the page)

- Health (the old docker/helm rolling success rate is not returned), a per-mirror last-used time, request or cached-artifact counts, a
  test-connection, enable/disable, ordering, server-side search or sort, a way to create with a retention longer than the default in one step
  other than the field itself, and a registry-wide list of who may use it (token scopes are a separate resource).

## Design

One workspace on one path: a ledger of mirrors, an inspector drawer for one, an Add page and an Edit page. Overlays are **search
state**, not paths (`?mirror=<id>`, `?edit=<id>`, `?new=<choice>`): the overlay stack closes every open overlay on a pathname change
(OVS-16). The package page links to `?mirror=<id>`.

- **Header** (list variant): title "Mirrors", a chip "N of M mirrors" (tooltip: the most this tenant can have, default mirrors included)
  when the limit and count are known, description, one primary action "Add mirror" (unavailable with "Requires registries:admin", or the
  limit reason when the tenant is at its ceiling; it steps back to secondary while the first-use empty state carries its own, EMP-02).
- **Toolbar** (shared `Toolbar`, compact): search (name, slug, address, upstream, ecosystem), an Ecosystem multi-filter and a Show multi-filter
  (Active, Removed, Purged), both the shared `FilterMulti` with its summary display; Refresh. Applied filters are removable chips with Clear all.
  Everything is in the URL; typing replaces the history entry. The default (active only) is not a chip.
- **Ledger** (`Table variant="ledger"`, `scroll="self"`, `max-h-[36rem] isolate`: it scrolls itself and its sticky header stays in its own
  region, the fix for page-scroll tables stacking sticky headers): Status (icon only, leading), Name (a link that opens the drawer; a Default tag on
  a seeded mirror), Ecosystem (`EcosystemTile`), "Clients use" (`/<ecosystem>/<slug>/` or the hostname, mono), Upstream (mono, scheme dropped),
  Credential (its name and how it signs in, "None", "Missing" when the id names nothing, or an en dash with a screen-reader word without
  `credentials:read`), Added (shared `Timestamp`), row menu. Sort: name (default), ecosystem, added.
- **Status** is one glyph per state with the words in a tooltip and in the table's accessible status text: Active (check), Active with a server
  warning (warning glyph, the first warning in the tooltip: anonymous Docker Hub pulls, anonymous Packagist dists), Removed with N days left to
  restore (clock), Removed past retention (muted clock, "due to be purged"), Purged (delete glyph).
- **Row menu** (MNU-02): Open details, Copy address, then by state: active, Edit mirror and, after a separator, Remove mirror (danger); removed,
  Restore mirror and Purge content (danger, `registries:hard_delete`); purged, nothing more. Each is unavailable with the permission named.
- **Add dialog** (CEF-01: five controls, so a dialog): an Ecosystem select (14 choices: Helm is offered twice, as a chart repository and as an
  OCI registry, because `settings.oci` is fixed at creation and decides the addressing), Name (optional, defaults to the slug), Slug (immutable and
  never reused: said in its hint, with the live URL `<base_url>/npm/<slug>/`, `base_url` being the public base URL from `GET /api/v1/discovery`, shown as `AffixInput` prefix and suffix around the field; for a hostname-addressed ecosystem the field is **Hostname**, the registry
  base domain from `GET /api/v1/discovery` is a fixed suffix beside it (`AffixInput`) and the hint shows the full address; with no base domain
  those ecosystems are disabled in the list and Add is unavailable, with the reason), Upstream URL, Credential (a select of
  the tenant's credentials with "None (anonymous)", with a link to Credentials; disabled with the reason when `credentials:read` is missing).
  Validation runs on blur and submit with the server's rules (the slug rules differ for hostname-addressed ecosystems). A `409` lands on the slug
  field, `422` details on their fields (`ecosystem` carries the "no registry base domain" refusal), the private-network refusal on the URL field with
  the rule in words and, only when the person may change it (entitlement plus `network_allowlist:write`), a link to organization settings. Success
  toasts once and opens the new mirror's drawer.
- **Inspector drawer** (non-modal at 1280 and wider, modal below; DRW-08): a removed or purged banner (with Restore), the server's warnings, facts
  (status, ecosystem, address with Copy, upstream with Copy, credential with a link, retention, slug "Fixed and never reused", settings, added,
  updated, removed with "restorable until", id with Copy), **Connect a client** (a tabbed code block, Configure and Install, that points a client at it; the
  same heading and tabs as a hosted registry's drawer, from `registry-common/connect-section.tsx`), the read-only **Client IP ranges** (licensed only, below), and Edit, Remove, Restore,
  Purge (no Close button: the header X, Escape and a press outside close it; the footer wraps). The drawer only shows the mirror: nothing about signing keys is in it, and none is fetched for it.
- **Client IP ranges** (`registry-common/client-ip-ranges.tsx`, shared with hosted registries): shown only when the license includes `advanced_rbac`, the one feature that
  enforces them; without it, or on a deployment whose server has no such routes (`404`), the section is left out and nothing is requested. The drawer lists the ranges (read only, with a note that
  the Edit page changes them), and the Edit page has the editable section, for a person with `upstream_access:write` (else a one-line "Requires upstream_access:write" and no request). No entries means
  unrestricted, so the Add range dialog (opened from a button at the section heading's right) says the first range turns the restriction on and may lock out the person's own address, and the last entry says
  removing it lifts it. Add validates a CIDR and maps a `422` onto the field; Remove is one click with a toast.
- **Edit page** (always a page, whatever the control count, so every registry is edited the same way): only what `PATCH` accepts: name, upstream URL, credential (None detaches), retention, and the ecosystem's settings (Docker layer
  fetch mode, Terraform module passthrough, Helm merge pruned versions and other chart hosts, apk branches, repositories and architectures). Chart hosts
  and branches are free-form chips; repositories (checkboxes) and architectures (a multi-select) come from a fixed set, and a value the server holds that
  the set doesn't list stays choosable. An emptied list removes its key. Only changed fields are sent; settings are sent whole with the keys the page does
  not edit carried through, except a key the server has no setting of for the registry's ecosystem and kind (`setting-keys.gen.json`), which is left out. Identity fields are not offered (stated in the description).
- **Remove** is a soft delete: a typed confirm (it cuts clients off at once, G-57) that states the effect, the restore window in days ("You can restore it
  for 30 days from now. After that its stored content is purged"), that the slug stays taken, and the client impact. **Restore** is one action with a
  toast (409 "retention ended" is explained). **Purge** (hard delete) is a typed confirm saying it cannot be undone and what stays.
- **States**: loading skeleton; every list failing: the table's error with Try again; one state failing: the rows that loaded stay, with a warning and
  Try again; empty tenant: first-use state with Add; no match: Clear filters; no `registries:read` (or a `403`): the no-permission state with the reason and
  no request; read-only: everything visible, mutating actions unavailable. A refetch keeps the rows and sets the table `aria-busy`.
- **Announcements**: the table's own count line; the result count after a filter change is announced once, politely; toasts for created, saved, removed,
  restored and purged are raised by their dialogs or the page once.

Spec rules that drove this: PGH, TLB (toolbar, search, filter, applied chips), TBL (ledger, identity column, status column, sort, priorities, empty and
error), ECO-01, G-12 (state is a glyph plus words), CEF-01 and FRM-03 (dialog for at most five fields), G-39 (verbs), G-44 (en dash with a word), G-49
(unavailable with the permission named), G-53 (nothing secret shown or typed), G-57/CFM (typed confirm for removal and purge), DRW-08 (inspector keeps the
list usable), MNU-02 (row menu), EMP (first-use, no-match, no-permission, error), OVS-16 (overlays are search state), FLD-04 (field errors armed on submit),
shared `Timestamp` for every time.

## Decisions

- **Mirrors, not Upstreams.** The owner's model: an upstream is the thing a mirror pulls from; what a tenant manages is the mirror. The page, the nav
  label, the route (`/registry/mirrors`), the buttons and the copy say mirror. The old path redirects and turns `?upstream=<id>` into `?mirror=<id>`. The
  package page keeps the word Upstream for the fact "where this was fetched from" (the host) and links it to the mirror.
- **One endpoint, no store logic.** `useRegistries(tenant, "mirror", states)` reads `GET /registries?kind=mirror&state=` to the last page, one query per
  selected state (the server filters one state at a time). The shell's menu count and the first-run checklist share the same key and fetcher, so one request
  serves them. The old four-store merge, the Docker/Helm hostname special cases, the per-store partial-failure message and the quota merge are gone.
- **Built-in registries are rows now.** Every tenant is given default mirrors of the public registries (`seed_key`), so the old read-only "Built-in registries"
  table is replaced by those rows (tagged Default) in the ledger. They can be edited or removed; a removed default stays in the Removed filter, restorable, and
  is never recreated. There is no table that ignores the filters any more; the filters are the only way to hide a default.
- **Health is dropped.** The registry JSON carries no health, so the old rolling success-rate pill and its drawer fact are gone; the status column is the
  lifecycle state plus the server's `warnings`. (Recommended: add the passive health to the registry response, see the report.)
- **Usage against the limit.** The header chip reads "N of M mirrors". M is `max_mirrors` from the organization's entitlements
  (`useEntitlements`); N is `mirrors` from the tenant counts (`useMirrorCount`, the menu's cache entry, refreshed by any registry write).
  A missing, zero (unlimited) or unreadable limit, or an unknown count, shows nothing (`registryQuota` is null). At the limit (N >= M),
  Add is unavailable with the reason and the empty state offers no Add; Restore counts against the limit too, so it is unavailable with the
  same reason in the row menu and the drawer (the drawer banner drops its Restore action and says the reason), and `doRestore` does
  nothing. `registries:admin` takes precedence: without it the reason is the permission. The Add dialog is still reachable by URL; the
  server enforces the limit (`403 quota_exceeded`) and its message shows in the dialog's summary.
- **Credential linkage is by id.** The credentials list (`/upstream-credentials`) is read once with `credentials:read`; a mirror's credential is looked up by
  `upstream_credential_id`. The credential is chosen, not created, here: the Credentials page (a later task) owns creating and rotating, and a link goes there.
  No secret is ever shown or typed on this page.
- **Retention is not in the Add dialog** (five-control limit): it defaults to 30 and is edited in Edit or seen in the drawer.
- **Token scopes** (`/access/token-scopes`) belong to Registry > Access and are not on this page.

## Files

`mirrors.tsx` (page: gates, data, toolbar, ledger, overlays), `columns.tsx`, `mirror-drawer.tsx`, `mirror-edit-sections.tsx` (the Edit page's signing keys and client IP ranges), `mirrors-model.ts` (filter,
sort, href; unit tested), `mirrors-state.ts` (`validateSearch`), `mirrors.messages.ts`; shared with Hosted in `../registry-common/` (`create-dialog.tsx`,
`edit-dialog.tsx`, `lifecycle-dialogs.tsx` for remove and purge, `registry-model.ts`, `settings-model.ts`, `snippets.ts`, `registry-status.tsx`,
`choices.ts`, `list-state.ts`, `use-query-text.ts`, `registries-stub.ts` for tests); queries in `lib/queries/registries.ts` and
`lib/queries/mirror-access.ts`; types in `lib/types-registries.ts`. Route `routes/_authenticated.registry.mirrors.tsx`. Tests: `mirrors-model.test.ts`, `mirrors.test.tsx`, `../registry-common/*.test.ts`,
`e2e/app/mirrors.spec.ts` (fixtures in `e2e/app/fixtures/registries.ts`, shared with `hosted.spec.ts`).
