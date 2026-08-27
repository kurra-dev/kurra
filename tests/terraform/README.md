# Terraform cache test

Validates cachegate's Terraform provider/module registry protocol
implementation and pull-through cache.

**Caveat**: the `terraform` binary installed in this environment is
v0.11.13, which predates the registry protocol implemented here entirely
(introduced in Terraform 0.12+/0.13+) — it cannot exercise these routes.
Every step below is `curl` against the running server instead, matching
`../nuget/README.md`'s approach for the same reason. None of this has been
verified against a real `terraform init`.

See `../README.md` first for how to start the server and get a token.

## Routes under test

| Route | Behavior |
|---|---|
| `GET /.well-known/terraform.json` | static, unauthenticated, points `providers.v1`/`modules.v1` at cachegate |
| `GET /terraform/providers/v1/{namespace}/{type}/versions` | live-proxied |
| `GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}` | live-proxied, `download_url` rewritten |
| `GET /terraform/providers/v1/archive/.../{enc}` | cache-through |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/versions` | live-proxied |
| `GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download` | live-proxied, 204 + `X-Terraform-Get` rewritten |
| `GET /terraform/modules/v1/archive/.../{enc}` | cache-through |

`{enc}` is the real upstream archive URL, base64url-encoded — see
`internal/registry/terraform/terraform.go`'s package doc for why.

## Run (curl)

Service discovery — should return cachegate's own base paths, not
`registry.terraform.io`'s:

```sh
curl -s http://localhost:8080/.well-known/terraform.json
# -> {"modules.v1":"/terraform/modules/v1/","providers.v1":"/terraform/providers/v1/"}
```

### Providers

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/versions | head -c 300
# -> upstream's version list, live-proxied unmodified

curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64 \
  | grep -o '"download_url":"[^"]*"'
# -> rewritten to http://localhost:8080/terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/<enc>
# note shasums_url/shasums_signature_url are left pointing at releases.hashicorp.com — see terraform.go's doc

# follow that download_url twice — second call should be a cache hit:
DL_URL=$(curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64 \
  | sed -n 's/.*"download_url":"\([^"]*\)".*/\1/p')
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" "$DL_URL"
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" "$DL_URL"
```

### Modules

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/terraform/modules/v1/terraform-aws-modules/vpc/aws/versions | head -c 300
# -> upstream's version list, live-proxied unmodified

curl -sD - -o /dev/null -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/terraform/modules/v1/terraform-aws-modules/vpc/aws/5.19.0/download
# -> 204, X-Terraform-Get rewritten to cachegate's own module archive route,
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

## Known gaps

- **Signature/checksum verification is not cached or rewritten.**
  `shasums_url`/`shasums_signature_url` in the provider download-metadata
  response point straight at upstream (`releases.hashicorp.com` for
  HashiCorp-published providers). `terraform init`'s checksum/signature
  verification would still work against a real client, just not through
  cachegate's cache.
- **Only plain http(s) module sources are cached.** The module registry
  protocol's `X-Terraform-Get` header follows go-getter's module-source
  syntax, which also allows forced getters (`git::`, `hg::`, `s3::`, ...)
  and a `//subdir` suffix for archive subdirectories. cachegate is stdlib
  Go only (no go-getter dependency), so it can only safely reduce a plain
  `http://`/`https://` URL with no `//subdir` suffix to a single cached
  GET. Anything else — which in practice includes many real modules, like
  `terraform-aws-modules/vpc/aws` above, whose registry source is a git
  reference — is passed through unrewritten; the client fetches it
  directly, bypassing the cache. See `terraformIsCacheableModuleSource` in
  `internal/api/terraform.go`.
- **Private provider/module namespaces are unimplemented.** Both live-proxy
  paths always issue unauthenticated requests to the public
  `registry.terraform.io`, the same pattern npm.go/pypi.go/nuget.go use —
  the client's cachegate token is never forwarded upstream.
- **Auth scheme confidence**: `withTerraformAuth` requires
  `Authorization: Bearer <token>`, matching `terraform login`'s documented
  OAuth2-style token exchange and static `credentials` blocks in
  `.terraformrc`/`credentials.tfrc.json`. This is well-documented Terraform
  CLI behavior, but — like every ecosystem here except npm/PyPI/NuGet —
  unverified against a real `terraform` binary in this environment.
