# Terraform

A pull-through cache for both HashiCorp registry protocols — the
[provider registry
protocol](https://developer.hashicorp.com/terraform/internals/provider-registry-protocol)
and the [module registry
protocol](https://developer.hashicorp.com/terraform/internals/module-registry-protocol)
— in front of `registry.terraform.io`, plus a real implementation of the
[`terraform login`/`tofu login`
protocol](https://developer.hashicorp.com/terraform/internals/login-protocol)
(OpenTofu forked Terraform's protocol verbatim; one implementation serves
both CLIs). `internal/registry/terraform` fetches archives;
`internal/api/terraform.go` owns the two registry protocols;
`internal/api/terraform_oauth.go` owns the login flow.

This is the most structurally different ecosystem here. Every other
fixed-upstream ecosystem can reconstruct a cacheable download URL from
`name` + `version` alone. Terraform can't: the provider protocol hands
back an **opaque** `download_url` (typically `releases.hashicorp.com`,
but not required to be), and the module protocol hands back an opaque
go-getter source string in a response header — neither is naturally an
address on kurra's own host. So `internal/registry/terraform`
base64url-encodes the real upstream URL, **HMAC-signed**, into kurra's
own download route (`EncodeUpstreamURL`/`DecodeUpstreamURL`) — see
[flows.md](flows.md) and [auth.md](auth.md) for why that signature is
load-bearing, not cosmetic.

A tenant can also use kurra as the *origin* for its own Terraform
modules — an **enterprise-only capability**
(`api.Deps.TerraformModulePublish`), same "Group B" shape as Go modules:
the module registry protocol has no public write API either (Terraform
Cloud's own module publish is a proprietary VCS-webhook flow, not
something the `terraform` CLI itself pushes to), so uploading is a plain
`POST /api/v1/tenants/{tenant_id}/terraform-modules` admin endpoint
(multipart: `namespace`, `name`, `system`, `version`, and the module
source `archive`), not an ecosystem-adapter route. Every module-registry
read route still checks a tenant's own uploaded module first, falling
through to the mirror only if nothing's been uploaded by that
namespace/name/system. The download-metadata route's real 204 +
`X-Terraform-Get` redirect is preserved for a published module too —
pointed at kurra's own archive route with a genuine signed, tenant-
bound, short-lived token (reusing the exact `EncodeUpstreamURL`/
`DecodeUpstreamURL` machinery above, with a marker string standing in
for the upstream URL there isn't one of), not an unauthenticated
shortcut — the archive route has no bearer-token auth of its own by
design, so this is load-bearing here too. See the architecture doc's
"Extending kurra" section for the `api.TerraformModulePublishExtension`
seam this plugs into. Terraform *provider* publish is an explicit
non-goal — see the self-hosted publish design's Terraform
section for why (GPG signing infra is a meaningfully larger, separate
design).

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Discovery (`/.well-known/terraform.json`), unauthenticated, pointing
  `providers.v1`/`modules.v1`/`login.v1` at kurra's own routes.
- Provider version-list and download-metadata live-proxy, `download_url`
  rewritten to a signed kurra archive URL; cache-through provider
  archive fetch. Verified live against a real `terraform init` (v1.15.8).
- Module version-list live-proxy; module download-metadata live-proxy
  (a 204 + `X-Terraform-Get` header, not a JSON body), rewritten to a
  signed kurra URL **only** when the source is a plain `http(s)` URL
  kurra can satisfy with one GET.
- A real `terraform login`/`tofu login` OAuth2-shaped exchange
  (`docs/terraform/auth.md`), bridged entirely through the browser's own
  kurra session — the CLI's opening `GET` redirects straight into the web
  console's `/dashboard/terraform-authorize` screen, a real React route
  (`web/src/routes/terraform-authorize.tsx`) that bounces through sign-in
  and back if it isn't already one, then posts to a JSON
  `POST /oauth/terraform/authorize` (session-cookie + CSRF-header
  authenticated, like any other admin-API route) to mint the code. No
  "paste an existing kurra token" fallback — `terraform login` only works
  on a deployment with GitHub login or enterprise SSO configured. Full
  PKCE (S256), a server-enforced loopback-only `redirect_uri`, and a
  signed, expiring, single-use authorization code. The underlying HTTP
  mechanism is confirmed working live; the literal `terraform login`
  command itself needs a real browser, not exercised in a headless
  environment.
- **Enterprise-only:** self-hosted publish — a tenant's own uploaded
  modules, kurra as origin rather than a mirror, via an admin-API upload
  endpoint (the module registry protocol itself has no write API).
  Terraform provider publish is not included — see the paragraph above
  and `enterprise/tfmodulepublish`.

## Missing features / known gaps

- **Only plain `http(s)` module sources are cached** — the module
  protocol's `X-Terraform-Get` follows go-getter syntax, which also
  allows forced getters (`git::`, `hg::`, `s3::`, ...) and a `//subdir`
  suffix; kurra is stdlib-only (no go-getter dependency), so anything
  but a bare URL passes through unrewritten and bypasses the cache
  entirely. In practice this includes many real modules —
  `terraform-aws-modules/vpc/aws`'s real source is a `git::https://...`
  reference, confirmed live.
- **Signature/checksum verification isn't cached.** A provider's
  `shasums_url`/`shasums_signature_url` are left pointing straight at
  `releases.hashicorp.com` — `terraform init`'s verification still works
  against a real client, just not through kurra.
- **No outbound credential support at all** — `registry/terraform.Adapter`
  deliberately doesn't implement `registry.CredentialedAdapter`: the URL
  it fetches is opaque and can legitimately point at a third-party host
  unrelated to a tenant's own registry, so attaching a tenant's registry
  credential would leak it to whatever host the metadata happened to
  name. Private provider/module namespaces are therefore unimplemented —
  both live-proxy paths always issue unauthenticated requests to the
  public registry.
- **The archive routes have no `tenantRateLimit` middleware** (no
  principal exists until `{enc}` is decoded) — they call
  `checkTenantRateLimit` directly inside the handler instead. Functionally
  equivalent, just worth knowing if you're looking for the usual
  middleware chain and not finding it.
- **Discovery requires HTTPS with no fallback** — Terraform's own
  `svchost/disco` client always dials `.well-known/terraform.json` over
  HTTPS, and (confirmed live, cgo-linked build) ignores
  `SSL_CERT_FILE`/`SSL_CERT_DIR`; a self-signed dev cert has to be trusted
  in the OS keychain directly, not just pointed to via env var.
- **In-memory, single-instance state for two things**: the terraform-login
  authorization-code replay guard (`terraformOAuthConsumed`) and the
  signing keys' random-per-process default if `KURRA_URL_SIGNING_KEY`
  is unset — both need the same value shared across every HA replica, or
  a request landing on a different instance than the one that issued a
  token/code fails.
