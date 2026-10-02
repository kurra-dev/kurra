# Go modules

A pull-through cache implementing the [GOPROXY
protocol](https://go.dev/ref/mod#goproxy-protocol) in front of
`proxy.golang.org`. `internal/registry/gomod` fetches a specific version's
content; `internal/api/gomod.go` owns the protocol under one catch-all
route, since gin's wildcard can't be followed by a literal segment the
way `@latest`/`@v/list`/`@v/{version}.{ext}` would need.

Go modules make a stronger immutability guarantee than npm/PyPI/NuGet:
once published, a specific version's `.info`/`.mod`/`.zip` can never
change; only `@latest` and `@v/list` (which versions *exist*) are
mutable. So all three per-version files are cached, not just the zip,
while `@latest`/`@v/list` are still live-proxied. Ecosystem label is
`"go"`, not `"gomod"`: matches the wire route and `Artifact.Ecosystem`;
`gomod` is only the internal Go package/test-directory name.

A tenant can also use kurra as the *origin* for its own Go modules
(`api.Deps.GoModuleHosted`, implemented by `internal/gomodhosted`, open
source like the mirror), with a structurally different write side from
every other ecosystem here: GOPROXY has no public write protocol at all
(modules are "published" by pushing to VCS; proxy.golang.org only ever
mirrors, it never accepts uploads), so instead of an ecosystem route,
uploading is a plain `POST /api/v1/tenants/{tenant_id}/go-modules` admin
endpoint (multipart: `module`, `version`, and the module source `zip`).
Uploads need the hosted-registry license
(`entitlement.FeatureHostedRegistry`), checked per request: an
unlicensed organization's upload is answered `403`. Reading uploaded
modules is never license-gated, so a lapsed organization keeps serving
what it uploaded. Every GOPROXY read route checks a tenant's own
uploaded module first, falling through to the mirror only if nothing's
been uploaded by that path. Upload validates the zip for real against
[`golang.org/x/mod/zip`](https://pkg.go.dev/golang.org/x/mod/zip)'s own
module-zip rules (the `<module>@<version>/` layout, size limits, no
symlinks, `go.mod` naming).

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `@latest`/`@v/list` live-proxy (no URL rewriting needed: neither
  document contains upstream URLs).
- Cache-through `.info`/`.mod`/`.zip` fetch for a specific version, with
  the same coalescing/fetch-mode/credential support every fixed-upstream
  ecosystem gets.
- Inbound auth (`withGoAuth`): Bearer, or HTTP Basic with the token as
  the password (netrc); see the auth caveat below.
- Self-hosted publish (hosted-registry license): a tenant's own
  uploaded modules, kurra as origin rather than a mirror, via an
  admin-API upload endpoint (GOPROXY itself has no write protocol). See
  the paragraph above and `internal/gomodhosted`.

## SLSA/in-toto build provenance

GOPROXY has no publish protocol whatsoever to carry an attestation in:
a module is "published" by pushing a VCS tag, and `proxy.golang.org`
only ever mirrors, never accepts an upload (see the upload endpoint
above, which is entirely kurra's own admin-API invention with no
upstream protocol to match). There's no wire slot to recognize the way
npm/PyPI/Maven have, for the same reason kurra's own upload endpoint
had to be invented rather than implementing something real GOPROXY
defines. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`; see
`docs/npm/README.md`) still works against a self-published module today;
nothing populates it automatically yet.

## Missing features / known gaps

- **`go`'s own HTTP client refuses to send *any* credentials (bearer,
  Basic, or netrc/`GOAUTH`) to a plain-`http://` `GOPROXY`.** Confirmed
  by reading the toolchain source (`cmd/go/internal/web/http.go` rejects
  URL-embedded userinfo outright; `cmd/go/internal/auth.AddCredentials`
  panics if the scheme isn't `https`) and reproducing the error live.
  This isn't a wrong scheme (`withGoAuth` accepts both Bearer and
  Basic); it's a structural gap: auth against `/go/*` is unverifiable with a real `go`
  binary until kurra sits behind TLS. `KURRA_TLS_CERT_FILE`/
  `_KEY_FILE` is the fix; full loop-closure still needs a CA-trusted
  cert, not just any TLS termination.
- The `@latest`/`@v/list` live-proxy goes through
  `cache.Gateway.FetchMetadataLive`: credentialed, rate-limited against the
  per-upstream budget, coalesced, and revalidated with conditional requests.
- No `GONOSUMCHECK`/`GOSUMDB` mirroring (`sum.golang.org`): a client has
  to set `GOSUMDB=off` or otherwise route around kurra for checksum
  verification; only the module proxy protocol itself is implemented.
- Single fixed upstream: no per-tenant private-module-host hostname.
- **Self-hosted publish's own documented approximation**: `@latest`
  picks the highest non-prerelease version by semver precedence
  (`golang.org/x/mod/semver`), falling back to the highest prerelease if
  nothing else exists. Real proxy.golang.org's own selection is more
  involved. The served `.info` document's `Time` field is the upload
  time, not a real VCS tag timestamp (kurra has no VCS to ask).
