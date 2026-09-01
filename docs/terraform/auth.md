# Terraform — authentication and authorization

Three different auth postures on three different route groups, more than
any other ecosystem here.

## Discovery and login routes — unauthenticated by design

`GET /.well-known/terraform.json` and both `/oauth/terraform/authz`
routes require no token: discovery is how the CLI learns where to send
credentials in the first place, and the authz routes *are* the login
step itself (see below).

## Version-list and download-metadata routes — `withTerraformAuth`

`Authorization: Bearer <kurra-token>` — what `terraform login` and a
static `credentials` block in `.terraformrc`/`credentials.tfrc.json`
both send. Confirmed live against a real `terraform init` (v1.15.8). No
RBAC beyond token validity — every route here is read-only.

## Archive routes — self-authenticating off `{enc}`, not a bearer token

This is Terraform's one real departure from every other ecosystem's auth
wrapper. A real `terraform init` **never resends the registry's stored
credentials** to `download_url`/`X-Terraform-Get` — even rewritten to
point back at kurra's own host, Terraform treats that URL as opaque
and possibly third-party, confirmed against a real client (this is what
first shipped bearer-gated, and a real `terraform init` immediately
401'd on the archive fetch). So instead of `withTerraformAuth`,
`terraformProviderArchiveHandler`/`terraformModuleArchiveHandler` decode
the signed `{enc}` path value directly into an `auth.Principal` — the
signature itself, minted by `EncodeUpstreamURL` moments earlier for an
already-authenticated caller, is what proves identity here, playing the
exact role a bearer token plays everywhere else. `checkTenantRateLimit`
is called explicitly inside the handler for the same reason — no
principal exists yet at the point ordinary `tenantRateLimit` middleware
would need to run.

**This is why the URL has to be HMAC-signed, not just base64-encoded.**
Without a signature, a client holding nothing more than a valid API token
could hand kurra an arbitrary URL — including an internal address —
and get the server to fetch (and cache) it: an SSRF primitive.
`DecodeUpstreamURL` only accepts a value `EncodeUpstreamURL` produced a
moment earlier; a client-crafted or tampered one is rejected as invalid,
same as a forged bearer token would be.

## Login flow security — PKCE and a checked `redirect_uri`

Both of the login protocol's real security requirements are enforced
server-side, not just advertised in discovery:

- **PKCE (RFC 7636, S256 only)** — a bare `plain` challenge or a missing
  one is rejected at the authz step; the token exchange later verifies
  `SHA256(code_verifier) == code_challenge`. This is what makes a stolen
  authorization code useless without the verifier only the CLI's own
  process holds.
- **`redirect_uri` restricted to a loopback host on the advertised port
  range** (`127.0.0.1`/`localhost`, `10000`–`10010`) — checked against
  the actual value, not merely trusted from the client. Without this, a
  crafted authz link could redirect an issued code to an attacker's own
  off-box listener the moment a human approves it.

The authorization code itself is HMAC-signed (a distinct key from the
archive-URL signer — domain-separated, though both derive from the same
operator-configured `KURRA_URL_SIGNING_KEY`), expiring (5 minutes),
and single-use (`terraformOAuthConsumed`, an in-memory nonce set — see
[data-model.md](data-model.md) for its HA caveat).

## What kurra does *not* have: a session-cookie-based human login

`terraformAuthzApproveHandler`'s form asks for an **existing** kurra
API token, not a username/password — kurra has no *session-cookie*
login for this flow to bridge into, by design: even kurra's real login
flows (`docs/oidc/github`'s "Sign in with GitHub", `enterprise/sso`'s
SAML/OIDC) end in an ordinary `auth.Token`, never a session, so there's
no cookie/session state here for the login.v1 protocol's assumption to
hook into. Building one just for this one CLI protocol would be
materially larger than the login.v1 dance itself, and out of scope here.
The token this flow ultimately issues carries the same tenant/project/
role as whatever token was pasted to authorize it — a new, independently
revocable credential, never the pasted one reused.
