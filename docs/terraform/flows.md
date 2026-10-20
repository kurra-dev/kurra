# Terraform: API flows

Every request below is made to the registry's own hostname
(`<slug>.<base domain>`). The registry listener resolves the `Host` to the
registry row, and the Terraform handler dispatches by the registry's kind.

## `terraform init`: a hosted module

```mermaid
sequenceDiagram
    participant TF as terraform / tofu
    participant L as registry listener
    participant H as terraformhosted
    participant S as store + storage

    TF->>L: GET https://acme.example.com/.well-known/terraform.json (no auth)
    L-->>TF: {"modules.v1":"/terraform/modules/v1/", "providers.v1":"...", "login.v1":{...}}

    TF->>L: GET /terraform/modules/v1/acme/vpc/aws/versions (Bearer)
    L->>L: Host -> registry (hosted), token tenant == registry tenant
    L->>H: ModuleVersions
    H->>S: ready versions of the module in this registry
    H-->>TF: 200 {"modules":[{"versions":[{"version":"1.2.0"}]}]}

    TF->>L: GET /terraform/modules/v1/acme/vpc/aws/1.2.0/download (Bearer)
    L->>H: ModuleDownload
    H-->>TF: 204, X-Terraform-Get: /terraform/modules/v1/archive/acme/vpc/aws/1.2.0/{token}?archive=tar.gz&checksum=sha256:{digest}

    TF->>L: GET /terraform/modules/v1/archive/acme/vpc/aws/1.2.0/{token}?... (no Authorization)
    L->>L: decode token: registry, tenant, kind, item all match the URL
    L->>H: ModuleArchive(token)
    H->>S: the archive named by the token, from <registry-id>/terraform/blobs/sha256/<digest>
    H-->>TF: 200 archive bytes, Content-Length
    Note over TF: verifies sha256 against checksum=, unpacks as tar.gz
```

A module or version the registry does not hold is `404` and the request never
reaches `registry.terraform.io`. The location in `X-Terraform-Get` is
root-relative (a bare relative path would be refused by the clients), so it
resolves against the host and port the client used.

## `terraform init`: a hosted provider

```mermaid
sequenceDiagram
    participant TF as terraform / tofu
    participant L as registry listener
    participant H as terraformhosted

    TF->>L: GET /terraform/providers/v1/acme/internal/versions (Bearer)
    L->>H: ProviderVersions
    H-->>TF: {"versions":[{"version":"1.0.0","protocols":["5.0"],"platforms":[{"os":"linux","arch":"amd64"}]}]}

    TF->>L: GET /terraform/providers/v1/acme/internal/1.0.0/download/linux/amd64 (Bearer)
    L->>H: ProviderDownload
    H-->>TF: {filename, shasum, download_url, shasums_url, shasums_signature_url, signing_keys}

    TF->>L: GET download_url, shasums_url, shasums_signature_url (signed tokens, no Authorization)
    L->>H: ProviderArchive / ProviderFile
    H-->>TF: zip, SHA256SUMS, binary signature, each exactly as uploaded
    Note over TF: verifies the signature with signing_keys, then the zip against SHA256SUMS
```

## Publishing a provider version

```mermaid
sequenceDiagram
    participant CI as tenant CI
    participant A as admin API
    participant DB as Postgres
    participant S as storage

    Note over CI: signs SHA256SUMS with a private key kurra never sees
    CI->>A: POST .../registries/{id}/terraform-providers (shasums, shasums_sig, package zips)
    A->>A: stream each file to a temp file while hashing; validate names, SHA256SUMS, binary signature
    A->>A: verify the signature against the registry's unrevoked public keys
    A->>DB: claim: insert the version as pending (409 if it exists, is pending or was removed)
    A->>S: write zips, SHA256SUMS and signature at content-addressed keys
    A->>DB: pending -> ready
    A-->>CI: 201
```

## Hosted: remove, restore and purge

```mermaid
sequenceDiagram
    participant Ad as admin (terraform:delete / registries:admin / registries:hard_delete)
    participant A as admin API
    participant DB as Postgres
    participant T as registry_tombstones
    participant S as storage

    Ad->>A: POST .../terraform-modules/remove {namespace, name, system, version}
    A->>DB: tx: lock module, ready row -> removed
    DB->>T: same tx: removed tombstone on the module and canonical version
    A-->>Ad: 200 (the version is a 404 on every route and issued link at once)

    Ad->>A: POST .../terraform-modules/restore {..., version}
    A->>DB: tx: within retention_days, removed -> ready, clear the removed tombstone
    A-->>Ad: 200 (409 past retention or when purged)

    Ad->>A: POST .../terraform-modules/purge {..., version}
    A->>DB: tx: removed -> purged, purged tombstone
    A->>DB: tx: exclusive registry lock, find objects no non-purged row references
    A->>S: DELETE <registry-id>/terraform/blobs/sha256/<digest>
    A-->>Ad: 200 (repeating it repeats the delete)
```

Providers follow the same steps through `terraform-providers/...`; the version
is removed with every platform, and a purge considers its zips, `SHA256SUMS` and
signature. An upload's claim takes the registry lock shared, so it either
commits before a purge decides what is unreferenced, and its content is kept, or
waits and writes its content after the delete.

## Hosted: pending reaper

```mermaid
sequenceDiagram
    participant R as reaper (River, every KURRA_TERRAFORM_REAPER_INTERVAL)
    participant DB as Postgres
    participant S as storage

    R->>DB: pending module and provider rows older than KURRA_TERRAFORM_PENDING_GRACE
    loop each stale claim
        R->>DB: tx: exclusive registry lock, claim still pending and stale, delete it (and an empty module or provider row)
        R->>S: DELETE the objects no other row references
        R->>R: audit hosted.pending_reaped
    end
```

