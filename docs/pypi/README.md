# PyPI

PyPI is served per registry. A tenant has any number of PyPI registries,
each with a slug, and every PyPI URL is `/pypi/<slug>/...`: point the client
at `https://<kurra>/pypi/<slug>/simple/` (pip, uv, Poetry) or
`https://<kurra>/pypi/<slug>/legacy/` (twine, `uv publish`). A registry is
either a **mirror**, a pull-through cache in front of an upstream package
index (the seeded `pypi` mirror points at `https://pypi.org`), or **hosted**,
where the tenant uploads its own projects and kurra is the origin. Every
tenant starts with a mirror whose slug is `pypi`. An unknown or removed slug
is a 404, and the slug is only looked up among the calling token's own
tenant's registries. Errors are plain text, what pip and twine print.

A hosted registry only ever serves what was uploaded to it: a miss is a 404
and never a fetch from pypi.org, so a dependency-confusion attempt cannot be
answered by the public index, and a removed file is a 404 and not a redirect
to a public namesake. Uploading to a mirror is refused (405). The same
project name in two hosted registries (even of one tenant) is two independent
projects. `api.PyPIHosted` is an interface only because `internal/pypihosted`
imports `internal/api`.

`internal/registry/pypi` fetches mirror files; `internal/api/pypi.go` owns
routing (`/pypi/:slug/...` behind the PyPI auth middleware and
`api.ResolveRegistry`) and the mirror protocol. `internal/pypihosted` owns
everything hosted-registry-specific: the index and file routes for the
registry's own projects, and `twine upload`.

## Mirror registries

A mirror works from its own registry row: the `upstream_url` is the index
(`<upstream_url>/simple/<name>/`) and `upstream_credential_id` optionally
references a shared upstream credential (whose `allowed_upstreams` must cover the
`upstream_url`). The credential is sent only to files below the `upstream_url`'s
path: a file on the same host outside it (Pulp, for one, serves content from a
separate `/pulp/content/` path) is fetched without the credential, and only if
the index names that origin, so set `upstream_url` to the common prefix (or the
host root) when a private index keeps its files elsewhere. No credential means an anonymous
fetch; a credential that is configured but cannot be resolved (missing,
another tenant's, cannot be decrypted, lookup error) fails the request with
a 502 and no upstream request is made. Two mirrors never share a cache entry,
even of the same project, and each mirror's cached files live under its own
storage prefix, so removing a mirror removes its cache. The upstream
rate limit is per upstream host.

`GET /pypi/<slug>/simple/{name}/` live-proxies the upstream's project page
(mutable: a new release can appear at any time; served stale, with
`X-Kurra-Stale: true`, when the upstream is down). The upstream is asked
for PEP 691 JSON first and either HTML form second, so upstreams that only
serve PEP 503 HTML (GitLab, devpi) work. The response follows the client's
`Accept`: `application/vnd.pypi.simple.v1+json`, `application/vnd.pypi.simple.v1+html`
or `text/html`, with q-values honoured, JSON when no header is sent or
`*/*`, `406` when nothing is acceptable, and `Vary: Accept`. kurra converts
between the two forms when the upstream offers only one, keeping
`requires-python`, yanked (`data-yanked`) and core-metadata
(`data-core-metadata` plus the legacy `data-dist-info-metadata`) so pip before
21.2 and other HTML-only clients work against a JSON-only upstream. A page
that cannot be parsed is a 502, never the raw upstream body.

Every file's `url` is rewritten to the registry's own files route,
`<base URL>/pypi/<slug>/files/<name>/<scheme>/<host>/<path>`. The base URL
is the configured `KURRA_BASE_URL`, never the request's `Host` header. The
files host is whatever host the upstream's index names (pypi.org names
`files.pythonhosted.org`); relative links resolve against the page. A file on
the upstream's own host is fetched directly. A file that is not already cached
is fetched only if the project's own index lists that exact url (scheme, host
and path, uncleaned), otherwise the route is a 404; that lookup uses the
cached copy of the page and, when the copy does not list the file, revalidates
it once before refusing. A `.metadata` sibling needs the entry to advertise
core metadata, an `.asc` needs `gpg-sig`. The same hash that the index states
for the entry then holds the bytes. The registry's credential is sent to the
index host only, never to a file host. A file whose URL cannot be routed (not http or
https, no path) is dropped from the served page, a query string on an upstream
file URL is not carried, and the provenance and alternate-locations links
that would point clients at the upstream are removed.

