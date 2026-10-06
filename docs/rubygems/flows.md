# RubyGems: API flows

## Mirror: index lookup and download

```mermaid
sequenceDiagram
    participant Gem as bundler
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as the registry's upstream

    Gem->>CG: GET /rubygems/rubygems/versions (Basic x:<token>)
    CG->>CG: auth, resolve registry "rubygems" (mirror)
    CG->>GW: FetchMetadataLiveStale (registry's credential)
    GW->>Up: GET /versions
    Up-->>GW: one global flat file, no URLs
    CG->>CG: remove reserved and ever-hosted gems
    CG-->>Gem: 200, ETag = md5 of the body

    Gem->>CG: GET /rubygems/rubygems/info/rake
    CG->>CG: deny list, reputation gate
    CG->>GW: FetchMetadataLiveStale
    GW->>Up: GET /info/rake
    CG-->>Gem: 200 (verbatim)

    Gem->>CG: GET /rubygems/rubygems/gems/rake-13.4.2.gem
    CG->>CG: deny list under every name the file can belong to
    CG->>GW: FetchWithAdapterAndMode(artifact under the registry's prefix)
    alt cache hit
        CG->>GW: current versions document: yanked?
        GW-->>CG: bytes from storage (404 if yanked upstream)
    else cache miss
        opt the registry references an upstream credential
            GW->>GW: resolve it for the tenant (fail closed), attach it
        end
        GW->>Up: GET /gems/rake-13.4.2.gem
        Up-->>GW: .gem bytes
        GW->>GW: verify sha256 against the info line, write to storage
    end
    CG-->>Gem: 200 .gem bytes
    CG->>CG: record usage
```

No URL rewriting anywhere in this flow.

## Redirect delivery

With delivery mode `redirect`, a `.gem` `GET` on a mirror or hosted registry is
answered with a `307` instead of the bytes. The compact index and `HEAD`
requests never redirect.

```mermaid
sequenceDiagram
    participant Gem as bundler
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Gem->>CG: GET /rubygems/team/gems/rake-13.4.2.gem (Basic)
    CG->>CG: authenticate, deny list, cached or pushed, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Gem: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Gem->>S: GET presigned URL (no Authorization)
    S-->>Gem: 200 .gem bytes
    Gem->>Gem: check the compact index checksum
```

## Hosted: push

```mermaid
sequenceDiagram
    participant Gem as gem push
    participant CG as kurra
    participant H as rubygemshosted
    participant DB as Store
    participant S3 as blob storage

    Gem->>CG: POST /rubygems/main/api/v1/gems (raw .gem body)
    CG->>CG: auth, resolve registry "main" (hosted), rubygems:publish
    CG->>H: HandlePush
    H->>H: entitlement (hosted_registry)
    H->>H: stream body to a temp file, bounded, hashing sha256/sha1/sha512
    H->>H: read the tar: metadata.gz (name, version, platform, runtime deps), data.tar.gz is gzip, checksums.yaml.gz matches
    H->>H: validate name and canonical version
    H->>DB: txn 1: gem row, tombstone check, insert version as pending
    alt version exists, is pending or was removed
        DB-->>H: conflict, storage untouched
        H-->>Gem: 409
    else claimed
        H->>S3: PutBlob(<registry-id>/rubygems/blobs/sha256/<sha256>)
        alt write failed
            H->>DB: delete the claim (and the empty gem row)
            H-->>Gem: 502
        else written
            H->>DB: txn 2: pending to ready
            H-->>Gem: 200 Successfully registered gem: name (version)
        end
    end
```

`metadata.gz` is a YAML-serialized `Gem::Specification` carrying Ruby tags
(`!ruby/object:Gem::Version`) and aliases (`*id001`); `yaml.v3` tolerates both
where `goccy/go-yaml` rejects them. A version is read as the text of its scalar,
so an unquoted `2.10` stays `2.10`. Only `:runtime` dependencies are kept.
Versions are immutable: yank removes a version, never replaces it.

## Hosted: Bundler

```mermaid
sequenceDiagram
    participant Gem as bundler
    participant CG as kurra
    participant DB as Store

    Gem->>CG: GET /rubygems/main/versions (Basic x:<token>, If-None-Match, Range)
    CG->>DB: ListAllVersions(tenant, registry)
    CG-->>Gem: 200, 206 or 304: created_at, ---, "name v1,-v2 md5(info)"; ETag is the md5 of the whole body, Repr-Digest its sha-256

    Gem->>CG: GET /rubygems/main/info/kurra-real
    CG->>DB: ListVersions(tenant, registry, name)
    CG-->>Gem: 200 "---" and one line per ready version, ending in checksum, ruby and created_at

    Gem->>CG: GET /rubygems/main/gems/kurra-real-1.0.0.gem
    CG->>DB: GetByFilename (ready versions only)
    CG-->>Gem: 200 .gem bytes from <registry-id>/rubygems/blobs/sha256/<digest>; ETag is the sha256
```

A hosted registry never contacts rubygems.org: a gem it does not have, a
removed version and a removed registry are all 404. The `versions` document is
rebuilt on every read, so it is not append-only. Bundler asks for the bytes it
lacks (`Range: bytes=<size-1>-` with the ETag of its copy); the 206 is correct
when the document only grew, and when it did not, the `Repr-Digest` of the whole
document fails Bundler's check of the assembled file and Bundler fetches the whole
document. A range past the end of a document that shrank is a 416, which Bundler
answers by fetching it whole.

## Hosted: yank

`DELETE /rubygems/{slug}/api/v1/gems/yank` removes `(gem_name, version,
platform)`, the way yank does on rubygems.org: the version is matched by its
canonical form and the platform defaults to `ruby`, and in one transaction the
row becomes `removed` and a permanent tombstone is written. The version
disappears from the `info` document, gets a `-` prefix in `versions`, and its
`.gem` download returns 404 at once. There is no unyank, and the version cannot be
pushed again. The call needs `rubygems:delete`, not `rubygems:publish`. Every
attempt, successful or refused, is audited.

## Hosted: restore and purge

An administrator removes a version through the same operation (`DELETE
/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}/{version}`),
restores it within the registry's retention period (the row returns to `ready` and
its tombstone is deleted in one transaction) and purges it (`removed` to `purged`,
the tombstone becomes permanent, and under a registry-wide content lock the objects
no other row references are deleted). A push's claim takes the same lock shared, so
a claim either commits before the purge decides what is unreferenced, and keeps its
content, or comes after the delete and writes its own.
