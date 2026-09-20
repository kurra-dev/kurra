# PyPI

A pull-through cache in front of PyPI's two real hosts — `pypi.org` for
the PEP 691 JSON simple index, `files.pythonhosted.org` for the actual
package files — behind one fixed upstream pair, same shape as npm.
`internal/registry/pypi` fetches files; `internal/api/pypi.go` owns the
protocol.

`GET /pypi/simple/{name}/` live-proxies PyPI's simple-index document
(mutable — a new release can appear at any time), asking upstream for the
JSON variant explicitly (`Accept: application/vnd.pypi.simple.v1+json` —
HTML-only clients, `pip` before 21.2, aren't supported) and rewriting
every file's `url` to kurra's own `/pypi/files/` route. `GET
/pypi/files/{name}/{path}` is cache-through — a specific file is
immutable once published.

A tenant can also use kurra as the *origin* for its own PyPI projects —
an **enterprise-only capability** (`api.Deps.PyPIPublish`), same split
npm/Maven/NuGet/Cargo's own publish support makes: every request checks
a tenant's own uploaded project first (looked up by its PEP
503-normalized name — lowercase, runs of `-`/`_`/`.` collapsed to a
single `-`, the only case/separator-insensitive key PyPI itself treats
as the same project), falling through to the pypi.org mirror only if
nothing's been uploaded by that name. `twine upload`'s real Warehouse
legacy-upload multipart `POST /pypi/legacy/` is implemented (digests are
always server-computed from the uploaded bytes, never the client's own
declared `md5_digest`/`sha256_digest`/`blake2_256_digest` — see the
integrity note in the self-hosted publish design). No wire-
protocol delete — Warehouse's own upload API has none — so removing an
uploaded release is an `/api/v1` admin endpoint instead. See
the architecture doc's "Extending kurra" section for the
`api.PyPIPublishExtension` seam this plugs into.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Why the file route carries `{name}` as its own segment

`files.pythonhosted.org` paths are hash-addressed
(`packages/<hash>/<file>`) and contain no package name at all — unlike
npm's tarball URL, the name can't be recovered from the rewritten path
alone, so `rewritePypiFileURLs` bakes it in as `/pypi/files/<name>/<path>`
instead.

## Current features

- Simple-index live-proxy with file-URL rewriting, JSON-only (PEP 691).
- Cache-through file fetch, with the same coalescing/fetch-mode/outbound-
  credential support every fixed-upstream ecosystem gets from
  `cache.Gateway` — see the architecture doc.
- HTTP Basic inbound auth (password = token), verified live against a
  real `pip install` (twice, to confirm an actual cache hit on the
  second run).
- **Enterprise-only:** self-hosted publish — a tenant's own uploaded
  releases, kurra as origin rather than a mirror. See the paragraph
  above and `enterprise/pypipublish`.

## Missing features / known gaps

- HTML-only simple-index clients (`pip` before 21.2, or any tool that
  doesn't send the PEP 691 `Accept` header) aren't supported — kurra
  always requests and returns the JSON variant.
- Same as npm: the simple-index proxy is a plain `http.DefaultClient`
  call, outside `cache.Gateway` entirely — no outbound credential, no
  per-upstream rate limit, no request coalescing, no conditional
  requests. Only the cached file path gets any of those.
- Single fixed upstream pair — no per-tenant private-index hostname the
  way Docker/Helm support.
- **Self-hosted publish's own documented gap**: there's no wire-protocol
  delete to mimic (real PyPI/Warehouse only allows removal through its
  web UI), so an uploaded release can only be removed via the admin API
  — see the self-hosted publish design's PyPI section.
