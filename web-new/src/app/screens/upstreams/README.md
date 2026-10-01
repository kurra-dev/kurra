# Upstreams page (`/registry/upstreams`)

Route: `routes/_authenticated.registry.upstreams.tsx` (search params `q`, `eco`, `sort`, `dir`, `upstream`, `new`). Nav item
`registry.upstreams` (`implemented: true`), section Registry, no nav permission and no entitlement, exactly as the old page. The other
Registry tabs (Credentials, Access) are not part of this page and still open the old console.

## Functional requirements (from web/ and the API)

**Old console** (`web/src/screens/upstreams.tsx`, `add-upstream.tsx`, `add-apt-upstream.tsx`, `add-slug-upstream.tsx`, their routes
`/registry/upstreams`, `/new`, `/new-apt`, `/new-composer`, `/new-rpm`, `lib/queries/{upstreams,apt-upstreams,slug-upstreams,credentials}.ts`,
`lib/types.ts`, `components/ecosystem-icon.tsx`) and the Go handlers (`internal/api/admin.go`: `create/list/deleteUpstreamHandler`, the apt,
composer and rpm twins; `internal/api/ssrf_guard.go`; `internal/netguard`; `internal/upstream`, `aptupstream`, `composerupstream`,
`rpmupstream`; `enterprise/netallowlist`).

What an upstream is

- Only five ecosystems have tenant-configured upstream rows. **Docker and Helm** are _hostname-addressed mirrors_ (`GET/POST/DELETE
/tenants/{t}/upstreams`, one store): clients connect to the mirror's `hostname`, kurra pulls from `upstream_host`. **APT, Composer and
  RPM** are _slug-addressed_ (`/apt-upstreams`, `/composer-upstreams`, `/rpm-upstreams`, one store each): clients use `/<ecosystem>/<slug>/`
  on the gateway, kurra pulls from `upstream_base`. Composer and RPM rows also have a `kind`: `mirror` (pull through) or `published` (a
  self-hosted repository you upload into; `upstream_base` is stored but never read; needs the private registry entitlement to be useful).
- Every other ecosystem (npm, PyPI, Maven, Go, Cargo, NuGet, RubyGems) has exactly **one fixed public registry**, no row, nothing to add.
  Terraform has its own provider-mirror protocol. npm alone can be pointed elsewhere, by a tenant setting (`npm_upstream_url`), not here. The old
  page said this in an empty-state sentence and pointed to Credentials; the host list was a constant in `types.ts` (`DEFAULT_UPSTREAM_HOSTS`).
- Row fields: `id`, `tenant_id`, `name`, `created_at`; docker/helm add `hostname`, `upstream_host`, `ecosystem` and `health`; slug stores add
  `slug`, `upstream_base` and (composer, rpm) `kind`. `health` (docker/helm only) is a rolling success rate from real traffic over
  `window_secs` (`ok`, `degraded`, `down`, or `unknown` below the minimum sample): never a probe.
- **Credential linkage.** A credential (`GET /tenants/{t}/credentials`) belongs to an upstream through `upstream_id` for docker, helm, apt,
  composer and rpm (required for those); fixed-registry ecosystems carry one credential per tenant with no `upstream_id`. The old page showed
  "scheme, username" per row or a "None, add one" link to Credentials. No secret is ever returned.
- The old list was **one page per store** (the endpoints return 50 by default, 200 at most, with a cursor): rows past the first page were silently
  missing. There is no server filter, sort or search on any of the four lists.

Actions and fields

