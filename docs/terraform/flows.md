# Terraform — API flows

## `terraform init`: provider discovery through cached archive fetch

```mermaid
sequenceDiagram
    participant TF as terraform CLI
    participant CG as cachegate
    participant GW as cache.Gateway
    participant Up as registry.terraform.io

    TF->>CG: GET /.well-known/terraform.json (no auth — HTTPS required)
    CG-->>TF: {"providers.v1":"...", "modules.v1":"...", "login.v1":{...}}

    TF->>CG: GET /terraform/providers/v1/hashicorp/random/versions (Bearer <token>)
    CG->>Up: GET /v1/providers/hashicorp/random/versions
    Up-->>CG: version list (no URLs to rewrite)
    CG-->>TF: 200 (proxied verbatim)

    TF->>CG: GET /terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64
    CG->>Up: GET /v1/providers/hashicorp/random/3.7.2/download/linux/amd64
    Up-->>CG: {"download_url":"https://releases.hashicorp.com/...", "shasums_url":"...", ...}
    CG->>CG: EncodeUpstreamURL(download_url, tenantID, projectID) -> {enc}, HMAC-signed, 5min TTL
    CG->>CG: rewrite download_url -> /terraform/providers/v1/archive/.../{enc}
    Note over CG: shasums_url/shasums_signature_url left pointing at releases.hashicorp.com — not cached
    CG-->>TF: 200 rewritten metadata

    TF->>CG: GET /terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/{enc}
    Note over CG: no Authorization header — terraform never resends registry credentials to an opaque download_url
    CG->>CG: DecodeUpstreamURL({enc}) -> real URL + tenantID + projectID (rejects missing/tampered/expired)
    CG->>CG: builds auth.Principal directly from the decoded payload
    CG->>CG: checkTenantRateLimit(principal.TenantID) — called explicitly, no middleware here
    CG->>GW: FetchWithMode(artifact: Path = decoded plain URL, NOT {enc} itself)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: GET <decoded upstream URL> (always anonymous — no CredentialedAdapter)
        Up-->>GW: archive bytes
        GW->>GW: write to storage, keyed by the plain URL
    end
    CG-->>TF: 200 archive bytes
```

`Path` is deliberately the **decoded plain URL**, not the signed `{enc}`
token itself — the token embeds an expiry, so two independent requests
for the identical artifact would otherwise mint different tokens and
therefore different cache keys, silently defeating caching entirely (a
real regression this project hit once — see
`TestTerraformProviderArchiveHandler_IndependentTokensShareCache`).

## Module download: the go-getter cacheable/passthrough split

```mermaid
sequenceDiagram
    participant TF as terraform CLI
    participant CG as cachegate
    participant Up as registry.terraform.io

    TF->>CG: GET /terraform/modules/v1/{ns}/{name}/{system}/{version}/download
    CG->>Up: GET /v1/modules/{ns}/{name}/{system}/{version}/download
    Up-->>CG: 204, X-Terraform-Get: <go-getter source string>
    alt plain http(s) URL, no "::" getter prefix, no "//subdir" suffix
        CG->>CG: EncodeUpstreamURL(source, tenantID, projectID) -> {enc}
        CG-->>TF: 204, X-Terraform-Get rewritten to cachegate's archive route
        Note over TF,CG: next request follows the same cache-through path as the provider archive above
    else git::/hg::/s3:: forced getter, or a //subdir suffix
        CG-->>TF: 204, X-Terraform-Get unmodified
        Note over TF: fetches directly from the real source — bypasses cachegate entirely
    end
```

## `terraform login` / `tofu login`

```mermaid
sequenceDiagram
    participant CLI as terraform login (loopback listener)
    participant Browser as user's browser
    participant CG as cachegate

    CLI->>Browser: opens GET /oauth/terraform/authz?redirect_uri=http://127.0.0.1:1000x/...&code_challenge=...&client_id=cachegate-terraform-cli
    Browser->>CG: GET /oauth/terraform/authz (no auth — this *is* the login step)
    CG->>CG: validate: state present, client_id matches, PKCE S256, redirect_uri is loopback + advertised port range
    CG-->>Browser: 200 HTML form: "paste an existing cachegate API token"

    Browser->>CG: POST /oauth/terraform/authz (form: same params + pasted token)
    CG->>CG: TokenStore.VerifyToken(pasted token) -> Principal
    CG->>CG: sign an authorization code (HMAC, 5min TTL, single-use nonce) carrying the Principal + code_challenge + redirect_uri
    CG-->>Browser: 303 redirect to redirect_uri?code=...&state=...
    Browser->>CLI: (loopback listener receives the redirect)

    CLI->>CG: POST /oauth/terraform/token (grant_type=authorization_code, code, redirect_uri, client_id, code_verifier)
    CG->>CG: decode+verify code signature/expiry, reject if nonce already consumed
    CG->>CG: redirect_uri/client_id must match the authz request; verify PKCE (SHA256(code_verifier) == code_challenge)
    CG->>CG: TokenStore.CreateToken(same tenant/project/role as the pasted token) -> a brand new auth.Token
    CG-->>CLI: 200 {"access_token": "cg_...", "token_type": "bearer"}
    Note over CLI: writes access_token into credentials.tfrc.json — independently listable/revocable, not the pasted token reused
```