`GET /pypi/<slug>/files/{name}/{path}` is cache-through (a specific file is
immutable once published) and also serves `<file>.metadata` (PEP 658) and
`<file>.asc`. The file name must belong to the project in the path: a wheel's
first field, or an sdist's name before a dash that precedes a version, is
normalized and compared, and a mismatch is a 404, so a file cannot be fetched
under another project's name. A file name that reads as several projects
(`django-2fa-1.0.tar.gz` is `django` at `2fa` or `django-2fa` at `1.0`) is
judged under each reading, at that reading's version, by the blocklist and the
name-reputation check before any index lookup, and is served only under the
project whose own index lists it; a name with more than eight readings is a
404. A file whose version its name does not state (`.exe`, `.msi`, `.rpm`) is a
404; wheels, `.tar.gz`, `.tar.bz2`, `.tar.xz`, `.tgz`, `.zip` and `.egg` state
one. Uploads to a mirror are refused with 405.

Files cached before the listing check existed (an alias of another project,
or fetched through an unlisted spelling of the path) were not verified against
the index and are not re-verified on a hit; purge the PyPI mirror's cache to
have them refetched under the check.

### Reserved names

A project name that a hosted registry of the tenant reserves, or has ever
published, is refused on a mirror: 403 with a plain-text reason that pip prints,
for the index, the files and their `.metadata`, and also for content cached
before the name was reserved (a stale index copy is not served either). The
check uses the PEP 503 normalized name; on the file route every project the
file name could belong to is checked, so a reserved name cannot be reached
through another project's path. A failed lookup is a 502. The reason does not
say which registry or tenant reserved the name.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Why the file route carries `{name}` as its own segment

`files.pythonhosted.org` paths are hash-addressed
(`packages/<hash>/<file>`) and contain no package name at all. Unlike
npm's tarball URL, the name can't be recovered from the rewritten path
alone, so the rewrite bakes it in as
`/pypi/<slug>/files/<name>/<scheme>/<host>/<path>` instead.

## Hosted registries

Uploads need the hosted-registry license (`entitlement.FeatureHostedRegistry`),
checked per request: an unlicensed organization's `twine upload` is answered
`403` with a plain-text body that says so (`uv publish` prints it, twine only
with `--verbose`; see "Namespace and trust"). Reading uploaded
projects and removing a release are never license-gated, so a lapsed
organization keeps serving and can clean up what it uploaded. Uploading
needs the `pypi:publish` permission, checked when the registry is resolved;
reading needs only a valid token.

