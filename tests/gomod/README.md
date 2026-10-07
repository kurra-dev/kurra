# Go modules cache test

Validates kurra's Go registries (the GOPROXY protocol,
https://go.dev/ref/mod#goproxy-protocol): the pull-through mirror of
`proxy.golang.org` and hosted registries a tenant uploads its own modules to.
Every route lives under a registry, `/go/<slug>/`; every tenant starts with the
mirror `go-proxy`.

See `../README.md` first for how to start the server and get a token.

## Caveat: the real `go` needs TLS

The `go` command will not send *any* credentials (bearer, Basic, or
netrc/`GOAUTH`) to a plain-HTTP proxy: credentials embedded in a `GOPROXY` URL
are refused (`go: refusing to pass credentials to insecure URL`), and
`auth.AddCredentials` panics if the request scheme isn't `https`
(`cmd/go/internal/web/http.go`, `cmd/go/internal/auth/auth.go`).
`GOINSECURE` does not apply to the proxy protocol. So the steps below drive the
plain-HTTP dev listener with `curl`, and the real `go` is exercised over TLS by
the real-client matrix (`make test-clients`, `tests/scripts/matrix/go.sh`, which
uses the dev TLS certificate) and by the Go tests in `internal/gomodhosted`.

## Run the mirror (curl)

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/go-proxy/github.com/pkg/errors/@v/list
# live-proxied, uncached — a newline-separated version list

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/go-proxy/github.com/pkg/errors/@latest
# live-proxied, uncached — {"Version":"...","Time":"..."}

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/go-proxy/github.com/pkg/errors/@v/v0.9.1.zip
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/go-proxy/github.com/pkg/errors/@v/v0.9.1.zip
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"go"` with
`CacheHitCount >= 1`.

## Run the real `go` CLI (needs TLS)

With kurra behind TLS and a certificate `go` trusts, and the token in
`~/.netrc` (`machine <host> login x password <token>`):

```sh
cd tests/gomod
export GOPROXY=https://<host>/go/go-proxy
export GOFLAGS=-mod=mod
go mod init gomodtest 2>/dev/null
go get github.com/pkg/errors@v0.9.1
```

Re-run `go clean -modcache && go mod download github.com/pkg/errors` to force a
second round-trip and confirm the `.zip`/`.mod`/`.info` requests hit kurra's
cache (`../README.md`'s usage check again).

## Publish flow (needs a hosted-registry license — `make dev-up EDITION=enterprise`)

Self-hosted publish — a tenant's own uploaded modules, kurra as *origin* rather
than a mirror — is open source but gated at runtime on
`entitlement.FeatureHostedRegistry`. `make dev-up` runs without a license, so
uploads there get `403`; bring up `make dev-up EDITION=enterprise` instead (mints a
fully-featured local dev license — see `make/Makefile.enterprise.mk`).

GOPROXY has no public write protocol at all (modules are "published" by pushing
to VCS), so uploading is a plain `/api/v1` admin endpoint scoped to a hosted
registry, not a `/go/` route; the `go` tool's refusal to send credentials over
plain HTTP does not apply, since this is `curl` speaking a kurra-native API.

Create a hosted registry first:

```sh
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"go","kind":"hosted","slug":"corp"}' \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> {"id": "<registry-id>", ...}
```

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
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/go-modules
# -> 201

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/corp/example.com/kurra/publish-test/@v/list
# -> v1.0.0

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/corp/example.com/kurra/publish-test/@latest
# -> {"Version":"v1.0.0","Time":"..."} — highest non-prerelease version by real semver precedence

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/corp/example.com/kurra/publish-test/@v/v1.0.0.mod
# -> the go.mod content, read from the uploaded zip at upload time

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/corp/example.com/kurra/publish-test/@v/v1.0.0.zip
# -> 200

# A module this registry does not have is a 404 — it never reaches the public proxy
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/go/corp/github.com/pkg/errors/@v/list
# -> 404

# Re-uploading the exact same version is rejected — immutable once published
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "module=example.com/kurra/publish-test" -F "version=v1.0.0" \
  -F "zip=@module.zip" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/go-modules
# -> 409
```

Upload validates the zip for real against `golang.org/x/mod/zip`'s own
module-zip rules (the `<module>@<version>/` layout requirement, no symlinks,
`go.mod` naming, size limits) and requires the zip's `go.mod` to declare the
uploaded module path — a zip whose internal layout doesn't match the declared
`module`/`version` form fields is rejected with `400`, not silently accepted.

Confirm with `../README.md`'s usage check — a *tenant's own* uploaded modules
are tracked under `Ecosystem` `"go-published"`, separately from the `"go"`
mirror above; `CacheHitCount >= 1` once the `.zip` GET above has run.
