# Terraform tests

Validates kurra's Terraform and OpenTofu registry implementation: the mirror
registry (pull-through cache in front of `registry.terraform.io`) and hosted
registries (kurra as the origin of a tenant's own modules and providers).

See `../README.md` first for how to start the server and get a token, and
`docs/terraform/README.md` for how registries, addressing and publishing work.

## Registries are addressed by hostname

Terraform finds a registry's API through service discovery at
`https://<host>/.well-known/terraform.json`, and a module or provider address
carries no path, so every Terraform registry has a hostname of its own:
`<slug>.<registry base domain>`. kurra serves those hostnames on the registry
listener (`KURRA_REGISTRY_LISTEN_ADDR`, base domain
`KURRA_REGISTRY_BASE_DOMAIN`), not on the API host. `make dev-up` starts it on
`:8443` with base domain `local.kurra.dev`, using the same certificate as the API.

The client needs two things the dev stack cannot do for you:

- **The name must resolve to this machine.** `*.local.kurra.dev` resolves to
  `127.0.0.1` in public DNS, so no `/etc/hosts` entry is needed (the registry's
  hostname is in its `hostname` field; the mirror every tenant is seeded with is
  `terraform-<random>.local.kurra.dev`, find it with
  `GET /api/v1/tenants/{tenant}/registries?ecosystem=terraform`).
- **The certificate must be trusted**, with `*.local.kurra.dev` in it:
  `make dev-tls-cert` adds that name, and regenerates a certificate generated
  earlier that lacks it; run `make setup-dev` to trust the new one (or
  `make setup-dev RESET=1` to start from scratch), then `make dev-restart`.
  Terraform's registry client has no `-insecure`/skip-verify equivalent, and the
  macOS build ignores `SSL_CERT_FILE`/`SSL_CERT_DIR`: the certificate has to be
  trusted in the keychain itself (`make setup-dev` does that; undo it with
  `security remove-trusted-cert -d deploy/dev-tls/cert.pem`). On Linux, installing
  it into the system CA store is enough.

## Run (terraform init, the mirror)

```sh
cd tests/terraform
HOST=terraform-xxxx.local.kurra.dev:8443          # the mirror's hostname and the listener port
# versions.tf names the registry as KURRA_TERRAFORM_HOST: put $HOST there (do not commit it)
sed -i.bak "s/KURRA_TERRAFORM_HOST/$HOST/" versions.tf
sed "s/KURRA_TOKEN_PLACEHOLDER/$(cat ../../.dev-admin-token)/; s/KURRA_TERRAFORM_HOST/$HOST/" \
  credentials.tfrc.json.tmpl > credentials.tfrc.json
export TF_CLI_CONFIG_FILE="$PWD/credentials.tfrc.json"
terraform init
```

`versions.tf` pins `hashicorp/random` and a few more providers at the mirror's
hostname, so `init` exercises discovery, the live-proxied version list, the
rewritten download-metadata response and a real cache-through archive fetch end
to end. `main.tf` declares just enough (`random_pet`) to make `init` meaningful;
nothing here is meant to be `apply`d. Run `init` twice (`rm -rf .terraform
.terraform.lock.hcl` between runs) and check `../README.md`'s usage endpoint:
`CacheHitCount` should be 1 after the second, since each run's download-metadata
call mints its own signed archive URL for the same underlying artifact.
`tests/scripts/functional-terraform.sh` does exactly this (make test-functional).

## Run (terraform login)

`terraform login <registry hostname>:8443` opens the console's authorization
screen in your browser (the registry host serves no console, so `login.v1` in its
discovery document points at `KURRA_BASE_URL`); sign in, approve, and the CLI
stores a new, independently revocable token for that hostname. The approval is
refused unless you are signed in to the tenant that owns the registry. The
unit tests in `internal/api` cover the whole exchange (PKCE, redirect URI
validation, code replay, the registry check); the interactive browser step is
not exercised by a real client in the automated tests.

## Routes under test

On the registry hostname:

| Route | Behavior |
|---|---|
| `GET /.well-known/terraform.json` | unauthenticated; root-relative `providers.v1`/`modules.v1`, `login.v1` on the console host |
| `GET /terraform/providers/v1/{namespace}/{type}/versions` | mirror: live-proxied. hosted: the published versions with platforms |
| `GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}` | mirror: live-proxied, `download_url` rewritten. hosted: file name, `shasum`, signed URLs, signing key |
| `GET /terraform/providers/v1/archive/.../{token}` | mirror: cache-through. hosted: the zip, `SHA256SUMS` or signature the token names |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/versions` | mirror: live-proxied. hosted: the published versions |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download` | `204` + `X-Terraform-Get` (with `archive=` and, for hosted, `checksum=`) |
| `GET /terraform/modules/v1/archive/.../{token}` | mirror: cache-through. hosted: the module archive |

On the API host: `GET /oauth/terraform/authz`, `POST /oauth/terraform/authorize`,
`POST /oauth/terraform/token` (login), and for hosted registries
`POST /api/v1/tenants/{tenant}/registries/{registry}/terraform-modules` and
`.../terraform-providers` (uploads).

The archive routes are authenticated by the signed token in the URL, not a
bearer token: Terraform sends no credentials to `download_url`/`X-Terraform-Get`.

## Publish flow (needs a hosted-registry license: `make dev-up EDITION=enterprise`)

Create a hosted registry, then upload (`tests/scripts/functional-terraform-publish.sh`
does all of this with curl):

```sh
TENANT=...   # your tenant id
curl -sk -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"terraform","kind":"hosted","slug":"acme"}' \
  https://localhost:8080/api/v1/tenants/$TENANT/registries    # -> hostname acme.local.kurra.dev

mkdir -p /tmp/kurra-tf-publish && cd /tmp/kurra-tf-publish
echo 'output "hello" { value = "world" }' > main.tf
tar -czf module.tar.gz main.tf

curl -sk -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  -F namespace=kurra -F name=publish-test -F system=aws -F version=1.0.0 \
  -F archive=@module.tar.gz \
  https://localhost:8080/api/v1/tenants/$TENANT/registries/<registry-id>/terraform-modules   # -> 201
```

Then `source = "acme.local.kurra.dev:8443/kurra/publish-test/aws"` in a `module`
block installs it. Uploading the same version again, or the same release with
build metadata (`1.0.0+rebuild`), is `409`; a module the registry does not have is
`404` and never reaches the public registry.

A **provider** needs a signing key. Register the public key
(`POST .../registries/<id>/signing-keys`), build the release the way goreleaser
does, sign `SHA256SUMS` with `gpg --detach-sign` (binary, not `--armor`) and
upload `shasums`, `shasums_sig` and one `package` per platform to
`.../terraform-providers`. kurra verifies the signature and every checksum before
it accepts the version. The Go tests cover this end to end with real clients.

## Real-client tests

- `internal/terraformhosted/terraform_client_test.go` runs the real `terraform`
  and `tofu` containers (`hashicorp/terraform:latest`,
  `ghcr.io/opentofu/opentofu:minimal`) against the registry hostname handler
  over TLS, with the hostname mapped to the host and a throwaway CA. It checks a
  hosted module install, a hosted provider install (signature and checksum
  verified by the client), a wrong token, another tenant's token and a corrupted
  archive or zip. It skips when docker or the images are not available locally,
  and runs against both the in-memory and the Postgres stores
  (`KURRA_TEST_DATABASE_URL`).
- `tests/scripts/matrix/terraform.sh` (`make test-clients-run E=terraform`) runs the
  same clients against the isolated stack built from the committed tree.

## Known gaps

- **Only plain http(s) module sources are cached on a mirror.** The module
  registry protocol's `X-Terraform-Get` header follows go-getter's module-source
  syntax, which also allows forced getters (`git::`, `hg::`, `s3::`, ...) and a
  `//subdir` suffix. kurra has no go-getter dependency, so it can only safely
  reduce a plain `http://`/`https://` URL with no `//subdir` suffix to a single
  cached GET; anything else is passed through unrewritten, and the client fetches
  it directly. Many real modules (`terraform-aws-modules/vpc/aws`) use a git
  source, which is why no public module is pinned in `main.tf`. A mirror's
  `module_passthrough` setting can turn such a source into a `502`.
- **A mirror's upstream and credential come from its registry row.** The default
  mirror is of `registry.terraform.io` and anonymous; a mirror with a credential
  sends it to the upstream registry's own host only.
- **Removing a published version** and the namespace controls for hosted
  registries are not available yet.