## `terraform init`: a mirror

```mermaid
sequenceDiagram
    participant TF as terraform CLI
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as the mirror's upstream registry

    TF->>CG: GET /terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64 (Bearer)
    CG->>CG: deny list: is the namespace reserved by a hosted registry? (403 before anything else)
    CG->>GW: discovery document (cached, served stale), then the download metadata
    GW->>Up: GET <upstream>/.well-known/terraform.json, then <providers.v1>/hashicorp/random/3.7.2/download/linux/amd64 (the registry's credential, if it has one)
    Up-->>CG: {"download_url":"https://releases.hashicorp.com/...", ...}
    CG->>CG: EncodeMirrorURL(target, download_url, tenant, organization) -> {enc}, HMAC-signed, 5min TTL
    CG-->>TF: 200, download_url rewritten to /terraform/providers/v1/archive/.../{enc}

    TF->>CG: GET /terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/{enc}
    Note over CG: no Authorization header: terraform never resends registry credentials to an opaque download_url
    CG->>CG: DecodeMirrorURL(target from the route, {enc}) -> real URL + tenant; must be this registry's tenant
    CG->>CG: deny list again, from the address the token is bound to
    CG->>GW: FetchWithAdapter(artifact: Path = decoded plain URL, NOT {enc} itself; stored under the registry prefix)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: provider service download metadata, SHA256SUMS and its signature, then the zip
        Note over GW,Up: the credential goes to the upstream's own origin only; a release server or CDN gets none
        Up-->>GW: archive bytes, checked against the signed SHA256SUMS before they are cached
    end
    CG-->>TF: 200 archive bytes
```

`Path` is deliberately the decoded plain URL, not the signed token: the token
embeds an expiry, so two requests for one artifact would otherwise cache
separately.

## Mirror module download: the go-getter cacheable/passthrough split

```mermaid
sequenceDiagram
    participant TF as terraform CLI
    participant CG as kurra
    participant Up as the mirror's upstream registry

    TF->>CG: GET /terraform/modules/v1/{ns}/{name}/{system}/{version}/download
    CG->>Up: GET <modules.v1>/{ns}/{name}/{system}/{version}/download
    Up-->>CG: 204 with X-Terraform-Get, or 200 with {"location": ...}: <go-getter source string>
    Note over CG: only the location is kept; the body, and use_registry_credentials in it, are never relayed
    alt plain http(s) URL, no "::" getter prefix, no "//subdir" suffix, archive type known
        CG-->>TF: 204, X-Terraform-Get rewritten to kurra's archive route (with ?archive=<type> and the upstream's checksum=)
    else git::/hg::/s3:: forced getter, or a //subdir suffix, or an unknown archive type
        alt module_passthrough is allow (the default)
            CG-->>TF: 204, X-Terraform-Get unmodified
            Note over TF: fetches directly from the real source, bypassing kurra
        else module_passthrough is block
            CG-->>TF: 502 naming the setting
        end
    end
```

## Redirect delivery

With delivery mode `redirect`, a provider zip or module archive `GET` on a mirror
or hosted registry is answered with a `307` instead of the bytes. `SHA256SUMS`,
its signature, version lists, download metadata and `HEAD` requests never
redirect.

```mermaid
sequenceDiagram
    participant TF as terraform CLI
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    TF->>CG: GET /terraform/providers/v1/archive/acme/random/3.7.2/linux/amd64/{token}
    CG->>CG: verify the signed token, deny list, cached or published, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>TF: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    TF->>S: GET presigned URL (no Authorization)
    S-->>TF: 200 zip bytes
    TF->>CG: GET .../shasums/{token} (streamed by kurra)
    CG-->>TF: 200 SHA256SUMS
    TF->>TF: check the zip against SHA256SUMS
```

## `terraform login` / `tofu login`

```mermaid
sequenceDiagram
    participant CLI as terraform login (loopback listener)
    participant Browser as user's browser (signed in to the console)
    participant R as registry host
    participant CG as kurra (API host / console)

    CLI->>R: GET /.well-known/terraform.json
    R-->>CLI: login.v1 {client: "kurra-terraform-cli:acme.example.com", authz: https://console/oauth/terraform/authz, token: https://console/oauth/terraform/token}
    CLI->>Browser: opens the authz URL with client_id=kurra-terraform-cli:acme.example.com, PKCE, loopback redirect_uri
    Browser->>CG: GET /oauth/terraform/authz
    CG->>CG: validate: state, client id, PKCE S256, loopback redirect_uri in the advertised port range
    CG-->>Browser: 302 /dashboard/terraform-authorize?...&client_id=...

    Browser->>CG: POST /oauth/terraform/authorize {..., client_id} (session cookie + CSRF header)
    CG->>CG: client id names a registry: it must be a Terraform registry of the signed-in user's tenant (403 otherwise)
    CG->>CG: sign an authorization code (HMAC, 5min TTL, single-use nonce) carrying the principal, PKCE challenge, redirect_uri, client id
    CG-->>Browser: {"redirect_uri": "http://127.0.0.1:1000x/...?code=...&state=..."}
    Browser->>CLI: loopback redirect

    CLI->>CG: POST /oauth/terraform/token (code, redirect_uri, client_id, code_verifier)
    CG->>CG: verify signature/expiry, redirect_uri, client id equal to the one in the code, PKCE
    CG->>CG: record the nonce in the shared store (once, only after every check passed: a failed attempt never burns the code)
    CG-->>CLI: {"access_token": "kurra_...", "token_type": "bearer"}
    Note over CLI: stores the token under the registry hostname given to terraform login
```

The web console's confirmation screen forwards the client id it received
unchanged, which is how the registry travels through the flow without the
screen having to know about registries.
