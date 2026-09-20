# Go modules

A pull-through cache implementing the [GOPROXY
protocol](https://go.dev/ref/mod#goproxy-protocol) in front of
`proxy.golang.org`. `internal/registry/gomod` fetches a specific version's
content; `internal/api/gomod.go` owns the protocol under one catch-all
route, since gin's wildcard can't be followed by a literal segment the
way `@latest`/`@v/list`/`@v/{version}.{ext}` would need.

Go modules make a stronger immutability guarantee than npm/PyPI/NuGet:
once published, a specific version's `.info`/`.mod`/`.zip` can never
change — only `@latest` and `@v/list` (which versions *exist*) are
mutable. So all three per-version files are cached, not just the zip,
while `@latest`/`@v/list` are still live-proxied. Ecosystem label is
`"go"`, not `"gomod"` — matches the wire route and `Artifact.Ecosystem`;
`gomod` is only the internal Go package/test-directory name.

A tenant can also use kurra as the *origin* for its own Go modules — an
**enterprise-only capability** (`api.Deps.GoModulePublish`) with a
structurally different write side from every other ecosystem here:
GOPROXY has no public write protocol at all (modules are "published" by
pushing to VCS — proxy.golang.org only ever mirrors, it never accepts
uploads), so instead of an ecosystem-adapter route, uploading is a plain
`POST /api/v1/tenants/{tenant_id}/go-modules` admin endpoint (multipart:
`module`, `version`, and the module source `zip`). Every GOPROXY read
route still checks a tenant's own uploaded module first, falling
through to the mirror only if nothing's been uploaded by that path.
Upload validates the zip for real against
[`golang.org/x/mod/zip`](https://pkg.go.dev/golang.org/x/mod/zip)'s own
module-zip rules (the `<module>@<version>/` layout, size limits, no
symlinks, `go.mod` naming). See the architecture doc's "Extending
kurra" section for the `api.GoModulePublishExtension` seam this plugs
into, and the self-hosted publish design's "Group B" for why this
ecosystem's publish support looks different from every other one.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `@latest`/`@v/list` live-proxy (no URL rewriting needed — neither
  document contains upstream URLs).
- Cache-through `.info`/`.mod`/`.zip` fetch for a specific version, with
  the same coalescing/fetch-mode/credential support every fixed-upstream
  ecosystem gets.
- Bearer-token inbound auth (`withGoAuth`) — correct in principle, but
  see the auth caveat below.
- **Enterprise-only:** self-hosted publish — a tenant's own uploaded
  modules, kurra as origin rather than a mirror, via an admin-API
  upload endpoint (GOPROXY itself has no write protocol). See the
  paragraph above and `enterprise/gomodpublish`.

## Missing features / known gaps

- **`go`'s own HTTP client refuses to send *any* credentials — bearer,
  Basic, or netrc/`GOAUTH` — to a plain-`http://` `GOPROXY`.** Confirmed
  by reading the toolchain source (`cmd/go/internal/web/http.go` rejects
  URL-embedded userinfo outright; `cmd/go/internal/auth.AddCredentials`
  panics if the scheme isn't `https`) and reproducing the error live.
  This isn't a wrong scheme — `withGoAuth`'s Bearer choice is right — it's
  a structural gap: auth against `/go/*` is unverifiable with a real `go`
  binary until kurra sits behind TLS. `KURRA_TLS_CERT_FILE`/
  `_KEY_FILE` (the architecture doc) is the fix; full loop-closure still
  needs a CA-trusted cert, not just any TLS termination.
- Same as npm/PyPI/NuGet: the `@latest`/`@v/list` live-proxy bypasses
  `cache.Gateway` — no credential, no per-upstream rate limit, no
  coalescing, no conditional requests.
- No `GONOSUMCHECK`/`GOSUMDB` mirroring (`sum.golang.org`) — a client has
  to set `GOSUMDB=off` or otherwise route around kurra for checksum
  verification; only the module proxy protocol itself is implemented.
- Single fixed upstream — no per-tenant private-module-host hostname.
- **Self-hosted publish's own documented approximation**: `@latest`
  picks the highest non-prerelease version by semver precedence
  (`golang.org/x/mod/semver`), falling back to the highest prerelease if
  nothing else exists — real proxy.golang.org's own selection is more
  involved. The served `.info` document's `Time` field is the upload
  time, not a real VCS tag timestamp (kurra has no VCS to ask). See
  the self-hosted publish design's Go modules section.