**Upload validation** follows Warehouse's legacy upload API
(https://docs.pypi.org/api/upload/), and a rejected upload stores nothing:

- `:action` must be `file_upload` and `protocol_version` `1`.
- `filetype` is `sdist` or `bdist_wheel`; `pyversion` is `source` for an
  sdist and, for a wheel, one of the python tags of its filename.
- The filename must have the right extension (`.tar.gz` or `.zip` for an
  sdist, `.whl` for a wheel) and start with the normalized project name
  followed by the version; a wheel needs all its filename parts.
- The version must be a PEP 440 version. `1.0`, `1.0.0` and `v1.0` are one
  release (see "canonical version" below). An invalid version is a 400.
- At least one of `sha256_digest`, `md5_digest` and `blake2_256_digest` is
  required, and every one sent must match the received bytes (400
  otherwise). The stored digests are always computed from the bytes.
- A release has at most one sdist.
- A wheel's `METADATA` is read from its exact
  `{distribution}-{version}.dist-info/METADATA` path (at most 10 MiB; a wheel
  without it is rejected). Its `Requires-Python` becomes the file's
  `requires-python` in the index and the whole file is stored as
  `<file>.metadata` (PEP 658/714), advertised as `core-metadata` and served
  only for files that have one.

**Duplicate uploads** (as Warehouse answers them): the same file again
(same filename, same sha256) is a `200` no-op; different bytes under an
existing filename are a `400 File already exists` and leave the original
untouched; another upload of the same file in flight (it holds a pending
claim) is a `503` with `Retry-After`, never a 409, so `twine --skip-existing`
cannot record a file that was never stored as present; a filename that
belonged to a removed file is a `400` and a new file of a removed release a
`403`. Of several concurrent uploads of one file exactly one wins.

**Upload order and storage.** The multipart body is streamed (no
`ParseMultipartForm`): the `content` part goes to a temporary file while
sha256, md5, blake2b-256, sha1 and sha512 are computed in the same pass, up
to `KURRA_PYPI_MAX_UPLOAD_BYTES` (413 beyond it, rejected before reading when
`Content-Length` already exceeds it); the other form fields are held in memory
up to 16 MiB. Validation follows. A short transaction then claims the filename
with a `pending` file row (locking the project and release rows and checking
the tombstone), the content is written to storage with no transaction or row
lock held, and a second short transaction turns the row `ready`. If the
write fails the claim is deleted. If the release is removed meanwhile, the
file becomes `removed` and the upload fails with 403. A crash leaves a
`pending` row, which answers 503 for that filename until it is cleaned up.
Content is written to a **content-addressed key**
`<registry-id>/pypi/blobs/sha256/<sha256>` in the tenant's bucket, so two
files with the same bytes share one object, a key is never rewritten with
different bytes, retries never delete another upload's object, and removing
a registry's content is one prefix delete.

**Index.** Built from the files' rows on every read, in the representation
`Accept` selects (q-values honoured, JSON by default, `406` when nothing is
acceptable) and `Vary: Accept`:

- PEP 691 JSON (`application/vnd.pypi.simple.v1+json`, `api-version` `1.3`)
  with the normalized `name`, `versions` (PEP 700, one per release in upload
  order, yanked ones included), and per file `filename`, `url`,
  `hashes.sha256`, `size`, `upload-time` (UTC, six fractional digits),
  `requires-python`, `core-metadata` and the legacy `dist-info-metadata`
  (a wheel always advertises its `.metadata`, so uv does not download the
  wheel twice), `provenance` (when the upload carried attestations) and
  `yanked` (the reason, or `true`).
- PEP 503 HTML (`text/html`, or the PEP 691 `v1+html` type) with the same
  facts as `data-requires-python`, `data-core-metadata`,
  `data-dist-info-metadata`, `data-provenance` and `data-yanked`. pip before
  22.2 asks for HTML only.

Both are rendered by the code the mirror uses (`internal/pypiindex`). URLs are
`<base URL>/pypi/<slug>/files/<name>/<filename>`. A project with no files left
(all releases removed) is a `200` with empty `files` and `versions`, so a
client does not read the name as free (uv stops at the first index that has
the name; pip merges indexes either way); a name never uploaded is a 404 and
never reaches another index.

The response carries `Cache-Control: private, no-cache` and a **strong ETag**,
distinct for each representation, derived from the project's revision (a
counter every write bumps: an upload, a removal, a yank, an unyank) and the
URL files are served under, so it is known after one indexed read and a
matching `If-None-Match` is a `304` without listing the files. HEAD is
supported. `GET /pypi/<slug>/simple/` lists the registry's projects (JSON
`projects` or HTML), including those with every release removed, with the
same negotiation and ETag; a mirror does not list its upstream and answers
404.

**Files.** `GET`/`HEAD /pypi/<slug>/files/<name>/<filename>` and
`<filename>.metadata` answer with `Content-Length`, a strong ETag (the sha256
of the content), `Last-Modified`, `Accept-Ranges: bytes` and `If-None-Match`
(`304`). HEAD and conditional requests are answered from the file's row
without reading storage (HEAD checks the object exists). The storage layer
streams whole objects and cannot read a range, so a `Range` or `If-Range`
request (pip resuming a download) is answered with `206`/`416` from a
temporary copy of the object; a plain GET streams straight through. The
object is deleted afterwards. Downloads (not HEAD or `304`) are metered
through the governance seam.

**Canonical version.** Releases are keyed by the PEP 440 canonical form of the
version (`tombstones.CanonicalVersion`), so a version cannot be uploaded again
under another spelling, and a removal or tombstone covers every spelling.

