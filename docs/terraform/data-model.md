# Terraform — data model

**No Terraform-specific database table, and no outbound-credential row**
(unlike every other fixed-upstream ecosystem) — `registry/terraform.Adapter`
deliberately doesn't implement `registry.CredentialedAdapter`, so there's
nothing for a credential row to attach to. Terraform's only per-tenant
state is what already exists generically: `auth.Token` rows (`api_tokens`,
shared by every ecosystem) and cached archive bytes in `storage.Store`.

## Signed capabilities replace database state

Where another ecosystem might reach for a DB row, Terraform uses a
stateless, HMAC-signed, expiring token instead — the same pattern applied
twice, independently:

| | Archive URL (`EncodeUpstreamURL`) | Login authorization code (`signTerraformOAuthCode`) |
|---|---|---|
| Carries | real upstream URL + tenant/project + expiry | verified principal (tenant/project/role/user) + PKCE `code_challenge` + `redirect_uri` + expiry + nonce |
| Signed with | `CACHEGATE_URL_SIGNING_KEY`-derived key (`registry/terraform.SetSigningKey`) | a *different* key, domain-separated from the one above via a distinct sha256 input (`api.SetTerraformOAuthSigningKey`) — same operator secret, never shared key material |
| TTL | 5 minutes (`archiveTokenTTL`) | 5 minutes (`terraformOAuthCodeTTL`) |
| Replay | not tracked — re-requesting the same archive URL is a normal cache hit | tracked — `terraformOAuthConsumed`, an in-memory nonce set; a reused code is rejected |
| Verified by | `DecodeUpstreamURL`, at the archive route itself, in place of a bearer-token check | `parseTerraformOAuthCode`, at the token-exchange route |

Both signing keys are random-per-process if `CACHEGATE_URL_SIGNING_KEY`
is unset — fine for a single instance, but every replica in a
highly-available deployment must be given the same operator-configured
value, or a request that lands on a different instance than the one that
issued the token/code fails signature verification. The nonce-replay set
above is additionally in-memory-only regardless of key sharing — a
different instance doesn't see another instance's consumed nonces, so a
code could in principle be replayed once per instance within its 5-minute
window (low severity: replay only mints another token for the same
already-verified principal, never a privilege escalation).

Cached archive bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"terraform", Name:"providers/{ns}/{type}"
or "modules/{ns}/{name}/{system}", Version:<version>, Path:<decoded
plain upstream URL>}.CacheKey()` — `Path` is the real URL, never the
signed token (see [flows.md](flows.md) for why that distinction is load-
bearing, not stylistic).
