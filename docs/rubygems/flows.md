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
Versions are immutable: yank hides a version, never replaces it.

## Hosted: Bundler

```mermaid
sequenceDiagram
    participant Gem as bundler
    participant CG as kurra
    participant DB as Store

    Gem->>CG: GET /rubygems/main/versions (Basic x:<token>, If-None-Match, Range)
    CG->>DB: ListAllVersions(tenant, registry)
    CG-->>Gem: 200 (or 304) created_at, ---, "name v1,-v2 md5(info)"; ETag is the md5 of the body

    Gem->>CG: GET /rubygems/main/info/kurra-real
    CG->>DB: ListVersions(tenant, registry, name)
    CG-->>Gem: 200 "---" and one line per non-yanked version

    Gem->>CG: GET /rubygems/main/gems/kurra-real-1.0.0.gem
    CG->>DB: GetByFilename (ready versions only)
    CG-->>Gem: 200 .gem bytes from <registry-id>/rubygems/blobs/sha256/<digest>
```

A hosted registry never contacts rubygems.org: a gem it does not have, a
yanked version and a removed registry are all 404. The `versions` document is
rebuilt on every read, so it is not append-only; the response ignores `Range`
and answers with the whole document, which Bundler accepts and checks against
the `ETag`.

## Hosted: yank / unyank

`DELETE /rubygems/{slug}/api/v1/gems/yank` and `PUT .../unyank` flip the
`yanked` flag on `(gem_name, version, platform)`; the version is matched by its
canonical form and the platform defaults to `ruby`. A yanked version disappears
from the `info` document, gets a `-` prefix in `versions`, and its `.gem`
download returns 404 (`gem has been yanked`). Unyank reverses all three (no real
client drives it; current `gem` dropped un-yank).