**Removal, restore and purge** have no wire protocol (real PyPI only removes
through its web UI), so they are admin API routes under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}`,
none of them license-gated:

| Call | Permission | Effect |
| --- | --- | --- |
| `DELETE .../{name}/{version}` | `pypi:delete` | Removes a release (any spelling of the version). |
| `DELETE .../{name}` | `pypi:delete` | Removes every active release of the project. |
| `DELETE .../{name}/files/{filename}` | `pypi:delete` | Removes one file; the release stays. |
| `POST .../{name}/{version}/restore` | `registries:admin` | Restores a release and the files its removal took. |
| `POST .../{name}/files/{filename}/restore` | `registries:admin` | Restores a file that was removed on its own. |
| `POST .../{name}/{version}/purge`, `.../{name}/purge`, `.../{name}/files/{filename}/purge` | `registries:hard_delete` | Deletes the content of removed releases or files for good. |

A removal is a soft delete. The release and its ready files turn `removed`
(`removed_at`, `removed_by`) in one transaction with the revision bump and a
permanent `removed` tombstone on the canonical version, so the index drops them
and the file, `.metadata` and provenance routes answer 404 at once. A removed
file never falls through to the public mirror. The content stays in storage.
A project whose releases are all removed stays: its index answers 200 with
empty `files` and `versions`. Yank is never a removal.

Removing a single file records its filename for good (the file row stays
`removed`, and then `purged`): Warehouse never reuses a filename, so uploading
it again is a `400` even with the same bytes, while the release is not
tombstoned and takes other files. Uploading a version whose canonical key is
tombstoned is a `403`, in every spelling (`1.0`, `1.0.0` and `01.0` are one
version; `1.0.0.post0` is another).

Restore needs the content removed no longer ago than the registry's
`retention_days` (30 by default). It sets the release back to `active` and its
files to `ready`, clears the `removed` tombstone and bumps the revision. A
release restores the files its own removal took; a file removed on its own
before stays removed and is restored by its own call, which answers `409` for
a file of a removed release (restore the release instead) and when another
sdist has taken the release's place. After retention, after a purge, or for
content that is not removed, restore is a `409`.

Purge marks removed content `purged` and keeps a permanent `purged`
tombstone, then deletes the content-addressed objects (file, `.metadata` and
provenance) that no other file row references: files with identical bytes
share one object, which survives until the last of them is purged. The delete
runs under a registry-wide lock that an upload's claim also takes, so an
upload never claims an object that is being deleted. It is repeatable: a
purge whose delete failed leaves the rows purged, and calling it again repeats
the delete. Content must be removed first (`409` otherwise); a purge also
works on a removed registry.

Removal, restore and purge are audited through the governance seam
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`).

**Pending claims.** An upload that dies between its claim and its finish leaves
a `pending` file row that answers `503` with `Retry-After` for its filename. A
periodic job (`internal/pypipackage/reaper`, a River job, no entitlement check)
deletes pending rows older than `KURRA_PYPI_PENDING_GRACE` (default 15m) every
`KURRA_PYPI_REAPER_INTERVAL` (default 5m), with the release and project rows
when nothing else is in them and the objects only the claim used (never one a
ready, removed or purged row still references). It never touches `ready`,
`removed` or `purged` rows. An upload that finishes after its claim was reaped
answers `503` ("took too long") and publishes nothing. Each reap is audited
(`hosted.pending_reaped`).

Purging a registry deletes its PyPI project, release and file rows with the
rest of its content; the tombstones stay.

**Yank** (PEP 592) is the gentler alternative: a flag on the release that
steers resolvers away without breaking anyone who pinned it.

- `POST .../registries/{registry_id}/pypi-packages/{name}/{version}/yank`
  with an optional body `{"reason": "..."}` (at most 1024 bytes) and
  `POST .../unyank`, under the same path as removal. Both need
  `pypi:delete`, the permission that governs removing content, which
  `pypi:publish` does not imply (a publisher can upload but cannot yank), and
  are never license-gated: they only change metadata, so a lapsed
  organization can still yank and unyank. `{version}` matches by canonical form.
- The release stays listed, with `yanked` (the reason, or `true`; HTML
  `data-yanked`) on each of its files, including files uploaded to it later.
  Every file stays downloadable (also by HEAD and Range), nothing is
  tombstoned, soft-deleted or purged, and unyank reverses it at any time.
  Yanking again with the same reason, or unyanking a release that is not
  yanked, changes nothing (no revision bump, no audit event); a new reason
  replaces the old.
