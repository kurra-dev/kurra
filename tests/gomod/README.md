# Go modules cache test

Validates cachegate's Go module pull-through cache (the GOPROXY protocol,
https://go.dev/ref/mod#goproxy-protocol) using the real `go` client.

See `../README.md` first for how to start the server and get a token.

## Caveat: auth could not be exercised end-to-end with the real `go` tool

`cachegate`'s `/go` routes require a bearer token (`withGoAuth`), matching
npm/NuGet's convention. That part is unverified against the real `go` CLI
locally — not because of a scheme mismatch (like PyPI/NuGet had), but
because of a hard client-side restriction confirmed by reading
`cmd/go/internal/web/http.go` and `cmd/go/internal/auth/auth.go` in the Go
toolchain source, then reproducing it live against a local stub server:

- Credentials embedded in a `GOPROXY` URL
  (`http://x:$TOKEN@host/...`) are refused before any request is even
  made, once the scheme is plain `http`:
  `go: refusing to pass credentials to insecure URL: http://x:xxxxx@...`
  (`web/http.go`, checked against `insecure.User != nil`).
- `GOAUTH` (netrc, a custom command, `git`) is not just skipped over
  plain HTTP — `auth.AddCredentials` **panics** if the request scheme
  isn't `https`.

In short: the `go` command will not send *any* credentials — bearer,
Basic, or netrc — to a plain-HTTP proxy, full stop. This isn't a
cachegate bug; `make run` here serves plain HTTP with no local ecosystem
that would let a self-signed cert clear Go's TLS validation for the
`GOPROXY` protocol path specifically (unlike direct-VCS fetches,
`GOINSECURE` doesn't apply to it — verified in
`cmd/go/internal/modfetch/proxy.go`, which always calls
`web.Get(web.DefaultSecurity, ...)`). Bearer auth only actually reaches
`go` once cachegate sits behind TLS (e.g. a reverse proxy terminating
HTTPS in front of it) — which is out of scope for this local smoke test.

The `curl` steps below are what's actually been verified against a
running server. The `go` CLI steps after that exercise the *protocol
shape* (which is what matters for the caching logic) against a
temporarily unauthenticated route — see the note there.

## Run (curl — verified, exercises real auth)

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@v/list
# live-proxied, uncached — a newline-separated version list

curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@latest
# live-proxied, uncached — {"Version":"...","Time":"..."}

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@v/v0.9.1.zip
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@v/v0.9.1.zip
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"go"`
with `CacheHitCount >= 1`.

## Run (real `go` CLI, if you drop auth locally — protocol shape only)

The steps above prove auth and caching both work; this proves the
protocol translation itself satisfies a real `go` client end-to-end. It
needs `withGoAuth` temporarily removed from the `/go` route registration
(not done in this checked-in state, for the reasons above), or a local
reverse-proxy-with-TLS in front of cachegate that a token could actually
reach.

```sh
cd tests/gomod
export GOPROXY=http://localhost:8080/go/,direct
export GOSUMDB=off   # cachegate doesn't mirror sum.golang.org
export GOFLAGS=-mod=mod
go mod init gomodtest 2>/dev/null
go get github.com/pkg/errors@v0.9.1
```

Re-run `go clean -modcache && go mod download github.com/pkg/errors` to
force a second round-trip and confirm the `.zip`/`.mod`/`.info` requests
hit cachegate's cache (`../README.md`'s usage check again).
