# Helm

Helm traffic reaches kurra two structurally different ways, both under
the `"helm"` ecosystem label. A **mirror** is a pull-through cache in front
of a real, OCI-based Helm chart registry — the same code as Docker/OCI
(`internal/registry/oci`, `internal/api/oci.go`), just labelled `"helm"`
instead of `"docker"`. A **virtual registry** — an enterprise-only
capability, see `api.HelmRegistryExtension` — has no upstream at all:
kurra is the origin for whatever a tenant pushes or uploads to it
(`enterprise/helmregistry`, `enterprise/helmchart`,
`enterprise/manifesttag`, `enterprise/helmvirtual`). A tenant can have
any number of both, each on its own hostname, dispatched by
`internal/api.NewHostRouter` purely on the request's `Host` header.

The two share one hostname-claim ledger (`registry_hostname_claims` — a
hostname can't belong to a mirror and a virtual registry at once) and one
quota (`Tenant.MaxUpstreams`, `hostnameQuotaOK`). Otherwise they're
independent: different Go packages, different DB tables, different
handlers, and a mirror can never become a virtual registry or vice versa.

**In this folder:**

- [flows.md](flows.md) — sequence diagrams for the auth handshake, a
  mirror pull, a virtual-registry OCI push, a virtual-registry classic
  upload, and registry deletion.
- [data-model.md](data-model.md) — the entity-relationship diagram behind
  both flows.
- [api.md](api.md) — the admin (JSON) API and the wire protocols
  (OCI distribution-spec subset, classic `index.yaml`) Helm clients speak.
- [auth.md](auth.md) — how a request authenticates and what RBAC gates it.

For the parts of this that are genuinely shared with Docker (not
Helm-specific), see `docs/docker/README.md` and
`tests/docker/README.md`/`tests/helm/README.md` — this folder documents
the Helm-specific shape and doesn't repeat that material.

## Virtual registries — why both protocols exist and stay in sync

A virtual registry serves both `helm push/pull oci://...` and classic
`helm repo add` + `index.yaml` on the *same* hostname, because real-world
Helm usage is split between the two and kurra doesn't want to force a
tenant to pick one. Each protocol has its own catalog — `internal/
manifesttag`'s tag→digest index for OCI, `enterprise/helmchart`'s
name/version catalog for classic — because they address content
differently (OCI repository+tag vs. chart name+version) and a chart's OCI
repository path doesn't have to equal its declared name. A background,
best-effort sync (`enterprise/helmvirtual/sync.go`) populates
each catalog from the other's writes, so a chart pushed via one protocol
is pullable/discoverable via the other within the same request that
pushed it — see [flows.md](flows.md) for exactly how.

## Current features

- **Mirror**: pull-through caching of a real OCI-based Helm registry —
  digest-addressed manifest and blob GET are cached, tag-addressed
  manifest GET and `tags/list` are live-proxied, monolithic blob push is
  supported (digest-addressed manifest push only). Real distribution-spec
  `WWW-Authenticate: Bearer` challenge/token flow, verified live against
  `helm registry login`/`logout` and `helm pull`.
- **Virtual registry**: `helm push`/`pull oci://...` with a real
  tag→digest index (tag-addressed push/repoint, unlike a mirror); classic
  `index.yaml` generation (cached 10s) and chart download; a multipart
  chart-upload endpoint on the admin API (no client-native protocol exists
  for pushing to a plain classic repo); cross-catalog sync in both
  directions; presigned blob GET/PUT straight to a tenant's own bucket
  where configured, same as the mirror path.
- **Lifecycle**: deleting a registry synchronously garbage-collects every
  blob/manifest it referenced before dropping its rows; a tag repoint or a
  classic chart-version overwrite garbage-collects the superseded blob
  in the background, orphan-checked against every other live reference
  first (`enterprise/helmvirtual/gc.go`).
- **Shared with Docker/OCI**: hostname-based dispatch on one listener,
  tenant ownership enforced on every hostname-routed request
  (`requireHostTenant` — a token only works against its own tenant's
  mirror/registry, not any hostname it resolves to), tenant-owned-bucket
  presigning, per-upstream and per-tenant rate limiting, RBAC-gated push
  (`RoleMember`+).

## Missing features / known gaps

- **No SLSA/in-toto build provenance ingestion, on either surface.** A
  **mirror**'s push path shares Docker's exact restriction — see
  `docs/docker/README.md`'s own SLSA note; a real `.att` fallback-tag
  attestation push 400s the same way there. A **virtual registry**
  already lifts the tag-addressed-push restriction generally (it has its
  own tag→digest index to update — see "OCI push against a mirror" below)
  and so isn't blocked by that *same* restriction — but nothing today
  actually recognizes or verifies a `.att`-tagged (or Referrers-API
  `subject`-linked) manifest as an attestation on either surface; a chart
  pushed alongside one just lands as an ordinary extra tag/manifest,
  unexamined. Not built, not the same architectural dead-end the mirror
  path is.
- A mirror can only front an **OCI-based** Helm registry — there's no way
  to mirror a classic `index.yaml` repo (a legacy ChartMuseum instance, a
  GitHub-Pages-hosted repo). A tenant wanting that content cached has to
  stand up a virtual registry and push/upload into it themselves; nothing
  proxies a third-party classic repo live.
- ~~kurra's own outbound fetch to a mirror's real upstream is always
  anonymous~~ — fixed: `registry/oci.Adapter.fetch` (shared with Docker,
  see `docs/docker/auth.md`) now runs the real distribution-spec
  challenge-response flow, attaching a tenant's `internal/credential`
  entry at the challenge's token endpoint when one is configured for the
  mirror. Unit-tested; not yet separately live-verified against a real
  private Helm OCI registry (only against Docker Hub directly), but it's
  the exact same adapter code path.
- OCI push against a **mirror** is monolithic-only and digest-addressed-
  manifest-only (`ociManifestPutHandler`'s scope boundary) — no chunked
  upload, no tag-addressed push. A virtual registry lifts the
  tag-addressed restriction (it has its own tag index to update) but is
  still monolithic-only.
- GC is bounded to what a single push/upload/delete operation just
  orphaned, not a general mark-and-sweep across a registry's full
  history — a blob orphaned by some means other than those three
  operations (none exists today) would still leak.
- `GET /index.yaml` has no ETag/conditional-request support; every `helm
  repo update` pays a full cache-hit-or-regenerate round trip, and the
  10s cache means a just-pushed chart can take up to that long to appear.
- No per-repository RBAC on either protocol — push/upload is gated by
  tenant-token role only (`RoleMember`+), not by which repository or
  chart name the token is allowed to touch.
- The virtual-registry monolithic push's 307-redirect-to-tenant-bucket
  path for non-`GET` methods hasn't been verified against a real client's
  HTTP stack replaying the request body across the redirect — same
  caveat noted for OCI push generally (see `docs/docker/README.md`).
