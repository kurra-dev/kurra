# Go modules: authentication and authorization

`withGoAuth` requires `Authorization: Bearer <kurra-token>` or HTTP Basic
with the token as the password (what `go` sends for netrc), correct in
principle but **unverifiable against
a real `go` binary over plain HTTP**: the `go` command's own HTTP client
refuses to attach any credentials at all (bearer, Basic, or netrc/
`GOAUTH`) to a plain-`http://` `GOPROXY` URL, confirmed by reading
`cmd/go/internal/web/http.go`/`cmd/go/internal/auth/auth.go` and
reproducing the exact refusal error live against kurra. This is a
`go`-toolchain policy, not a kurra bug, and it only lifts once
kurra is served over TLS (`KURRA_TLS_CERT_FILE`/`_KEY_FILE`).
`tests/gomod/README.md`'s `curl`-based auth check is what's actually been
exercised; the real `go` CLI run there uses a temporarily-unauthenticated
route to at least verify the protocol shape. No RBAC beyond token
validity: the fetch path is read-only.

## Outbound credential

A tenant can configure an outbound credential for the `go` ecosystem so
kurra's fetch to `proxy.golang.org` (or a private module proxy, if
reconfigured) is authenticated. Attached only on the cached `.info`/
`.mod`/`.zip` path and on the live-proxied `@latest`/`@v/list` requests
(`FetchMetadataLive`). If a configured credential cannot be resolved, the
fetch fails with 502 rather than falling back to anonymous.
