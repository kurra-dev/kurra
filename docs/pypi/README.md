# PyPI

PyPI is served per registry. A tenant has any number of PyPI registries,
each with a slug, and every PyPI URL is `/pypi/<slug>/...`: point the client
at `https://<kurra>/pypi/<slug>/simple/` (pip, uv, Poetry) or
`https://<kurra>/pypi/<slug>/legacy/` (twine, `uv publish`). A registry is
either a **mirror**, a pull-through cache in front of an upstream package
index (the seeded `pypi` mirror points at `https://pypi.org`), or **hosted**,
where the tenant uploads its own projects and kurra is the origin. Every
tenant starts with a mirror whose slug is `pypi`. An unknown or removed slug is a 404, and the slug is only looked up
among the calling token's own tenant's registries. Errors are plain text,
what pip and twine print.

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
references a shared upstream credential. No credential means an anonymous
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
the upstream's own host is fetched directly. Any other host is fetched only
if the project's own index names it, otherwise the route is a 404; that lookup
reuses the same cached and revalidated page and only happens when the file is
not already cached. The registry's credential is sent to the index host
only, never to a file host. A file whose URL cannot be routed (not http or
https, no path) is dropped from the served page, a query string on an upstream
file URL is not carried, and the provenance and alternate-locations links
that would point clients at the upstream are removed.

`GET /pypi/<slug>/files/{name}/{path}` is cache-through (a specific file is
immutable once published) and also serves `<file>.metadata` (PEP 658) and
`<file>.asc`. The file name must belong to the project in the path: a wheel's
first field, or an sdist's name before a dash that precedes a version, is
normalized and compared, and a mismatch is a 404, so a file cannot be fetched
under another project's name. Uploads to a mirror are refused with 405.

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
`403` with a plain-text body that says so (twine prints it). Reading uploaded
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

**Index.** Built from the files' rows on every read, PEP 691 JSON or PEP 503
HTML per `Accept` (`Vary: Accept`), with `name`, `versions` (one per release),
and per file `filename`, `url`, `hashes.sha256`, `size`, `upload-time`
(UTC, six fractional digits), `requires-python`, `core-metadata` and `yanked`
(the flag is stored; it only affects how the file is listed). URLs are
`<base URL>/pypi/<slug>/files/<name>/<filename>`. A project with no files left
(all releases removed) is an index with empty `files` and `versions`; a name
never uploaded is a 404.

**Canonical version.** Releases are keyed by the PEP 440 canonical form of the
version (`tombstones.CanonicalVersion`), so a version cannot be uploaded again
under another spelling, and a removal or tombstone covers every spelling.

**Removal** has no wire protocol (real PyPI only removes through its web UI),
so it is an admin API route:
`DELETE /api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}`
(needs `pypi:publish`, never license-gated). It soft-removes the release:
the release and its ready files turn `removed` under the release lock, the
index drops them and every file route answers 404 at once, a permanent
tombstone on the canonical version stops it being uploaded again, and the
content stays in storage. Restoring, purging, and cleaning up stale
`pending` rows are not implemented yet.

## Current features

- Per-registry routing under `/pypi/<slug>/`, mirror and hosted kinds.
- Mirror: per-registry upstream, shared upstream credential and cache
  scope; simple-index live-proxy in PEP 691 JSON or PEP 503 HTML (Accept
  negotiated, converted either way) with file-URL rewriting for any file
  host the upstream's index names; cache-through file and `.metadata` fetch
  with the same coalescing/fetch-mode/credential support every ecosystem gets
  from `cache.Gateway`; reserved and ever-hosted names refused (403).
- HTTP Basic inbound auth (password = token), verified live against real
  `pip`, `uv` and `twine`.
- Hosted: validated, streamed, content-addressed uploads with Warehouse's
  duplicate semantics, an index with `requires-python`, `core-metadata` and
  `upload-time`, per-wheel `.metadata`, and soft removal with a tombstone.
  Verified against real `twine`, `uv publish`, `pip` and `uv pip install`
  (`internal/pypihosted`'s client test, and the publish matrix in
  `tests/scripts/matrix/publish.sh`).

## SLSA/in-toto build provenance: enterprise-only

`twine upload` under GitHub trusted publishing sends PEP 740's own
`attestations` field inline, in the same multipart body as the file:
"SHALL be a JSON array" of one-or-more Attestation objects per the spec,
so a single upload can carry more than one (e.g. from more than one
publisher). `HandleUpload` recognizes the field and hands each entry to
a `pypihosted.ProvenanceIngester` after the file is durably stored; the
enterprise build backs it with `enterprise/provenance.Ingester` (the
open-source build wires none, so attestations are ignored there):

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
- Never blocks the upload either way, gated by
  `entitlement.FeatureSLSAProvenance`, and surfaces on the same
  package-detail lookup, same posture as npm's identical feature.
  `ecosystem=pypi-published` packages get a real catalog row too.
- Verified end-to-end against two real, live-fetched, cross-checked
  artifacts (pip 25.2's actual wheel and PyPI's actual attestation for
  it, via `pypi.org`'s integrity API), not fabricated fixtures.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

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
- Mirror and hosted file routes answer GET only (no HEAD, Range or ETag yet).
- A mirror does not notice a cached file that the upstream later removed or
  quarantined.
- No yank API (the flag is stored and rendered), restore, purge, or cleanup
  of a `pending` row left by a crashed upload, and no reservations or
  strict mode for hosted PyPI yet.
- There's no wire-protocol delete to mimic (real PyPI/Warehouse only allows
  removal through its web UI), so a release can only be removed via the
  admin API.
