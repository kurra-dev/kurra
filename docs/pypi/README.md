# PyPI

PyPI is served per registry. A tenant has any number of PyPI registries,
each with a slug, and every PyPI URL is `/pypi/<slug>/...`: point the client
at `https://<kurra>/pypi/<slug>/simple/` (pip, uv, Poetry) or
`https://<kurra>/pypi/<slug>/legacy/` (twine, `uv publish`). A registry is
either a **mirror**, a pull-through cache in front of PyPI's two real hosts
(`pypi.org` for the PEP 691 JSON simple index, `files.pythonhosted.org` for
the package files), or **hosted**, where the tenant uploads its own projects
and kurra is the origin. Every tenant starts with a mirror whose slug is
`pypi`. An unknown or removed slug is a 404, and the slug is only looked up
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

Mirror: `GET /pypi/<slug>/simple/{name}/` live-proxies PyPI's simple-index
document (mutable: a new release can appear at any time), asking upstream
for the JSON variant explicitly (`Accept: application/vnd.pypi.simple.v1+json`)
and rewriting every file's `url` to the registry's own files route
(`<base URL>/pypi/<slug>/files/<name>/...`). The base URL is the configured
`KURRA_BASE_URL`, never the request's `Host` header. `GET
/pypi/<slug>/files/{name}/{path}` is cache-through: a specific file is
immutable once published. For now every mirror registry of a tenant uses the
same upstream pair and shares one cache.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Why the file route carries `{name}` as its own segment

`files.pythonhosted.org` paths are hash-addressed
(`packages/<hash>/<file>`) and contain no package name at all. Unlike
npm's tarball URL, the name can't be recovered from the rewritten path
alone, so `rewritePypiFileURLs` bakes it in as
`/pypi/<slug>/files/<name>/<path>` instead.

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
- Mirror: simple-index live-proxy with file-URL rewriting, JSON-only
  (PEP 691), cache-through file fetch with the same coalescing/fetch-mode/
  outbound-credential support every fixed-upstream ecosystem gets from
  `cache.Gateway`.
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

- HTML-only simple-index clients (`pip` before 21.2, or any tool that
  doesn't send the PEP 691 `Accept` header) aren't supported on a mirror: kurra
  always requests and returns the JSON variant. A hosted registry serves
  PEP 503 HTML too.
- The mirror's simple-index proxy goes through
  `cache.Gateway.FetchMetadataLiveStale`: credentialed, rate-limited against
  the per-upstream budget, coalesced, and revalidated with conditional
  requests (a last good copy is served stale during an upstream outage).
- Every mirror registry of a tenant uses the same fixed upstream pair and
  one shared cache for now: no per-registry upstream.
- Hosted file routes answer GET only (no HEAD, Range or ETag yet).
- No yank API (the flag is stored and rendered), restore, purge, or cleanup
  of a `pending` row left by a crashed upload, and no reservations or
  strict mode for hosted PyPI yet.
- There's no wire-protocol delete to mimic (real PyPI/Warehouse only allows
  removal through its web UI), so a release can only be removed via the
  admin API.
