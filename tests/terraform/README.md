# Terraform cache test

Validates kurra's Terraform provider/module registry protocol
implementation and pull-through cache.

**Caveat (historical)**: earlier versions of this file said the
`terraform` binary here was v0.11.13, predating the registry protocol
entirely. That's no longer true — this environment now has v1.15.8 — but
the `curl` walkthrough below is kept as-is; it matches `../nuget/README.md`'s
approach and still covers every route individually. "Run (terraform init)"
below is the real-client path.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once, from the repo root) generates the self-signed
cert `dev-tls-cert` always did and additionally trusts it in your login
keychain — the exact manual `security add-trusted-cert` dance under "Run
(terraform init)" below, automated. `make dev-up` then brings up the
whole stack (postgres, valkey, kurra with TLS on `:8080`) and seeds a
real minted admin token (`cmd/devseed`, printed by `make dev-up` and
saved to `.dev-admin-token` at the repo root):

```sh
sed "s/KURRA_TOKEN_PLACEHOLDER/$(cat ../../.dev-admin-token)/" \
  credentials.tfrc.json.tmpl > credentials.tfrc.json
export TF_CLI_CONFIG_FILE="$PWD/credentials.tfrc.json"
terraform init
```

Confirmed working live against a real v1.15.8 binary — the same
discovery→version-list→archive-cache path "Run (terraform init)" below
walks through in detail.

`terraform login localhost:8080` (see "Run (terraform login)" below)
works the same way once `setup-dev`'s cert is trusted — paste the token
above into the browser form. `make dev-down` tears the stack down (keeps
volumes — data persists across a down/up cycle).

## Run (terraform init)

**Status: works — confirmed against a real `terraform init` (v1.15.8).**
This didn't work the first time: Terraform's provider installer never
forwards the registry's stored credentials to `download_url`, even when
kurra rewrites it to point back at kurra's own host — Terraform
treats that URL as opaque/third-party (reasonably: it's usually a
different host, e.g. releases.hashicorp.com). The archive routes used to
require a bearer token like every other route here, so a real client's
unauthenticated archive fetch got rejected with 401. Fixed by having
`terraformProviderArchiveHandler`/`terraformModuleArchiveHandler`
authenticate off the signed `{enc}` value itself instead of
`withTerraformAuth` — see `terraformProviderArchiveHandler`'s doc in
`internal/api/terraform.go` and `EncodeUpstreamURL`'s doc in
`internal/registry/terraform/terraform.go`. (That fix's first pass also
briefly broke caching itself — folding an expiry into what became the
cache key made every independent request for the same URL miss — and
separately overflowed APFS's 255-byte filename limit; both are covered by
`TestTerraformProviderArchiveHandler_IndependentTokensShareCache` and
`TestArtifactCacheKey_LongPathIsHashed` respectively, so a regression here
should fail loudly rather than needing another live `terraform init` to
notice.)

Terraform's provider service discovery (`svchost/disco`) always dials
`.well-known/terraform.json` over **HTTPS** — there's no plain-HTTP
fallback — so this needs kurra running with TLS:

```sh
make dev-tls-cert
KURRA_TLS_CERT_FILE=deploy/dev-tls/cert.pem \
KURRA_TLS_KEY_FILE=deploy/dev-tls/key.pem \
make run
```

`dev-tls-cert`'s certificate is self-signed, and Terraform's registry
client has no `-insecure`/skip-verify equivalent. Confirmed against the
real v1.15.8 binary: `SSL_CERT_FILE`/`SSL_CERT_DIR` do **not** help — this
build is cgo-linked and validates against the OS keychain directly,
ignoring those env vars. The cert has to be trusted in the keychain itself:

```sh
security add-trusted-cert -d -r trustRoot -p ssl \
  -k ~/Library/Keychains/login.keychain-db deploy/dev-tls/cert.pem
```

That's a real (if narrowly-scoped: SSL policy only, this one cert) system
trust change — confirm before running it, and to undo it afterward:

```sh
security remove-trusted-cert -d deploy/dev-tls/cert.pem
```

Terraform CLI config files don't expand `${VAR}` the way `.npmrc` does, so
generate one from the checked-in template instead of committing a token:

```sh
cd tests/terraform
sed "s/KURRA_TOKEN_PLACEHOLDER/$KURRA_TOKEN/" \
  credentials.tfrc.json.tmpl > credentials.tfrc.json
export TF_CLI_CONFIG_FILE="$PWD/credentials.tfrc.json"

terraform init
```