- pip and uv skip a yanked release unless an exact `==` pin names it (pip
  warns with the reason, which `pip install` prints); checked against real pip
  and uv.
- A removed release cannot be yanked (404). Yank and unyank are audited
  (`hosted.yank`, `hosted.unyank`).

**Attestations (PEP 740).** The attestations an upload carries are stored as
a content-addressed object under the registry's prefix, linked from the index
(`provenance` / `data-provenance`) and served at
`GET /pypi/<slug>/integrity/<project>/<version>/<filename>/provenance` as a
provenance object (`application/vnd.pypi.integrity.v1+json`, `version` 1, one
bundle holding the uploaded attestations, strong ETag, `404` when the file has
none, was removed or the version is not its release). The `publisher` entry is
left out: kurra does not know which identity signed. What happens at upload
is set by the registry's `attestations` setting (a hosted PyPI registry takes
no other setting than `delivery_mode` and `attestation_publishers`, below; change
them with `PATCH .../registries/{id}`, admin permission, not license-gated):

| policy | an upload with attestations | an upload without |
|---|---|---|
| `ignore` | field dropped, nothing stored, verifier not called | accepted |
| `accept` (default) | stored and linked; verified (and recorded) after the upload without ever blocking it, so a bundle that fails verification is still stored and served | accepted |
| `require-valid` | verified before anything is written; rejected with `400` when any attestation fails verification (a verifier outage is a `502`, retry) | rejected with `400` |

