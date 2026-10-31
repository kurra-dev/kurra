# Credentials page (`/registry/credentials`)

Route: `routes/_authenticated.registry.credentials.tsx` (search params `q`, `scheme`, `use`, `sort`, `dir`, `credential`, `edit`, `rotate`,
`new`). Nav item `registry.credentials` (`implemented: true`), section Registry, no nav permission and no entitlement, exactly as before (the
old console showed it to everyone who could open Registry and the page itself gated on the API). The menu count is the credentials list length.

## Functional requirements

Sources: the old page `web/src/screens/credentials.tsx` and `web/src/lib/queries/credentials.ts` (read as is, with the owner's uncommitted
edits), and the current backend: `internal/api/upstream_credentials.go`, `internal/upstreamcred/{upstreamcred.go,postgres}`,
`internal/api/registries.go` (`checkCredentialRef`), `internal/rbac/permissions.go`, `internal/audit/actions.go`, and the commits that removed
the per-ecosystem credential and the OCI/apt/composer/rpm upstream stores (`8fefe1d8`, `47901b94`).

### What a credential is now

The old page managed a credential **per ecosystem and per upstream** (ecosystem select, an upstream select for docker/helm/apt/composer/rpm,
"Default" vs "Mirror" type, a fixed default host per ecosystem, schemes bearer/basic/raw, revoke). All of that is gone. A credential is one
**named, tenant-scoped object** that any number of **mirror registries** reference through `upstream_credential_id`. It carries no ecosystem and
no host: the mirror decides where it is used. A mirror without one fetches from its upstream anonymously.

Fields (`upstreamcred.Credential`, the whole response; the secret is write-only and never appears in any response):

- `id`, `tenant_id`, `name` (unique per tenant among live credentials, 1 to 100 characters after trimming), `description` (optional, at most
  500), `scheme`, `username` (basic only, at most 255, not secret), `allowed_upstreams` (the URL prefixes the secret may be sent to, 1 to 25, required
  on create: a mirror can use the credential only when its upstream URL equals one or lies below it on a path-segment boundary), `created_at`,
  `updated_at`.
- Also: `secret_rotated_at` (set on create and by a PATCH that carries a `secret`; a rename never moves it; existing rows were backfilled from
  `created_at`), `last_used_at` (absent until a real upstream fetch applies the credential; debounced to a minute, never set by Verify),
  `registries` (`[{id, state}]`: every registry referencing it in any state, because removed and purged ones still block a delete) and
  `used_by_count` (how many are active).
- Schemes (`upstreamcred.Scheme*`): `basic` (HTTP Basic: username and secret, the secret is the password or token), `bearer`
  (`Authorization: Bearer <secret>`), `raw` (`Authorization: <secret>`, unprefixed, the Cargo convention).
- Secret: required on create, at most 8192 characters, no other rule (no complexity, no format check; credentials are issued by the upstream).
- `upstream_rate_limit` (optional, on create, PATCH and read): `{requests_per_second, burst}`, a cap on the calls kurra makes with the
  credential, from every mirror that uses it, artifacts and metadata together. It only lowers kurra's rate: the deployment's limits still apply.
  Rate more than 0 and at most 10000 (fractions allowed), burst 1 to 10000 (left out: the rate rounded up); `null` on PATCH removes it; `422` on
  `upstream_rate_limit.requests_per_second` or `.burst`. Absent when unset. The add and edit forms have a rate and a burst field (both empty for
  none); the details panel and the ledger's Rate limit column show the limit; changes are audited with the new values.

### Endpoints and gates

- `GET /tenants/{t}/upstream-credentials` (`credentials:read`): the page sends `limit=200`. It orders by name then id, accepts `q` (case-insensitive substring of name or description,
  literal), `scheme` (repeatable or comma list, `422` on a bad value) and `limit`/`cursor` keyset paging, and always sends `meta.total` (the
  filtered count). With neither `limit` nor `cursor` it returns everything (up to 1000).
- `GET .../{id}` (`credentials:read`): one credential. Used only for a deep link to one a paged list has not reached yet.
- `POST .../{id}/verify` (`credentials:write`, audited `upstream_credential.verify`): body `{registry_id}` (an active mirror of the
  tenant). The server sends one GET to the mirror's upstream with the credential applied, through the same SSRF-guarded transport as a fetch (private
  addresses refused unless the organisation allowlists them), 5 seconds, redirects not followed; one check per credential per 5 seconds (`429`).
  Answers `200 {ok, status?, reachable, message, checked_at}` even when the probe fails; `message` is a fixed sentence (never the secret, the URL or a
  raw network error). `404` for an unknown credential or registry, `422` for a registry that is not a mirror with an http(s) upstream.
