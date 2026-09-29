# RubyGems: API flows

## Index lookup + download

```mermaid
sequenceDiagram
    participant Gem as gem / bundler
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as rubygems.org

    Gem->>CG: GET /rubygems/versions (Basic x:<token>)
    CG->>GW: FetchMetadataLive
    GW->>Up: GET /versions
    Up-->>GW: one global flat file, no URLs
    CG-->>Gem: 200 (verbatim; merged with published gems if enabled)

    Gem->>CG: GET /rubygems/info/rake
    CG->>CG: reputation gate
    CG->>GW: FetchMetadataLive
    GW->>Up: GET /info/rake
    CG-->>Gem: 200 (verbatim)

    Gem->>CG: GET /rubygems/gems/rake-13.4.2.gem
    CG->>GW: FetchWithMode(artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "rubygems"
            GW->>GW: attach credential.Resolved (raw scheme)
        end
        GW->>Up: GET /gems/rake-13.4.2.gem
        Up-->>GW: .gem bytes
        GW->>GW: write to storage
    end
    CG-->>Gem: 200 .gem bytes
    CG->>CG: record usage
```

No `Range` handling and no URL rewriting anywhere in this flow.

## Publish (enterprise-only)

```mermaid
sequenceDiagram
    participant Gem as gem push
    participant CG as kurra
    participant Ext as rubygemspublish
    participant St as Store + blob storage

    Gem->>CG: POST /rubygems/api/v1/gems (raw .gem body)
    CG->>CG: auth, rubygems:publish
    CG->>Ext: HandlePush
    Ext->>Ext: entitlement (private_registry)
    Ext->>Ext: untar .gem; metadata.gz via yaml.v3 (name, version, platform, runtime deps, ruby version)
    Ext->>Ext: sha256 of the body, computed here
    Ext->>St: store .gem blob, then insert version row
    alt (gem, version, platform) already exists
        Ext->>St: delete the just-stored blob (best effort)
        Ext-->>Gem: 409 Repushing of gem versions is not allowed.
    else new
        Ext-->>Gem: 200 Successfully registered gem: name (version)
    end
```

`metadata.gz` is a YAML-serialized `Gem::Specification` carrying Ruby
tags (`!ruby/object:Gem::Version`); `yaml.v3` tolerates them where
`goccy/go-yaml` rejects them. Only `:runtime` dependencies are kept.
Versions are immutable: yank hides a version, never replaces it.

## Shadow-check and the merged versions file

`info/{name}` and `/gems/{filename}` check the tenant's own gems first
(`ServeInfo`, `ServeGemFile`) and fall through to the mirror when
nothing matches, same as Cargo.

`versions` is one global file, so it is composed instead:

```mermaid
sequenceDiagram
    participant Gem as bundler
    participant CG as kurra
    participant Up as rubygems.org
    participant Ext as rubygemspublish

    Gem->>CG: GET /rubygems/versions
    CG->>Up: live-proxy versions
    Up-->>CG: mirror body
    CG->>Ext: AppendPublishedVersionLines(body)
    Ext->>Ext: drop mirror lines whose gem name the tenant published
    Ext->>Ext: append "name v1,-v2 md5(info document)" per published gem
    Ext-->>CG: merged body
    CG-->>Gem: 200
```

Dropping the shadowed mirror lines keeps `versions` consistent with
`info`, which is already shadowed. A yanked version is prefixed with `-`
in the versions line, as on rubygems.org. The trailing checksum is the
md5 of the gem's info document (compact index's own checksum, not a
security boundary). If the merge fails it is logged and the plain
mirror body is served.

## Yank / unyank

`DELETE /rubygems/api/v1/gems/yank` and `PUT .../unyank` flip the
`yanked` flag on `(gem_name, version, platform)`; platform defaults to
`ruby`. A yanked version disappears from the `info` document, gets a `-`
prefix in `versions`, and its `.gem` download returns 404
(`gem has been yanked`). Unyank reverses all three (no real client drives it; current `gem` dropped un-yank).
