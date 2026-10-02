# PyPI

A pull-through cache in front of PyPI's two real hosts (`pypi.org` for
the PEP 691 JSON simple index, `files.pythonhosted.org` for the actual
package files) behind one fixed upstream pair, same shape as npm.
`internal/registry/pypi` fetches files; `internal/api/pypi.go` owns the
protocol.

`GET /pypi/simple/{name}/` live-proxies PyPI's simple-index document
(mutable: a new release can appear at any time), asking upstream for the
JSON variant explicitly (`Accept: application/vnd.pypi.simple.v1+json`;
HTML-only clients, `pip` before 21.2, aren't supported) and rewriting
every file's `url` to kurra's own `/pypi/files/` route. `GET
/pypi/files/{name}/{path}` is cache-through: a specific file is
immutable once published.

A tenant can also use kurra as the *origin* for its own PyPI projects
(`api.Deps.PyPIHosted`, implemented by `internal/pypihosted`, open
source like the mirror). Uploads need the hosted-registry license
(`entitlement.FeatureHostedRegistry`), checked per request: an
unlicensed organization's `twine upload` is answered `403` with a
plain-text body that says so (twine prints it). Reading uploaded
projects and removing a release are never license-gated, so a lapsed
organization keeps serving and can clean up what it uploaded. Every
request checks a tenant's own uploaded project first (looked up by its PEP
503-normalized name: lowercase, runs of `-`/`_`/`.` collapsed to a
single `-`, the only case/separator-insensitive key PyPI itself treats
as the same project), falling through to the pypi.org mirror only if
nothing's been uploaded by that name. `twine upload`'s real Warehouse
legacy-upload multipart `POST /pypi/legacy/` is implemented (digests are
always server-computed from the uploaded bytes, never the client's own
declared `md5_digest`/`sha256_digest`/`blake2_256_digest`: the same
integrity invariant every self-hosted publish path in this codebase
follows). No wire-protocol delete (Warehouse's own upload API has
none), so removing an uploaded release is an `/api/v1` admin endpoint
instead.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Why the file route carries `{name}` as its own segment

`files.pythonhosted.org` paths are hash-addressed
(`packages/<hash>/<file>`) and contain no package name at all. Unlike
npm's tarball URL, the name can't be recovered from the rewritten path
alone, so `rewritePypiFileURLs` bakes it in as `/pypi/files/<name>/<path>`
instead.

## Current features

- Simple-index live-proxy with file-URL rewriting, JSON-only (PEP 691).
- Cache-through file fetch, with the same coalescing/fetch-mode/outbound-
  credential support every fixed-upstream ecosystem gets from
  `cache.Gateway`.
- HTTP Basic inbound auth (password = token), verified live against a
  real `pip install` (twice, to confirm an actual cache hit on the
  second run).
- Self-hosted publish: a tenant's own uploaded releases, kurra as
  origin rather than a mirror, gated by the hosted-registry license. See
  the paragraph above and `internal/pypihosted`.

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
  `ecosystem=pypi-published` packages now get a real catalog row too
  (fixed alongside this feature).
- Verified end-to-end against two real, live-fetched, cross-checked
  artifacts (pip 25.2's actual wheel and PyPI's actual attestation for
  it, via `pypi.org`'s integrity API), not fabricated fixtures.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

## Missing features / known gaps

- HTML-only simple-index clients (`pip` before 21.2, or any tool that
  doesn't send the PEP 691 `Accept` header) aren't supported: kurra
  always requests and returns the JSON variant.
- The simple-index proxy goes through `cache.Gateway.FetchMetadataLiveStale`:
  credentialed, rate-limited against the per-upstream budget, coalesced, and
  revalidated with conditional requests (a last good copy is served stale
  during an upstream outage).
- Single fixed upstream pair: no per-tenant private-index hostname the
  way Docker/Helm support.
- **Self-hosted publish's own documented gap**: there's no wire-protocol
  delete to mimic (real PyPI/Warehouse only allows removal through its
  web UI), so an uploaded release can only be removed via the admin API.