- `POST` (`credentials:write`, audited `upstream_credential.create` with id, name and scheme, never the secret): `201` with the credential.
  `409` field `name` ("already in use"), `422` with `details[{field, message}]` for `name`, `description`, `scheme`, `username`, `secret`,
  `400` for a malformed body. The error message is `"<field> <message>"`, never the value.
- `PATCH .../{id}` (`credentials:write`, audited `upstream_credential.update`, with `secret_rotated=true` when a secret was sent): only the fields
  present change, `422` "no fields to update" for an empty body, same `409`/`422` rules, the merged result is validated (switching to `basic`
  needs a username). **Rotation is a PATCH carrying a new `secret`**; registries pick the new secret up on their next upstream fetch. `404` when
  the credential is gone.
- `DELETE .../{id}` (`credentials:write`, audited `upstream_credential.delete`): `204`. A soft delete that discards the secret. **`409` while any
  registry references it**, including removed registries (restoring one must not find its credential gone); `details` carry
  `{field: "registry_id", message: <id>}` for each (the error envelope has no structured field beyond `details`, so the states of those registries
  are not in the error; the dialog takes them from the credential's own `registries`). `404` when gone.
- Not in the API (so not on the page): a quota on credentials, a server sort other than name, bulk operations, an export.
- Permissions: read `credentials:read`, write `credentials:write` (separate, so a read-only role sees the list and every action is unavailable
  with the permission named, G-48/G-49). `credentials:read` alone shows which mirrors use each credential (the usage is on the
  credential: ids and states only); `registries:read` additionally names the active ones and makes the names links.

### How mirrors reference credentials

`POST/PATCH /registries` take `upstream_credential_id` (empty string on PATCH detaches); the id must be a credential of this tenant (`422` on
that field otherwise). Hosted registries have none. The Mirrors page's Add and Edit dialogs offer the tenant's credentials and link here.
The **Used by** relation comes from the credential's `registries` (every state, because the server's delete check counts removed and purged
registries too). The page asks only for the active mirrors (one list, `registries:read`), to put names and ecosystems on the ids; a removed or
purged one, or any mirror without `registries:read`, is shown as "Mirror <first 8 characters of the id>" (with its state), as plain text when the
person cannot open mirrors. A usage list that went stale is corrected by the server's `409` on Delete.

### Views and actions the page has

1. **Ledger** of every credential: name, scheme, username, used by (mirror links), rate limit, created, updated, row menu. Search (name, description,
   username, scheme, the names of the mirrors using it), a Scheme filter (basic, bearer, raw) and a Use filter (in use, unused), sort by name (default), scheme, used by, rate limit (requests a second, none last), updated, created. All of it in the URL.
   Two more columns, "Secret rotated" and "Last used" ("Never used"), hidden by default (priority 3, the column chooser shows them).
   **Paged list** (a list that needs more than one page of 200): `q` and `scheme` go to the server (the search then covers name and
   description only, said by the placeholder), "Showing N of M" and a Load more button follow the table, and a sort other than name ascending or
   the Use filter reads every remaining page first so the order is true. Anything that fits in one page is filtered here.
2. **Inspector** (`?credential=<id>`): facts (scheme, username, description, the secret's state, used by with a link per mirror and its lifecycle
   state, created, updated, id with a copy control) and the actions Rotate secret, Edit, Delete. Also "Secret rotated", "Last used"
   (or "Never used"; checking does not count) and **Verify**: with several active mirrors using the credential the person picks which (radio
   group), with none using it any active mirror they can list is offered; the result is inline (accepted, not accepted with the HTTP status,
   unreachable) and announced politely, in the server's fixed sentence; our own wording for a refusal (`429`, `404`, `422`). Unavailable with
   "Requires credentials:write". Never shows or sends anything of the secret.
3. **Add credential** (`?new=add`, `credentials:write`): name, description, scheme, username (basic only), allowed upstreams (one URL per line,
   required), secret. Server errors land on the field they name (`409` name, `422` details by field).
4. **Edit** (`?edit=<id>`): name, description, scheme, username, allowed upstreams, and an optional secret. Only changed fields are sent. Removing
   an allowed upstream needs no secret; adding or changing one does (the server answers `422` on `secret` otherwise), and narrowing below a
   registry that uses the credential is a `409`.