- **Add**, one form per kind (all `POST`, tenant admin, `upstreams:write`, audited as `upstream.create`, `apt_upstream.create`,
  `composer_upstream.create`, `rpm_upstream.create`):
  - docker/helm: `name`, `hostname` (required, at most 253, no whitespace and none of `/ : @`; **unique across kurra**, not just the tenant:
    `409 conflict` "hostname already in use"), `upstream_host` (host or host:port, SSRF-checked), `ecosystem` (`docker` or `helm`).
  - apt: `name` (required), `slug` (letters, digits, `- _ .`, one path segment, never `.` or `..`; unique within the tenant: `409`),
    `upstream_base` (absolute http(s) URL, no userinfo, at most 2000, SSRF-checked).
  - composer, rpm: the apt fields plus `kind` (`mirror` default, or `published`). The old client sent `https://example.com` as the base of a published
    row because the server insists on a valid base it never reads.
  - Validation errors are `422 validation_error` with `details[{field, message}]` (`ecosystem`, `hostname`, `upstream_host`, `name`, `slug`,
    `upstream_base`, `kind`). The old forms showed one alert for everything, never on the field.
  - Nothing secret is entered when adding: the credential is attached afterwards on Credentials ("Need auth? Add a credential once this upstream
    exists").
- **Quota**: `max_upstreams` (tenant row, overridden by the licence) caps docker + helm mirrors **together with** helm virtual registries; apt,
  composer and rpm are counted separately. Over it: `403 quota_exceeded` ("tenant has reached its apt-upstream limit (N)"). The old forms showed
  the raw message in the alert.
- **SSRF and the private-network allowlist.** `upstream_host` / `upstream_base` are fetched by kurra's own process, so loopback, link-local,
  private, unspecified and multicast targets are refused unless the organization has allowlisted that prefix (enterprise
  `network_allowlist`, `private_network_allowlist` entitlement, permission `network_allowlist:write`, self-hosted only, managed under
  Organization settings; `KURRA_ALLOW_PRIVATE_UPSTREAMS` is the operator-wide switch). A host that does not resolve is **allowed** (fail open on DNS
  errors; the dial guard refuses it later). Refusals: OCI says `422` field `upstream_host`: "must not resolve to a loopback/link-local/private
  address"; apt, composer and rpm answer the **same** message for a malformed URL and for a refused host (`upstream_base`: "must be an absolute
  http(s) URL, no embedded credentials"), so the two cannot be told apart.
- **Delete** (`DELETE`, `upstreams:write`, audited as `upstream.delete`, `apt_upstream.delete`, ...). The server also deletes the credential
  configured for the upstream (best effort, never failing the delete). There is no in-use check, no cache purge, and no cached-artifact count per
  upstream. The old confirm said "Anything already cached from it stays, but new requests stop resolving". The old UI used a plain confirm.
- **No edit.** There is no `PUT` or `PATCH` for any store: an upstream cannot be renamed or repointed; change = add the new one and delete the old.
  No enable/disable, no priority or ordering (a hostname or a slug is the whole routing key), no active test-connection (health is passive).
- Per-upstream **IP allowlist and token scope** (enterprise `upstreamaccess`, docker/helm only) belong to the Registry > Access tab, not here.

Gates and states

- Read: `upstreams:read` for the four lists (the credentials column also needs `credentials:read`). Write: `upstreams:write`. Without the
  permission the old buttons were simply shown and the API answered `403`. Entitlements: none gate the page; `private_registry` governs the
  published kind (the old copy said so; nothing enforced it on create), `max_upstreams` the quota.
- Old states: loading skeleton per section; an empty state per store ("No upstreams configured yet"); toasts `Removed X` / `Couldn't remove
upstream: ...`; no error state for a failed list (it showed nothing), no forbidden state.
- Health badge: Healthy, Degraded, Down, or "Not enough traffic yet", with the counts in the tooltip.

Not in the old page and not in the API

- Per-upstream last-used or last-success time, request or cached-artifact counts, a test-connection, an enable switch, an audit trail view
  (the audit log has the create/delete events, listed under Organization > Activity), a way to change an upstream.
- What the API _could_ give that the old page ignored: every page of every list (used now), the credential's scheme and user per row (used now).

## Design

One workspace on one path: a ledger of upstreams, an inspector drawer for one, an Add dialog. Overlays are **search state**, not paths
(`?upstream=<id>`, `?new=<ecosystem>`): the overlay stack closes every open overlay on a pathname change (OVS-16), so `/new` and `/<id>` as
child routes closed their own dialog the moment they opened. The package page links to `?upstream=<id>`.

- **Header** (list variant): title, description, one primary action "Add upstream" (unavailable with "Requires upstreams:write" when the person
  cannot; steps back to secondary while the first-use empty state carries its own, EMP-02).
- **Toolbar** (shared `Toolbar`, compact): a search field (name, address, upstream, ecosystem), an Ecosystem multi-filter (the shared
  `FilterMulti` with its summary display, options = ecosystems present), Refresh. Applied filters are removable chips with Clear all. Search and
  filters are in the URL; typing replaces the history entry.
- **Ledger** (`Table variant="ledger"`): Health (status column, leading), Name (identity, a link that opens the drawer; a Published tag for a
  self-hosted row), Ecosystem (`EcosystemTile`, ECO-01, sortable), "Clients use" (hostname, or `/apt/<slug>/`, mono), Upstream (host or
  base URL without scheme, mono; "Self-hosted" for a published row), Credential ("Basic, ci-bot", "None", or an en dash when `credentials:read` is
  missing), Added (shared `Timestamp`, hidden first at narrow widths), and a row menu. Sort: name (default), ecosystem, added; in the URL.
  The row menu (at most four items, MNU-02): Open details, Copy address, Manage credential, and Delete upstream (danger, last, after a separator,
  unavailable with the reason). Health is an attention pill with its own glyph (VDP-02: never the green allowed pill), "No traffic yet" for
  `unknown`, and an en dash with a screen-reader word for the stores that have no health.
- **Built-in registries** (read-only table under the ledger): the seven fixed public registries with the credential the tenant set for each, so
  "where does kurra pull from?" has one answer. It follows the search and the ecosystem filter.
- **Add dialog** (CEF-01: at most five controls, so a dialog, not a page, and not a wizard: the choice and the fields are one decision and
  one submit): a choice-card group first (CardGroup `choice`, `EcosystemTile` large, ECO-03: Docker / OCI, Helm, APT, Composer, RPM), then only the
  fields that ecosystem needs (Name; Hostname and Upstream host, or Slug, Kind and Upstream base URL). The slug field's hint shows the live path.
  Kind (Composer and RPM) is a radio group; Published is unavailable with the reason on a plan without the private registry, and drops the base
  URL field. A note says no secret is entered here. Validation runs on blur and submit with the server's rules; the server's `409` (hostname or slug
  taken) and `422` details land on their own field; a `403 quota_exceeded` goes in the summary. A refusal of the address itself (SSRF) is shown on
  the field with the rule in words and, only when the person may change it (entitlement plus `network_allowlist:write`), a link to organization settings;
  otherwise a sentence says an organization admin can allow a private range (Enterprise). Success toasts once ("Added upstream X") and opens the new
  upstream's drawer, whose snippet is the "point your client" step.
- **Inspector drawer** (non-modal at 1280 and wider, modal below; DRW-08): facts as a description list (ecosystem, kind, address with Copy, pull
  target with Copy, credential with a link to Manage or Add, health with counts and window, added, id with Copy), the snippet that points a client
  at it (code block with copy: `docker login` and `docker pull`, `helm registry login` and `helm pull`, an apt `sources.list` line, a
  `composer config` line, an rpm `.repo` stanza), and Delete upstream. A link to an upstream that does not exist says so (an alert with a way back).
  It is read-only because nothing can be edited (see above).
- **Delete**: a typed-name confirm over the drawer or the list (G-57, CFM, DCF: irreversible, cuts clients off), naming the upstream and the tenant,
  stating the effect ("Clients stop resolving through it at once"), the consequence ("Its credential (Basic, ci-bot) is deleted with it"), and the
  client impact ("Requests to <address> fail ... Artifacts already cached are kept, not purged"). No cached-artifact count is claimed: the server has
  none. A server failure stays in the dialog. Success toasts once and closes the drawer if it was the open upstream.
- **States**: loading skeleton (table); every store failing: the table's error with Retry; some stores failing: the rows that loaded stay, with a
  warning above and Retry; empty tenant: first-use state with Add (for people who can); no match: Clear filters; no `upstreams:read` (or a `403`):
  the no-permission state with the reason (no request is made without it); read-only: everything visible, Add and Delete unavailable. A refetch
  keeps the rows and sets the table `aria-busy`.
- **Announcements**: the table's own count line; the result count after a filter change is announced once, politely; toasts for created and deleted
  are raised by their dialogs once.

Spec rules that drove this: PGH (one h1, document title), TLB (toolbar, search, filter, applied chips), TBL (ledger, identity column, status
column, sort, priorities, empty and error), ECO-01/ECO-03 (tile, lg only in a choice card), VDP-02 and G-10 (health is not a verdict), CEF-01 and
FRM-03 (dialog for at most five fields; groups in a fieldset), G-39 (verbs: Add upstream, Delete upstream), G-44 (en dash with a word), G-49 (unavailable
with the permission named), G-53 (nothing secret shown or typed), G-57/CFM (typed confirm), DRW-08 (inspector keeps the list usable), MNU-02
(row menu), EMP (first-use, no-match, no-permission, error), OVS-16 (overlays are search state), shared `Timestamp` for every time.

Kept: the five kinds with the old validation rules and bounds; docker/helm/apt/composer/rpm only; health (passive, from real traffic); the
credential per row; delete with an explanation; the published kind and its entitlement note. Changed: four tables and four forms became one ledger,
one dialog and one drawer; "Remove" is "Delete upstream" with a typed confirmation; server errors land on fields; every page of every list is read;
the built-in registries are listed; the Credentials hint is a link in context. Added: search, ecosystem filter, sort, copyable addresses and a client
snippet, the quota and SSRF messages, the partial-failure state, the forbidden state. Dropped: nothing functional (the old Credentials link on "None, add
one" is now the drawer's and the row menu's).

## Files

`upstreams.tsx` (page: gates, data, toolbar, ledger, overlays), `columns.tsx`, `health-pill.tsx`, `built-in.tsx`, `built-in-registries.ts`,
`create-dialog.tsx`, `upstream-drawer.tsx`, `delete-dialog.tsx`, `upstreams-model.ts` (filter, sort, validation, snippets; unit tested),
`upstreams-state.ts` (`validateSearch`), `upstreams.messages.ts`, queries in `lib/queries/upstreams.ts`, types in `lib/types-upstreams.ts`.
Tests: `upstreams-model.test.ts`, `upstreams.test.tsx`, `e2e/app/upstreams.spec.ts` (fixtures in `e2e/app/fixtures/upstreams.ts`).
