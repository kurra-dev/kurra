# Go modules cache test

Validates kurra's Go module pull-through cache (the GOPROXY protocol,
https://go.dev/ref/mod#goproxy-protocol) using the real `go` client.

See `../README.md` first for how to start the server and get a token.

## Caveat: auth could not be exercised end-to-end with the real `go` tool

`kurra`'s `/go` routes require a bearer token (`withGoAuth`), matching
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
kurra bug; `make run` here serves plain HTTP with no local ecosystem
that would let a self-signed cert clear Go's TLS validation for the
`GOPROXY` protocol path specifically (unlike direct-VCS fetches,
`GOINSECURE` doesn't apply to it — verified in
`cmd/go/internal/modfetch/proxy.go`, which always calls
`web.Get(web.DefaultSecurity, ...)`). Bearer auth only actually reaches
`go` once kurra sits behind TLS (e.g. a reverse proxy terminating
HTTPS in front of it) — which is out of scope for this local smoke test.

The `curl` steps below are what's actually been verified against a
running server. The `go` CLI steps after that exercise the *protocol
shape* (which is what matters for the caching logic) against a
temporarily unauthenticated route — see the note there.

## Run (curl — verified, exercises real auth)

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@v/list
# live-proxied, uncached — a newline-separated version list

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@latest
# live-proxied, uncached — {"Version":"...","Time":"..."}

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/github.com/pkg/errors/@v/v0.9.1.zip
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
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
reverse-proxy-with-TLS in front of kurra that a token could actually
reach.

```sh
cd tests/gomod
export GOPROXY=http://localhost:8080/go/,direct
export GOSUMDB=off   # kurra doesn't mirror sum.golang.org
export GOFLAGS=-mod=mod
go mod init gomodtest 2>/dev/null
go get github.com/pkg/errors@v0.9.1
```

Re-run `go clean -modcache && go mod download github.com/pkg/errors` to
force a second round-trip and confirm the `.zip`/`.mod`/`.info` requests
hit kurra's cache (`../README.md`'s usage check again).

## Publish flow (needs a hosted-registry license — `make dev-up-ee`)

Self-hosted publish — a tenant's own uploaded modules, kurra as *origin*
rather than a mirror — is open source but gated at runtime on
`entitlement.FeatureHostedRegistry`. `make dev-up` runs without a license,
so uploads there get `403`; bring up `make dev-up-ee` instead (mints a
fully-featured local dev license — see `make/Makefile.enterprise.mk`).

Unlike every other ecosystem, GOPROXY has no public write protocol at
all to mimic (modules are "published" by pushing to VCS), so uploading
is a plain `/api/v1` admin endpoint, not a `/go/` route — the auth
caveat above (the real `go` tool refusing credentials over plain HTTP)
doesn't apply here at all, since this is `curl` speaking a kurra-native
admin API, not the GOPROXY protocol.

```sh
mkdir -p /tmp/kurra-gomod-publish/example.com/kurra/publish-test@v1.0.0
cd /tmp/kurra-gomod-publish
cat > example.com/kurra/publish-test@v1.0.0/go.mod <<'EOF'
module example.com/kurra/publish-test

go 1.21
EOF
rm -f module.zip
# -D: no directory entries — golang.org/x/mod/zip requires every entry's
# path to itself start with "<module>@<version>/"; a plain directory
# entry for "example.com/" alone doesn't and fails validation.
zip -qrD module.zip example.com/kurra/publish-test@v1.0.0
```

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "module=example.com/kurra/publish-test" -F "version=v1.0.0" \
  -F "zip=@module.zip" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/go-modules
# -> 201

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/example.com/kurra/publish-test/@v/list
# -> v1.0.0

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/example.com/kurra/publish-test/@latest
# -> {"Version":"v1.0.0","Time":"..."} — highest non-prerelease version by real semver precedence

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/example.com/kurra/publish-test/@v/v1.0.0.mod
# -> the go.mod content, extracted from inside the uploaded zip at upload time

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/example.com/kurra/publish-test/@v/v1.0.0.zip
# -> 200

# Re-uploading the exact same version is rejected — immutable once published
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "module=example.com/kurra/publish-test" -F "version=v1.0.0" \
  -F "zip=@module.zip" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/go-modules
# -> 409
```

Upload validates the zip for real against `golang.org/x/mod/zip`'s own
module-zip rules (the `<module>@<version>/` layout requirement, no
symlinks, `go.mod` naming, size limits) — a zip whose internal layout
doesn't match the declared `module`/`version` form fields is rejected
with `400`, not silently accepted.

Confirm with `../README.md`'s usage check — a *tenant's own* uploaded
modules are tracked under `Ecosystem` `"go-published"`, separately from
the `"go"` mirror above; `CacheHitCount >= 1` once the `.zip` GET above
has run.