`versions.tf` pins `hashicorp/random` 3.7.2 at `localhost:8080/...` — the
same provider/version as the curl walkthrough below — so `init` exercises
discovery, the live-proxied version list, the rewritten download-metadata
response, and a real cache-through archive fetch end to end. `main.tf`
declares just enough (`random_pet`) to make `init` meaningful; nothing
here is meant to be `apply`d. Run `init` twice (`rm -rf .terraform
.terraform.lock.hcl` between runs) and check `../README.md`'s usage
endpoint — `CacheHitCount` should be 1 after the second, since each run's
download-metadata call mints its own signed archive URL for the same
underlying artifact. No module block is included — see "Known gaps" below
for why a module fixture can't be pinned reliably (unrelated to the auth
fix above).

## Run (terraform login)

**Status: the underlying HTTP mechanism is confirmed working live**
against a real running kurra (`make dev-up`) — `curl` driving the
same three requests a real CLI's loopback listener would (GET the authz
form, POST it with a token, POST the returned code + PKCE verifier to
`/oauth/terraform/token`) successfully minted a fresh, independently
verifiable bearer token. **The literal `terraform login`/`tofu login`
command itself is still not verified in this environment** — both CLIs
require opening a real browser and driving their own loopback redirect
listener, which a non-interactive sandbox can't do. `internal/api/terraform_oauth_test.go`
covers the same mechanism unit-test-style: the full authz→approve→token
exchange, PKCE, redirect_uri/port validation, and code replay rejection.

```sh
terraform login localhost:8080
```