5. **Rotate secret** (`?rotate=<id>`): one masked entry. States how many mirrors use it and that they pick it up on the next fetch.
6. **Delete**: typed confirmation of the name (G-57, G-58: a credential may be in use; the effect is cutting mirrors off). When the usage list
   (or the server's `409`) shows mirrors, the dialog is a refusal that lists them with links to Mirrors, and offers no delete.
7. Gates: no `credentials:read` is a no-permission state (also an API `403`); no `credentials:write` makes Add, Edit, Rotate and Delete unavailable
   with "Requires credentials:write".
8. States: loading, error with Try again, first-run empty (an Add action, EMP-02), no match (Clear filters), forbidden, drawer for an unknown id
   ("That credential doesn't exist").

### Secret handling rules (G-53 to G-56, SEC-01 to SEC-13)

- The secret is **write-only**: never fetched, never shown, never prefilled, never in the URL, a toast, an announcement, an error message, a
  test id, an aria label, the document title or any log. There is no "show once": the API generates nothing, the person already holds the value.
- It is typed or pasted into the shared `SecretInput` (masked, `autocomplete=off`, `data-secret`, reveal toggle only after typing, re-masks on
  blur, 30 seconds and a hidden tab; paste is not intercepted; no strength meter or format rule). `SecretInput` lives only in dialogs (never in the
  drawer or a table row, SEC-11); the drawer states "Write-only, never shown again" as text.
- Validation messages never echo the value ("Enter a secret", "At most 8,192 characters"). The server's `422` for `secret` is replaced by our own
  wording. The dialog guards its close (unsaved text) and clears the value on close and on success.
- After a successful submit the DOM holds no trace of the value (a unit test scans the document).

### Confirmations and audit

- Delete: typed name, states the effect and the count of mirrors (none, when it gets that far) and that the secret is discarded for good.
- Rotate and Edit are not destructive: no confirmation, a toast on success. Rotation is irreversible (the old secret is gone) and the dialog says so.
- Audit: the server records `upstream_credential.create|update|delete|verify` (rotation is `update` with `secret_rotated=true`; verify records ids and
  the outcome, never the URL or the secret). The page links nothing to
  Activity today; the dialogs say "Recorded in the audit log".

### Kept, changed, dropped against the old page

- Kept: add, list, delete (the old "Revoke"), the three schemes, never showing the secret again, the tenant scope.
- Changed: a credential is named and reusable instead of per ecosystem; delete is refused while mirrors use it (the old page revoked at once and
  fell back to anonymous); a masked `SecretInput` replaces the plain password input; errors are on fields; list, search, filters, drawer.
- New because the API now supports it: description, edit (rename, change scheme or username), rotate secret, usage by mirrors, the `409` handling.
- Dropped: ecosystem and upstream selection, the "Default"/"Mirror" type, the default-host column and the upstream stores it queried (all removed
  server side).

## Design

One workspace on one path: ledger, inspector drawer (closes with the header X, Escape or a press outside; the footer holds Delete, Rotate and Edit and wraps), three dialogs. Overlays are **search state**, not paths (the overlay stack closes overlays
on a pathname change, OVS-16): `?credential=<id>`, `?new=add`, `?edit=<id>`, `?rotate=<id>`. Delete is local state (a confirm, as on Mirrors).

- **Header** (list variant): title, description, primary "Add credential" (unavailable with "Requires credentials:write"; secondary while the
  first-run empty state carries its own Add, EMP-02).
- **Toolbar** (shared `Toolbar`, compact, sticky): search, Scheme and Use multi-filters (`FilterMulti`, summary display), Refresh; applied
  filters are removable chips with Clear all; typing replaces the history entry, filters push one.
- **Ledger** (`Table variant="ledger"`, `scroll="self"`, `max-h-[36rem] isolate`: bounded, sticky header in its own stacking region, the fix
  for page-scroll tables). Name (a link that opens the drawer), Scheme (text), Username (mono), Used by (up to two mirror links then "+N more"
  opening the drawer, "Not used" muted when none: the unused ones are the cleanup candidates), Rate limit ("10/s, burst 10", the rate as
  entered, "–" when none), Created and Updated (shared `Timestamp`), row menu
  (Open details, Copy name, Edit, Rotate secret, then Delete in danger, each unavailable with the permission named).
- **Dialogs**: Add has five controls at most (CEF-01), Edit four, Rotate one. Each carries the tenant scope chip (G-50).
- **Responsive**: priority 1 columns (name, actions) survive the narrowest widths; used by, scheme, username and rate limit drop first at
  1280-, the timestamps last.

## Tests

`credentials.test.tsx` (mocked fetch, no router), `credentials-server.test.tsx` (usage, rotation, last use, verify, server
filters and paging, the delete refusal; the stub's `credsPageSize` and `verifyAnswer` options), `credentials-model.test.ts`,
`e2e/app/credentials.spec.ts` with `e2e/app/fixtures/credentials.ts` (axe in light and dark), the shell spec and `nav.test.ts` for the nav item.
