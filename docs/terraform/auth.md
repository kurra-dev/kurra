# Terraform: authentication and authorization

Four different auth postures on four kinds of route, more than any other
ecosystem here.

## Discovery and the login entry point: unauthenticated by design

`GET /.well-known/terraform.json` (on the registry host) and `GET
/oauth/terraform/authz` (on the API host) require no token: discovery is how the
CLI learns where to send credentials in the first place, and the authz route *is*
the login step (see below): it does nothing but validate the request and redirect
into the web console.

## Version lists and download metadata: a bearer token of the registry's tenant

`Authorization: Bearer <kurra-token>`: what `terraform login` and a static
`credentials` block in the CLI configuration both send. Because a registry
hostname is global, a valid token is not enough: the token's tenant must be the
tenant that owns the registry, else `403`. Every route here is read-only, so no
RBAC permission beyond a valid token is needed. A hosted registry's rows are
looked up only under the registry resolved from the host and the tenant that
owns it, so one tenant's token never reaches another tenant's rows.

Terraform and OpenTofu send only a bearer credential and do not wait for a
challenge; a `401` still carries `WWW-Authenticate: Bearer realm="kurra"` and the
registry protocols' `{"errors": [...]}` body. A write method on a protocol route
needs the same token and is `405`, audited on a hosted registry.

Publishing is different: the upload routes live on the API host, are admin-API
routes (`withAdminAuth`), and need the `terraform:publish` permission and
the hosted-registry license. The permission is checked inside the handler, after
the registry is found, so a refused attempt is audited with the registry it named. kurra holds no private signing key, so there is no
permission for signing: the tenant signs a provider's `SHA256SUMS` itself and
kurra verifies the signature against a key registered on the registry.

Removing a module or provider version (`terraform-modules/remove`,
`terraform-providers/remove`) needs `terraform:delete`. `terraform:publish`
does not imply it. Restore stays `registries:admin` and purge
`registries:hard_delete`.

## Archive downloads: a signed token in the URL, not a bearer token

This is Terraform's one real departure from every other ecosystem's auth
wrapper. Terraform and OpenTofu **never resend the registry's stored credentials**
to `download_url`/`X-Terraform-Get`, even when it points back at the same host:
the URL is treated as opaque and possibly third-party (confirmed against real
clients). So the archive routes authenticate off the signed token in the URL
itself, minted moments earlier for an already-authenticated caller; the signature
plays the role a bearer token plays elsewhere. `checkTenantRateLimit` is called
explicitly once the token has been decoded, since no principal exists before.

**Mirror:** the token carries the upstream URL, the tenant and the tenant's
organization (the fetch needs it to apply the organization's private-network
allowlist), and it is signed for one target: the registry, the kind of file (zip,
`SHA256SUMS`, signature, module archive), the address, the version and, for a zip,
the platform. The route's own address, version and platform are what the target is
rebuilt from, so a URL edited to name anything else, a token issued for another
registry, kind of file or tenant, or one minted for a hosted registry is `401`, and
the name the deny list is asked about is the one the token binds. The signature is
what stops a client with nothing more than a valid API token handing kurra an
arbitrary URL, including an internal address, to fetch and cache: an SSRF
primitive.

The mirror's upstream credential is never in the token and never sent to a second
host: it goes to the upstream registry's own origin (scheme, host, port) only, so a
download location on a release server or CDN is fetched anonymously. A
registry with no credential sends no `Authorization` header at all.

**Hosted:** the token carries no URL (there is none) but the artifact: the
registry id, the kind of file (module archive, provider zip, `SHA256SUMS`,
signature), namespace, name, system, canonical version and, for a zip, the
platform, plus the tenant. The handler serves **what the token says** and treats
the rest of the URL as decoration. The router refuses (`401`) a token that is
missing, malformed, tampered with or expired, was issued for another registry or
tenant, was issued for a different kind of file than the route serves, or names an
item other than the one in the URL. A leaked `X-Terraform-Get` URL (visible in
`TF_LOG=debug` and proxy logs) therefore fetches that one archive for five minutes
and nothing else: not another version, not another module of the tenant, not
another registry's copy, not the `SHA256SUMS` of a provider whose zip token it is.

## Login flow security

The login protocol's real security requirements are enforced server-side, not just
advertised in discovery:

- **PKCE (RFC 7636, S256 only)**: a bare `plain` challenge or a missing one is
  rejected at the authz step; the token exchange later verifies
  `SHA256(code_verifier) == code_challenge`. This is what makes a stolen
  authorization code useless without the verifier only the CLI's own process
  holds.
- **`redirect_uri` restricted to a loopback host on the advertised port range**
  (`127.0.0.1`/`localhost`, `10000`–`10010`): checked against the actual value,
  not merely trusted from the client. Without this, a crafted authz link could
  redirect an issued code to an attacker's own listener the moment a human
  approves it.
- **The registry is bound into the client id.** A registry hostname serves no
  console and no session, so the login runs on the console host with the registry
  named in the client id (`kurra-terraform-cli:<hostname>`). The approval step
  refuses unless the signed-in user's tenant owns that registry (`403`), `404` for
  a host that is not a Terraform registry, and the token request must present the
  client id the code was issued for.

The authorization code is HMAC-signed (a distinct key from the URL-token signer;
domain-separated, though both derive from the same operator-configured
`KURRA_URL_SIGNING_KEY`), expiring (5 minutes) and single-use
(`terraformOAuthConsumed`, an in-memory nonce set: see [data-model.md](data-model.md)
for its HA caveat).

## The human-auth bridge: the browser's existing kurra session, always

kurra has a session-cookie login (`internal/session`, created by "Sign in with
GitHub" and by enterprise SSO), which is exactly what the login.v1 protocol assumes a
login server already has, and the *only* thing this flow bridges to. There is no
"paste an existing kurra token" fallback: a deployment with neither GitHub login
nor enterprise SSO configured can't complete `terraform login`.

- `GET /oauth/terraform/authz` (`terraformAuthzHandler`) validates the request and
  redirects into the web console's own `/dashboard/terraform-authorize` screen,
  which bounces an unauthenticated visitor to sign-in and back and always requires
  a click: a crafted authz link can't silently authorize on a victim's behalf.
- Clicking "Authorize" there calls `POST /oauth/terraform/authorize`
  (`terraformAuthorizeHandler`), an ordinary JSON endpoint behind `withAdminAuth`
  (session cookie plus CSRF header). It mints the signed authorization code for
  whichever principal `withAdminAuth` resolved, and hands back the CLI's loopback
  `redirect_uri` (`?code=&state=`).

The token this flow issues carries the same tenant/role as the session that
authorized it: a new, independently revocable credential, never the session cookie
itself.