opens `http://localhost:8080/oauth/terraform/authz?...` in your browser.
Since kurra has no session/password login for a human yet (see
the architecture doc's design-decision entry), the page asks for an
*existing* kurra API token — paste `$KURRA_TOKEN` from
`../README.md`'s setup — rather than a username/password. On submit,
kurra redirects back to the CLI's local listener with a signed
authorization code, which `terraform login` exchanges for a brand new
token at `/oauth/terraform/token` and writes into your `credentials.tfrc.json`
(or `TF_CLI_CONFIG_FILE`, if set) — a real, independently revocable
`auth.Token`, not a copy of the one you pasted.

## Routes under test

| Route | Behavior |
|---|---|
| `GET /.well-known/terraform.json` | static (except `login.v1`'s URLs), unauthenticated, points `providers.v1`/`modules.v1`/`login.v1` at kurra |
| `GET /oauth/terraform/authz` | unauthenticated; renders the token-paste form — see "Run (terraform login)" |
| `POST /oauth/terraform/authz` | verifies the pasted token, redirects to the CLI's loopback listener with a signed code |
| `POST /oauth/terraform/token` | exchanges the code (PKCE-verified) for a new token |
| `GET /terraform/providers/v1/{namespace}/{type}/versions` | live-proxied |
| `GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}` | live-proxied, `download_url` rewritten |
| `GET /terraform/providers/v1/archive/.../{enc}` | cache-through |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/versions` | live-proxied |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download` | live-proxied, 204 + `X-Terraform-Get` rewritten |
| `GET /terraform/modules/v1/archive/.../{enc}` | cache-through |

`{enc}` is the real upstream archive URL plus the requesting
tenant/project and a short expiry, base64url-encoded and HMAC-signed —
see `internal/registry/terraform/terraform.go`'s package doc for why, and
for why the archive routes aren't behind `withTerraformAuth` like every
other route here.

## Run (curl)

Service discovery — should return kurra's own base paths, not
`registry.terraform.io`'s:

```sh
curl -s http://localhost:8080/.well-known/terraform.json
# -> {"modules.v1":"/terraform/modules/v1/","providers.v1":"/terraform/providers/v1/"}
```

### Providers

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/versions | head -c 300
# -> upstream's version list, live-proxied unmodified

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64 \
  | grep -o '"download_url":"[^"]*"\|"shasums_url":"[^"]*"\|"shasums_signature_url":"[^"]*"'
# -> download_url rewritten to http://localhost:8080/terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/<enc>
# -> shasums_url/shasums_signature_url rewritten the same way, to .../archive/hashicorp/random/3.7.2/shasums/<enc>
#    and .../signature/<enc> respectively — both cache/serve through kurra now too

# follow that download_url twice — second call should be a cache hit:
DL_URL=$(curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64 \
  | sed -n 's/.*"download_url":"\([^"]*\)".*/\1/p')
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" "$DL_URL"
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" "$DL_URL"
```

### Modules

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/modules/v1/terraform-aws-modules/vpc/aws/versions | head -c 300
# -> upstream's version list, live-proxied unmodified

curl -sD - -o /dev/null -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/modules/v1/terraform-aws-modules/vpc/aws/5.19.0/download
# -> 204, X-Terraform-Get rewritten to kurra's own module archive route,
#    IF upstream's source is a plain http(s) URL. As of this writing,
#    terraform-aws-modules/vpc/aws's real source is a `git::https://...`
#    reference, which is NOT rewritten (see the gap below) — expect
#    X-Terraform-Get to come back unmodified (pointing at github.com) for
#    this specific module. Pick a module whose registry source is a plain
#    archive URL to see the rewritten/cacheable path in action.
```

## Confirm a cache hit

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"terraform"` with `CacheHitCount >= 1`, for whichever provider/module
archive request above actually hit `archive/{enc}`.

## Publish flow (modules only, needs a hosted-registry license — `make dev-up-ee`)

Self-hosted publish — a tenant's own uploaded modules, kurra as *origin*
rather than a mirror — is open source but gated at runtime on
`entitlement.FeatureHostedRegistry`. `make dev-up` runs without a
license, so uploads there get `403`; bring up `make dev-up-ee` instead
(mints a fully-featured local dev license — see
`make/Makefile.enterprise.mk`). **Provider** publish isn't implemented
at all — GPG signing infrastructure is a meaningfully larger, separate
piece of work.

Like Go modules, the module registry protocol has no public write API
to mimic (Terraform Cloud's own module publish is a proprietary
VCS-webhook flow), so uploading is a plain `/api/v1` admin endpoint,
not a `/terraform/` route:

```sh
mkdir -p /tmp/kurra-tf-publish && cd /tmp/kurra-tf-publish
echo 'resource "null_resource" "publish_test" {}' > main.tf
tar -czf module.tar.gz main.tf
```

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=1.0.0" \
  -F "archive=@module.tar.gz" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/terraform-modules
# -> 201
```

The read side reuses the same versions/download-metadata/archive routes
the mirror uses above — a tenant's own uploaded module is checked first,
falling through to the mirror only if nothing's been uploaded by that
namespace/name/system:

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/modules/v1/kurra/publish-test/aws/versions
# -> {"modules":[{"versions":[{"version":"1.0.0"}]}]}

curl -sD - -o /dev/null -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/modules/v1/kurra/publish-test/aws/1.0.0/download
# -> 204, X-Terraform-Get rewritten to kurra's own archive route — a
#    real signed/expiring/tenant-bound token, same machinery the mirror's
#    own {enc} archive tokens use (a marker string standing in for a real
#    upstream URL — there isn't one), not an unauthenticated shortcut.
#    The archive route has no bearer-token auth of its own by design
#    (see "Routes under test" above), so this is load-bearing.

# follow that X-Terraform-Get value — no Authorization header needed,
# the token itself is the capability:
ARCHIVE_URL=$(curl -sD - -o /dev/null -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/terraform/modules/v1/kurra/publish-test/aws/1.0.0/download \
  | grep -i '^x-terraform-get:' | sed 's/^[Xx]-[Tt]erraform-[Gg]et: *//' | tr -d '\r')
curl -s -o /dev/null -w "%{http_code}\n" "$ARCHIVE_URL"
# -> 200

# Re-uploading the exact same version is rejected — immutable once published
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=1.0.0" \
  -F "archive=@module.tar.gz" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/terraform-modules
# -> 409
```

Confirm with `../README.md`'s usage check — a *tenant's own* uploaded
modules are tracked under `Ecosystem` `"terraform-modules-published"`,
separately from the `"terraform"` mirror above; `CacheHitCount >= 1`
once the archive GET above has run.

## Known gaps

- **Only plain http(s) module sources are cached.** The module registry
  protocol's `X-Terraform-Get` header follows go-getter's module-source
  syntax, which also allows forced getters (`git::`, `hg::`, `s3::`, ...)
  and a `//subdir` suffix for archive subdirectories. kurra is stdlib
  Go only (no go-getter dependency), so it can only safely reduce a plain
  `http://`/`https://` URL with no `//subdir` suffix to a single cached
  GET. Anything else — which in practice includes many real modules, like
  `terraform-aws-modules/vpc/aws` above, whose registry source is a git
  reference — is passed through unrewritten; the client fetches it
  directly, bypassing the cache. See `terraformIsCacheableModuleSource` in
  `internal/api/terraform.go`. This is also why "Run (terraform init)"
  above has no module block: which public modules resolve to a plain
  archive URL (cacheable) vs. a `git::` source (not) isn't documented
  anywhere and can change as publishers update a module, so no module
  reliably belongs in a committed fixture. If you want to exercise the
  module archive route with `terraform init`, add a `module` block sourced
  from `localhost:8080/<namespace>/<name>/<system>` for a module you've
  confirmed has a plain http(s) source via the curl walkthrough below.
- **Private provider/module namespaces are unimplemented.** Both live-proxy
  paths always issue unauthenticated requests to the public
  `registry.terraform.io`, the same pattern npm.go/pypi.go/nuget.go use —
  the client's kurra token is never forwarded upstream.
- **Auth scheme**: `withTerraformAuth` requires `Authorization: Bearer
  <token>` on the versions/download-metadata routes, matching `terraform
  login`'s documented OAuth2-style token exchange and static `credentials`
  blocks in `.terraformrc`/`credentials.tfrc.json` — confirmed live by
  "Run (terraform init)" above. The archive routes deliberately don't use
  it; see that section for why.