`require-valid` verifies the bundle's signature, certificate chain and subject
digest (the file's sha256) with the same verifier as the build-provenance
feature below. **It proves the bundle verifies, and who signed it only when the
registry lists `attestation_publishers`** (below). A build without the verifier (the open-source build) refuses every upload to
a `require-valid` registry with a `403` that says so, rather than accepting
unverified files. An upload carrying a malformed `attestations` field is
rejected under `require-valid` and, under `accept`, has the field dropped
(logged) and is accepted.

**Allowed publishers.** `attestation_publishers` is a list of patterns (`*`
matches any run of characters; at most 200, of at most 256 characters each) of
which the signer of every attestation must match one. The signer is the
workflow the signing certificate names (for GitHub Actions the workflow URL and
ref, such as `https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1`),
else its source repository, else its subject, so the patterns mean the same
here as in a mirror's tenant list. An attestation that verifies but is signed by
anyone else, or names no signer, is recorded as `failed` with a reason naming the
signer and the allowed patterns, and is refused under `require-valid`; under
`accept` the upload still succeeds, and under `ignore` nothing is checked. A
registry with no list accepts any signer. The list is checked at upload only:
changing it does not re-judge earlier uploads. Every change is audited
(`registry.attestation_publishers`, with the list it replaced). The tenant's
`attestation_publishers` setting governs mirrors only.

**Governance.** Uploads (`hosted.publish`, with the file name, digest,
whether attestations were carried and the policy), refused uploads
(`hosted.refused`, including license and attestation refusals), yanks,
unyanks and removals are reported through the governance seam, which audits
them; downloads are metered through it. No scan or SBOM check runs.

### Namespace and trust

PyPI has no namespaces, so what a hosted registry reserves is exact project
names or globs, matched on the PEP 503 normalized name (`Foo_Bar`, `foo.bar`
and `foo-bar` are one name). Which names a hosted registry accepts, and what
that does to the tenant's mirrors:

- **Strict mode.** A hosted registry has strict mode on by default: an upload
  of a project that no reservation of that registry covers is refused with
  `403` and a plain-text body naming the missing reservation (and saying that
  a `registries:admin` user must reserve the name, or turn strict mode off);
  nothing is stored or recorded. A reservation is an exact name (`left-pad`)
  or a glob (`acme-*`, which may not start with `*`). With strict mode off
  every name is accepted. Reservations are explicit (uploading never reserves)
  and unique across the organisation for an organization-wide reservation (a
  tenant admin's binds only its own tenant). The check needs the license like the
  rest of upload, and runs once the form is parsed, because the name is a form
  field; the whole body has been read by then, so twine is still listening
  when the refusal arrives.
- **Ever-hosted record.** Every uploaded project enters the tenant's
  ever-hosted record (see the admin API), and the tenant's PyPI mirrors answer
  `403` for it on every route: the index, the files and their `.metadata`,
  also for a copy cached before. The record is written after the file becomes
  `ready`, not inside its claim, because it lives in another store and a
  failed upload must not leave a name behind. Recording is idempotent, so it
  is retried (three attempts) and repeated by every later upload of the
  name, an identical re-run included; if it still fails the upload stands,
  the failure is logged and audited as `ever_hosted.record_failed`, and the
  name is covered by the reservation strict mode required in the meantime.
  The same name in two hosted registries of one tenant is fine: the record
  holds it once, against the registry that uploaded it first.
- **Guardrail against shadowing a public project.** Uploading or reserving a
  name that a mirror serves would make every mirror of the tenant refuse it
  from then on (one `requests` upload would lock the tenant out of the real
  one). So the first upload of a name that is not yet in the ever-hosted
  record, and the creation of an exact-name reservation, first ask every
  PyPI mirror of the tenant whether its upstream has the project:
  `GET {upstream}/simple/{normalized-name}/` with the same JSON-first
  `Accept` the mirror uses, the mirror's own credential, the same upstream
  client and private-network checks, the per-upstream rate limiter and
  backoff, a 5 second timeout and a bounded body read; read traffic only, the
  answer is not cached. Mirrors that share an upstream and a credential are
  asked once. `200` means found, `404` means not found, anything else (an
  error, a timeout, a throttled upstream, a credential that cannot be
  resolved) means that upstream could not answer.
  - Found on any mirror: `409` with a plain-text body naming the mirror and
    saying a `registries:admin` user must record a `shadow_public_override`
    for the name first (the admin API below, or `shadow_public_override:
    true` on the exact-name reservation).
  - Not found everywhere: it goes ahead.
  - An upstream could not answer: kurra's own records of that mirror decide,
    an index it fetched (held in memory) or any file it cached under the
    mirror's prefix for that project. A record means refusal as above (the
    message says the upstream could not be reached); no record means the
    guardrail fails open: the upload or reservation goes ahead and a
    `guardrail.probe_unavailable` audit event names the name and the mirrors
    that failed (a reservation also carries a `warnings` entry in its `201`
    body; a twine upload has no place for one).
  - A glob reservation has no exact name to ask about, so it only warns
    (`guardrail.public_prefix`, in the response and the audit log) and is
    created. A name uploaded under a glob is still an exact name and is
    checked at upload.
  - The override is a per-name setting (who set it and when) that only
    `registries:admin` can record, through `PUT .../shadow-overrides` or with
    `shadow_public_override: true` on an exact-name reservation. A name with
    an override is not asked about again, so later uploads (which twine cannot
    annotate) go through. It is audited, needs the license to set, and can be
    removed whatever the license state. The override is the same table the
    other ecosystems use, keyed by ecosystem (`pypi`) and normalized name.
- **Releasing a name.** `DELETE .../ever-hosted?ecosystem=pypi&name=...`
  removes a name from the record so the mirrors can serve it again. It needs
  no confirmation when every file of the project is purged in every hosted
  PyPI registry of the tenant (a ready, pending or merely removed file counts
  as left); otherwise it needs `confirm=true`. A reservation that still covers
  the name keeps denying it. It works during a license lapse.
- **Cross-registry rule.** A reservation is refused (`409`) when it covers a
  project another hosted PyPI registry of the organisation already holds (a
  project whose files are all purged no longer holds its name); the message
  names the registry only when it belongs to the same tenant.
- **License lapse.** Upload, reservation adds, strict mode changes and
  overrides need the hosted-registry license; removal, restore, purge, yank,
  unyank, ever-hosted release, override removal and reservation removal do
  not.

What the real clients print (the current twine, pip 26.2 and uv 0.12 against
kurra, in `internal/pypihosted`'s client tests):

- `twine upload` shows only the status line for any refusal, because Go cannot
  set a custom reason phrase and twine prints the reason, not the body:

  ```
  ERROR    HTTPError: 403 Forbidden from https://kurra.example/pypi/main/legacy/
           Forbidden
  ```

  `twine upload --verbose` prints the body as well. Strict mode:

  ```
  INFO     Response from https://kurra.example/pypi/main/legacy/:
           403 Forbidden
  INFO     No reservation of this registry covers the project "kurra-demo", and
           the registry is in strict mode: a user with the registries:admin
           permission must reserve the name on the registry, or turn strict mode
           off. Nothing was uploaded.
  ```

  The guardrail:

  ```
  INFO     Response from https://kurra.example/pypi/main/legacy/:
           409 Conflict
  INFO     the name "kurra-demo" is already public: the mirror pypi serves it, and
           a hosted registry would make every mirror of this tenant refuse it; a
           user with the registries:admin permission must record a
           shadow_public_override for the name first. Nothing was uploaded.
  ```

  twine refuses `--skip-existing` for a repository that is not PyPI
  (`UnsupportedConfiguration`), so the `409` is never taken for "already
  uploaded". `uv publish` prints the body without any flag, for both
  refusals:

  ```
  error: Failed to publish `dist/kurra_demo-1.2.3-py3-none-any.whl` to https://kurra.example/pypi/main/legacy/
    Caused by: Server returned status code 409 Conflict. Server says: the name "kurra-demo" is already public: ...
  ```
- `pip install kurra-demo` against a mirror that now denies the name prints
  `ERROR: Could not find a version that satisfies the requirement kurra-demo
  (from versions: none)` and `No matching distribution found`: pip treats the
  `403` as an index that does not have the project, and falls through to any
  extra index (so a mirror's `403` is not a defence on its own against a
  second public index). Only `pip -vvv` shows `403 Client Error: Forbidden for
  url: .../simple/kurra-demo/ - skipping`. `uv pip install` fails loudly:
  `hint: An index (.../pypi/pypi/simple/) returned a 403 Forbidden error.
  Check that the index URL is correct and the credentials are valid.`

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how file
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a wheel or sdist on `/pypi/<slug>/files/...`
  of at least `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or published
  (hosted) is a `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** the simple index pages, `<file>.metadata`,
  `<file>.asc`, provenance, every `HEAD`, small files, and everything when the
  tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a reserved or refused name is `403`,
  never a redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. pip, uv and Poetry follow the `307` and send storage no kurra
credential. If clients cannot reach the bucket, keep `proxy`.

Integrity: the index still comes from kurra and carries each file's hash (the
`#sha256=` fragment in HTML, `hashes` in JSON), which pip and uv check after the
download, so a file changed in the bucket is refused. Redirected bytes are
metered as `bytes_redirected`, streamed bytes as `bytes_served`.

## Current features

- Per-registry routing under `/pypi/<slug>/`, mirror and hosted kinds.
- Mirror: per-registry upstream, shared upstream credential and cache
  scope; simple-index live-proxy in PEP 691 JSON or PEP 503 HTML (Accept
  negotiated, converted either way) with file-URL rewriting for any file
  host the upstream's index names; cache-through file and `.metadata` fetch
  with the same coalescing/fetch-mode/credential support every ecosystem gets
  from `cache.Gateway`; reserved and ever-hosted names refused (403).
- Hosted namespace and trust: strict mode (default on), reservations, the
  ever-hosted record that feeds the mirrors' deny list, the public-name
  guardrail with overrides, release of a name, and the cross-registry rule.
- HTTP Basic inbound auth (password = token), verified live against real
  `pip`, `uv` and `twine`.
- Hosted: validated, streamed, content-addressed uploads with Warehouse's
  duplicate semantics, a PEP 691/700 JSON and PEP 503 HTML index (with ETag,
  304, HEAD and a root listing), per-wheel `.metadata`, HEAD/Range/ETag on
  files, yank and unyank, PEP 740 attestations with a per-registry policy,
  and soft removal with a tombstone. Verified against real `twine`,
  `uv publish`, `uv pip install`, `uv lock`, Poetry (install and publish) and
  `pip` (current, and 22.1 for the HTML index), for hosted registries and
  mirrors, in `internal/pypihosted`'s client tests and the real-client matrix
  (`make test-clients-run E=pypi`, `tests/scripts/matrix/pypi.sh`).

## SLSA/in-toto build provenance: enterprise-only

`twine upload` under GitHub trusted publishing sends PEP 740's own
`attestations` field inline, in the same multipart body as the file:
"SHALL be a JSON array" of one-or-more Attestation objects per the spec,
so a single upload can carry more than one (e.g. from more than one
publisher). `HandleUpload` recognizes the field and hands each entry to
a `pypihosted.ProvenanceIngester`, which says whether the bundle verified
(under the registry's `attestations` policy, above); the
enterprise build backs it with `enterprise/provenance.Ingester` (the
open-source build wires none, so attestations are stored but never verified
there, and `require-valid` refuses every upload):

- **PEP 740's Attestation object is not a Sigstore Bundle.** Its own spec
  text describes a deliberately simplified schema (`version`,
  `verification_material`, `envelope`), confirmed against a real fetched
  example, not assumed. `pep740ToSigstoreBundle` re-shapes one into a
  canonical Bundle before verification; the one piece that *is*
  byte-compatible is `verification_material.transparency_entries[]`,
  already shaped exactly like a real Bundle's `tlogEntries[]`.
- The subject digest checked is the uploaded file's own **sha256**,
  PyPI's real subject-digest algorithm (confirmed against a real fetched
  attestation), unlike npm's sha512. Sigstore verification itself (trust
  root, Fulcio/Rekor checks, Builder identity from the certificate) works
  the same way as npm's. See that ecosystem's doc for the shared
  mechanics.
