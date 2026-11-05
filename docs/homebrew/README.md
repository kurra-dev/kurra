# homebrew

Homebrew bottles (prebuilt formula binaries). A bottle is an OCI blob in
`ghcr.io/v2/homebrew/core/<formula>`, listed by a per-version index whose
annotations name the formula, its version and each platform's bottle digest.

A homebrew registry is a **registry** (`internal/registries`) of ecosystem
`homebrew`. It can only be a **mirror**, and only of `https://ghcr.io`: a
Homebrew tap is a git repository, which kurra does not host, and the bottle
identities kurra keeps are shared by every homebrew registry, so they all
read the same upstream. Both are enforced on create and update, and by a
database check.

**Status.** Registries can be created; they do not serve bottles yet. The
request path, the bottle map and the advisory feed are still being built,
which is why the controls below are not covered yet.

## Addressing

Path-addressed: a registry is served under `/homebrew/{slug}/`. brew is
pointed at it with environment variables, and brew rewrites bottle URLs from
`https://ghcr.io/v2/...` to `{domain}/v2/...`:

```sh
export HOMEBREW_ARTIFACT_DOMAIN=https://kurra.example.com/homebrew/corp
export HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1   # required: without it brew sends the token to ghcr.io
export HOMEBREW_DOCKER_REGISTRY_TOKEN=kurra_xxxxxxxx
```

The slug `api` is reserved: `/homebrew/api/` is the deployment's formula
metadata route.

## Permissions

`homebrew:pull`, held by the system roles that hold the other pull
permissions. There is no `homebrew:publish` or `homebrew:delete`: nothing is
published to a homebrew registry. Cached bottles go with the registry when it
is purged.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ✕ Gap |  | Not built yet: homebrew mirrors can be created but do not serve bottles. |
| Minimum release age | ✕ Gap |  | Not used. Homebrew's metadata points every up-to-date client at the latest version only, so holding a new version back would leave nothing to install. |
| Advisory blocking | ✕ Gap |  | Not built yet: homebrew mirrors can be created but do not serve bottles. |
| License policy | ✕ Gap |  | Not built yet: homebrew mirrors can be created but do not serve bottles. |
| Registry signature | — Not offered |  | homebrew/core publishes no registry signature. |
| Build attestation | ✕ Gap |  | Not checked by kurra. Each bottle has a GitHub build attestation, which brew verifies itself with HOMEBREW_VERIFY_ATTESTATIONS=1, including for bottles served through kurra. |
| Digest check | ✕ Gap |  | Not built yet: homebrew mirrors can be created but do not serve bottles. |

### Hosted registry

kurra has no hosted homebrew registries: homebrew registries can only be mirrors.

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
