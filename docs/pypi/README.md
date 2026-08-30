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
every file's `url` to cachegate's own `/pypi/files/` route. `GET
/pypi/files/{name}/{path}` is cache-through — a specific file is
immutable once published.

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

## Missing features / known gaps

- HTML-only simple-index clients (`pip` before 21.2, or any tool that
  doesn't send the PEP 691 `Accept` header) aren't supported — cachegate
  always requests and returns the JSON variant.
- Same as npm: the simple-index proxy is a plain `http.DefaultClient`
  call, outside `cache.Gateway` entirely — no outbound credential, no
  per-upstream rate limit, no request coalescing, no conditional
  requests. Only the cached file path gets any of those.
- Single fixed upstream pair — no per-tenant private-index hostname the
  way Docker/Helm support.
- No `pip upload`/Warehouse write API — read-only cache, as with every
  other package-manager ecosystem here.