- Never blocks the upload under the default `accept` policy (only
  `require-valid` does), gated by
  `entitlement.FeatureSLSAProvenance`, and surfaces on the same
  package-detail lookup, same posture as npm's identical feature.
  Hosted packages (`ecosystem=pypi&hosted=true`) get a real catalog row too.
- Verified end-to-end against two real, live-fetched, cross-checked
  artifacts (pip 25.2's actual wheel and PyPI's actual attestation for
  it, via `pypi.org`'s integrity API), not fabricated fixtures.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For PyPI, kurra judges each file of the project index, in both its JSON and HTML forms, by its own `upload-time` (PEP 700). A
file that is too new stays listed, marked yanked with a message that names the policy and the age it requires. `pip` and `uv`
skip a yanked file for a range, so they resolve to the newest version whose files are old enough, and print the reason when an
exact pin selects one; a request for the file is refused with `451`. An index that states no upload times (a private index that
does not implement PEP 700, or one that serves HTML only) gives every file an unknown time, so under the default unknown action
(`block`) every file is marked yanked for an organization with a policy.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Missing features / known gaps

- The mirror's simple-index proxy goes through
  `cache.Gateway.FetchMetadataLiveStale`: credentialed, rate-limited against
  the per-upstream budget, coalesced, and revalidated with conditional
  requests (a last good copy is served stale during an upstream outage).
- A mirror converts the upstream page on every request (the index is not
  cached in its rewritten form), and has no ETag of its own for either
  representation.
- An upstream that signs its file URLs with a query string is not supported
  by a mirror: the query is not carried to the files route.
- The simple root (`/simple/`) is not served on a mirror.
- A mirror's file routes answer GET only (HEAD is a 405): they stream the
  upstream object and have no ETag or Range of their own. A hosted Range
  request is served from a temporary copy because storage cannot read a range.
- A mirror does not notice a cached file that the upstream later removed or
  quarantined.
- The guardrail's cache fallback reads an index held in memory (lost on a
  restart) and the files the mirror cached; a mirror that only ever served an
  index before a restart leaves no record, so the guardrail fails open for it
  when its upstream is down.
- twine shows only the status line of a refusal (Go cannot set a reason
  phrase); the explanation is in the body, which `twine --verbose` and
  `uv publish` print.
- Attestations: the provenance object has no `publisher` entry, and nothing
  checks that the signer is the project's owner.
- There's no wire-protocol delete to mimic (real PyPI/Warehouse only allows
  removal through its web UI), so a release can only be removed via the
  admin API.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  |  |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  |  |
| Registry signature | — Not offered |  | PyPI signs nothing. It stopped accepting publisher PGP signatures in 2023 (old .asc files are still served), and signed repository metadata (PEP 458) is not deployed. It publishes build attestations instead. |
| Build attestation | ● Covered | Public upstream | PEP 740 attestation, for packages from the public registry. |
| Digest check | ● Covered |  | The SHA-256 of each file in the project's simple index, and of each .metadata file. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | — Not offered |  | PyPI has no publisher signature: it removed PGP signatures in 2023. An upload's attestations are judged under build attestation. |
| Build attestation | ○ Partial | Enterprise | The PEP 740 attestations an upload carries are verified against the uploaded file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify them. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
