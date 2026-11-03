# Helm

Helm registries for charts: what `helm push`, `helm pull oci://`, `helm repo
add`, `helm repo update` and `helm install` speak. A tenant has any number of
Helm registries, each either **hosted** (kurra is the origin of the charts
pushed or uploaded to it) or a **mirror** (a pull-through cache in front of an
OCI-based chart registry, or of a classic `index.yaml` chart repository). A
registry is never both.

A hosted registry has two views of one set of charts:

- **OCI**, on a hostname of its own, `<slug>.<registry base domain>`: `helm
registry login`, `helm push` and `helm pull oci://` address `/v2/` at the root
  of a host and accept no path prefix, exactly as Docker clients do. The
  registry hostname listener (`internal/registries/hostlistener`) resolves the
  request's `Host` to the registry row and hands it to `api.NewOCIHostHandler`,
  which dispatches by the registry's kind. The charts are OCI artifacts in the
  hosted OCI engine (`internal/ociregistry`), with the Helm config media type.
- **Classic**, at `/helm/<slug>/` on the API host: `helm repo add <name>
https://<kurra host>/helm/<slug> --username x --password <token>`, the
  `index.yaml` repository index, chart downloads and a ChartMuseum-style upload.
  The index is built from the registry's live OCI tags, and every request checks
  a fingerprint of them that the database computes (a count and a hash sum per
  table, with no join), so a chart pushed with `helm push` is in `helm repo
  update` at once, and one uploaded to the classic repository is in `helm pull
  oci://`. The built index is kept in memory until the fingerprint changes, so
  an unchanged registry's index costs that one statement; concurrent requests
  for a changed one share one rebuild, and its `generated` time is when it was
  rebuilt. Kept indexes are bounded to 32 MiB per process, least recently used
  out first, and one over 8 MiB is built for each request and not kept.

A registry created with `"settings": {"oci": true}` has both. A registry created
without it has no hostname and no OCI view: it is a path-addressed classic chart
repository (it needs no registry base domain), served at the same
`/helm/<slug>/` URL, with the charts stored the same way.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Running it

Hostname-addressed registries need `KURRA_REGISTRY_BASE_DOMAIN` and
`KURRA_REGISTRY_LISTEN_ADDR` set, a wildcard DNS name and certificate
(`*.<base domain>`) and are otherwise set up as described in
[docs/docker](../docker/README.md#running-the-listener).

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`):

```json
{
  "ecosystem": "helm",
  "kind": "hosted",
  "slug": "acme",
  "settings": { "oci": true }
}
```

New hosted registries are in **strict mode**: a chart is accepted only if a
reservation of the registry covers its name (see [Namespace and
trust](#namespace-and-trust)). Reserve a prefix of the chart names the registry
will hold, or turn strict mode off, before publishing:

```sh
curl -X POST -H "Authorization: Bearer $KURRA_ADMIN_TOKEN" -d '{"pattern":"acme-"}' \
  https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/reservations
```

Then publish and consume, with OCI:

```sh
echo "$KURRA_TOKEN" | helm registry login acme.registry.example.com -u kurra --password-stdin
helm package ./acme-web                       # acme-web-1.0.0.tgz
helm push acme-web-1.0.0.tgz oci://acme.registry.example.com/charts
helm pull oci://acme.registry.example.com/charts/acme-web --version 1.0.0
```

and with the classic repository:

```sh
helm repo add acme https://kurra.example.com/helm/acme --username kurra --password "$KURRA_TOKEN"
helm repo update
helm install web acme/acme-web
# Upload without OCI: a multipart form, `helm cm-push` and curl both do it.
curl -u kurra:$KURRA_TOKEN -F chart=@acme-web-1.0.0.tgz -F prov=@acme-web-1.0.0.tgz.prov \
  https://kurra.example.com/helm/acme/api/charts
```

`helm registry login` takes the host only, never a path. The classic repository
URL is the one place a path appears.

## Current features

- **Hosted OCI registry**: `helm push`, `helm pull oci://` and `helm show`
  against the registry hostname, over the same engine, wire handler and
  conformance as hosted Docker registries: monolithic, chunked and mounted
  uploads, tags with pagination, ranged blob reads, `DELETE`. Bytes live in the
  tenant's bucket under the registry's key prefix.
- **Classic chart repository** at `/helm/<slug>/`: `index.yaml`, chart download
  at `charts/<name>/<name>-<version>.tgz` (the index entries carry that URL
  relative to the repository) and the provenance file next to it at
  `charts/<name>/<name>-<version>.tgz.prov`, which `helm pull --verify` and `helm
install --verify` fetch. The file is named `<name>-<version>.tgz` because Helm
  saves a downloaded chart under the file name of its URL, and the chart name
  in the directory above it keeps a hyphenated name from being ambiguous. The
  index digest is the sha256 of the chart archive.
  Charts are streamed, never redirected, so a client that re-sends its
  credentials across a same-host redirect never meets one.
  A `Chart.yaml` dependency may name the repository by this URL or by the alias
  of a `helm repo add` (`@alias`); `helm dependency update` takes the
  credentials from the matching `helm repo add`. A client without the
  permission gets `403` with `helm:pull` named, on the repository and on the
  registry hostname alike.
- **Upload without OCI**: `POST /helm/<slug>/api/charts` (the ChartMuseum
  API, `chart` and optional `prov` form files, `201 {"saved": true}`) and the
  admin API's `POST .../registries/{id}/helm-charts`, which answers with the
  repository the chart landed in. `DELETE /helm/<slug>/api/charts/<name>/<version>`
  is the ChartMuseum removal.
- **Helm's rules**, enforced on every manifest the registry accepts, whether it
  arrives by `helm push`, the classic upload or the admin API:
  - The chart name is the last component of its repository (`oci://host/team/web`
    holds the chart `web`), the version is a semantic version, and the tag is the
    version with a plus sign written as an underscore (`1.2.3+build.7` is tagged
    `1.2.3_build.7`), as Helm pushes it.
  - The chart archive's `Chart.yaml` must agree with the chart config the
    manifest declares, and the manifest must have the Helm config media type and
    one chart layer, plus at most one provenance layer. Anything that is not a
    Helm chart is refused (`MANIFEST_INVALID`), except a manifest with a
    `subject`, which is an artifact attached to another, such as a signature. A
    manifest with a `subject` is accepted only as that: an OCI image manifest
    pushed by digest, whose subject is a manifest already in the repository, and
    which uses none of the Helm media types (config, chart or provenance layer,
    or artifact type). A chart is never a referrer, so a chart manifest with a
    `subject` is refused, and provenance travels in the chart's own manifest, not
    as a referrer.
  - A chart manifest pushed by digest is served by digest only once its version
    has been tagged, which is when the version is published. `oras tag` of a chart that was only pushed by digest
    therefore answers 404.
  - **A published version is immutable.** Pushing the same chart again is
    accepted (`helm package` of unchanged files gives a new manifest every time,
    because Helm records a creation time in it, so the manifest digest is not the
    identity; the chart layer's digest is). A version that exists with other
    content is refused with `409 DENIED`, in every repository of the registry.
    Build metadata is not a different version (`1.0.0+a` and `1.0.0+b` are one).
  - **A chart name lives in one repository of its registry**, fixed by its
    first push. Pushing `mychart` to `team-a/mychart` and then to
    `team-b/mychart` is refused. The classic upload puts a known name where it
    lives and a new name in the repository of its own name.
  - **Provenance can be added but not dropped.** A push that adds a `.prov` to a
    published version is accepted; one that has none while the live version has
    one is refused with `provenance exists for <name> <version>`.
  - **A provenance file must hold up.** A `.prov` is checked against the
    OpenPGP keys registered on the registry (see
    [Namespace and trust](#namespace-and-trust)); one that does not verify, or
    does not state the chart's digest, refuses the push.
  - The classic upload and the admin upload refuse chart names that are not
    valid OCI repository names (Helm itself allows `MyChart`; `helm push` cannot
    push it) with a `422` that names the rule.
  - A version is published when its **tag** is. A push that stops after the
    manifest by digest claims nothing and never shows in the index.
- **Removal and restore** with Helm's own semantics, below. **Namespace
  controls**: strict mode and reservations, below.

## Removing and restoring

Helm has no protocol yank or deprecate. Removal is the only way a version
leaves a registry, and it is a soft delete:

- `DELETE /v2/<repo>/manifests/<tag or digest>` (what `oras manifest delete`
  and `crane delete` send), `DELETE /helm/<slug>/api/charts/<name>/<version>` and
  the admin API's `POST /registries/{id}/helm-charts/remove` all remove the
  **chart version**: every manifest it was pushed as (a push with and without
  provenance makes two). A removed version answers `404` at once on
  `index.yaml`, on the chart and provenance downloads and on every `helm pull
oci://`, by tag and by digest. Unlike a Docker registry, deleting a tag
  removes the version, because there is nothing else to unlist it with. All
  three need `helm:delete`, which `helm:publish` does not imply.
- A removal writes a **version tombstone** on the chart name and the canonical
  version. The version cannot be published again, under any repository, until an
  administrator **restores** it
  (`POST /registries/{id}/helm-charts/restore`): that brings every manifest back
  within the registry's `retention_days` and clears the tombstone; after that
  period, or after a purge, a restore is a `409`. The version is compared
  without its build metadata, so removing `1.0.0+build.1` also refuses `1.0.0`
  and `1.0.0+build.2`, and a restore may name any of those spellings.
- **Purge** (`POST .../helm-charts/purge`, `registries:hard_delete`) deletes the
  removed version's manifests for good and turns its tombstone permanent: it can
  never be restored or published again. The registry's garbage collection does
  the same to a removal whose retention period has ended, and deletes the blobs
  nothing refers to once their grace period has passed (the registry settings
  `gc_grace_hours` and `untagged_retention_days` apply as for Docker).
- **The package browser lists live versions only.** A published chart version is
  filed in the catalog as `helm` (hosted) under its chart name, so the console
  finds it with every other package and package detail shows its provenance
  verdict. A removal drops the row and a restore brings it back; charts
  published before this was added are listed once they are pushed again. The
  detail's version list, chart contents and chart metadata are read from the
  registry itself (`/oci-images/*` with the `helm-published` id), so they are
  always the live state. No SBOM is generated for a hosted chart.
- **Clients keep what they downloaded.** Helm 4 caches downloaded charts and
  serves them with no request after the registry answers 404, and any client
  that already pulled a chart has its copy. A removal does not reach them.

## Namespace and trust

- **Strict mode** (default on for a hosted registry) accepts a chart only if a
  reservation of the registry covers its name; the refusal is `403 DENIED` in the
  registry protocol's error shape. It applies to every write that names a chart:
  the first request of a push (so `helm push` is refused before any blob is
  sent, also with a digest or a mount), a manifest push, the ChartMuseum upload
  and the admin upload. Reads and removals are never held to it, and a
  reservation lifted in the middle of a push refuses the next request. A
  reservation is a literal prefix of the **chart name**, the last component of
  the repository, whatever the repository path is, with no boundary and compared
  in lowercase: `acme` covers `acme`, `acme-web` and `acmeweb`, and `charts/acme-web`
  as much as `acme-web`; a trailing `*` means the same. A prefix that is not a
  chart name (spaces, a slash, a leading hyphen, a bare `*`) is a 422. A name the
  protocol rejects stays that error. Reservations are unique across the
  organization's hosted registries: a prefix that covers, or is covered by,
  another registry's is a 409, and so is one that covers a chart another
  registry holds (live or removed; a chart whose versions are all purged holds
  nothing).
- **What the clients print.** Helm 4 prints the registry's message:

  ```
  Error: failed to perform "Push" on destination: POST "https://acme.registry.example.com/v2/charts/other-web/blobs/uploads/": response status code 403: denied: no reservation of this registry covers the chart "other-web", and the registry is in strict mode: a user with the registries:admin permission must reserve a prefix of the chart name on the registry, or turn strict mode off. Nothing was pushed.
  ```

  Helm 3 prints only the status
  (`Error: unexpected status from POST request to https://.../v2/charts/other-web/blobs/uploads/: 403 Forbidden`),
  so the reason is in the audit log (`hosted.refused`) and in a `curl` of the same
  request. The ChartMuseum upload answers `403` with the same text in its JSON
  error.

- **Ever-hosted record**: every chart name published to a hosted registry is
  recorded for the tenant, by the chart's name and not its repository path. It
  is written once the manifest is stored (or the upload finished), not inside
  the push, because it is another store and a failed push must not leave a name
  behind; a blob upload or a refused manifest records nothing. Recording is
  retried three times and repeated by every later publish of the chart; if it
  still fails the publish stands and `ever_hosted.record_failed` is audited. A
  Helm chart is named by a repository-qualified reference (an `oci://` URL with
  the registry's own host, or a repository URL), so the record does not make
  mirrors refuse the name, for classic and OCI mirrors alike; only explicit
  reservations do, by prefix and cached copies included. An administrator
  releases a name with `DELETE .../ever-hosted?ecosystem=helm&name=<chart>`: it
  is a 409 while any version of the chart is live or removed and not purged,
  unless `confirm=true`, and it is audited (`ever_hosted.release`).
- **Warnings only.** Reserving a prefix answers `201` with a `public_prefix`
  warning (audited as `guardrail.public_prefix`) because the tenant's Helm mirrors
  refuse every chart the prefix covers from then on. kurra does not ask a
  mirror's upstream whether a name exists: a chart reference carries its
  repository, so a hosted `nginx` and a public `nginx` are different charts and
  nothing is refused for shadowing a public name. The exact-name override flag
  therefore does not apply and is a 422.
- **Permissions.** The reservation and ever-hosted routes need
  `registries:admin`.
- **Provenance** (`.prov`) is stored and served as pushed, and checked when the
  chart is published, by `helm push` or an upload alike. The file is a
  clear-signed statement of the chart's SHA-256 (as `helm package --sign` writes
  it). It is checked against the OpenPGP public keys registered on the registry
  (`POST .../registries/{id}/signing-keys`; kurra never signs), and the digest
  it states for `<name>-<version>.tgz` must be the chart's own. The registry's
  `signature_policy` setting decides what follows:
  - `verify` (the default): a file that does not verify (a bad signature, a key
    that is not registered, no digest for the chart, or one that does not match)
    refuses the push, `422` on an upload and `400 MANIFEST_INVALID` on a push,
    with the reason. A chart with no provenance file is accepted and listed as
    `unsigned`. A registry with no key accepts a provenance file and lists the
    chart as `unverifiable`.
  - `require`: a chart without a provenance file that verified is refused too,
    and so is every chart while the registry has no key.

  The chart list (`GET .../registries/{id}/helm-charts`) returns `provenance` for
  each version: `state` (`verified`, `unsigned`, `unverifiable`, or
  `not_recorded` for a chart published before the check was kept), the
  fingerprint of the key that vouched for it, the reason, and when it was
  checked. `helm pull --verify` and `helm install --verify` still verify the file
  client-side against the keyring they are given.

- **Cosign signatures** of an OCI chart are stored like any manifest and not
  checked at push. A signature is pushed as a separate manifest after the chart,
  so a push cannot judge the chart by it, and which identity to trust is the
  consumer's decision: verify with `cosign verify` when pulling. A signature
  attaches to a manifest already in the repository, as `cosign sign`, `notation`
  and `oras attach` push it.
- **Blobs are not hidden with their manifests.** Removing a version hides the
  blobs only it names. A blob GET is by digest and does not consult manifests, so
  while an unpublished manifest of the repository (one pushed by digest and never
  tagged) still names a removed version's chart archive, that archive stays
  readable by its digest. Delete such a manifest by digest to release it.

## Mirrors

A Helm mirror is a pull-through cache of a third party's chart registry, in one
of two shapes, chosen when it is created. Each mirror has its own upstream URL
(`upstream_url`) and may reference an upstream credential
(`upstream_credential_id`); a credential that is named but cannot be resolved
fails the request (`502`) instead of fetching anonymously. Mirrors never share
cache entries, and what a mirror caches lives under its own storage prefix, so
removing the registry removes the cache. Reads need `helm:pull`, and a mirror
accepts no writes. Kurra creates no Helm mirror by default; there is no single
public upstream. Only pull-through reads ever reach the upstream.

### OCI mirror (`"settings": {"oci": true}`)

The same code as Docker mirrors (`internal/registry/oci`, `internal/api/oci.go`),
labelled `helm`, addressed by hostname and served through the same dispatch as
every OCI registry: `helm registry login <slug>.<base domain>` and `helm pull
oci://<slug>.<base domain>/<repo>/<chart>`. `upstream_url` is the upstream
registry's host (`https://ghcr.io`). Digest-addressed manifest and blob GETs are
cached, tag-addressed manifest GETs, `tags/list` and referrers are live-proxied
and served stale, with the usual warning headers, when the upstream is down. A
push is `405 UNSUPPORTED`.

### Classic mirror (a mirror without `oci`)

A path-addressed mirror of an `index.yaml` chart repository (a ChartMuseum
instance, GitHub Pages), at `/helm/<slug>/`:

```sh
helm repo add upstream https://kurra.example.com/helm/<slug> --username kurra --password "$KURRA_TOKEN"
helm repo update
helm install web upstream/web
```

`upstream_url` is the repository's base URL, path included
(`https://charts.example.com/stable`), the URL that `helm repo add` would take.

- **The index is rewritten.** `GET /helm/<slug>/index.yaml` serves the upstream's
  index with the first URL of every entry resolved against the repository (as
  Helm does) and replaced by this registry's own route,
  `charts/<name>/<name>-<version>.tgz`, relative to the repository. Everything
  else in an entry (description, keywords, maintainers, annotations) and in the
  document is passed through. An entry that cannot be served is left out: an
  invalid chart name or version, no URL, a URL that is not http or https or that
  carries a user name, or a name that differs from the one it is listed under. A
  document that is not a YAML mapping, or that uses anchors or aliases, is a
  `502`; the upstream's body is never relayed.
- **The rewrite is done once per upstream document.** The result is kept, keyed
  by the registry and the digest of the upstream's document, in a cache bounded
  by bytes (128 MiB per process), and parsing is limited to two at a time, so
  `helm repo update` from many clients costs one parse per change of the
  upstream's index. A parse of an index of 15,000 entries (9.5 MB) takes about a
  second and allocates about 80 times its size; the largest index kurra reads is
  24 MiB. Each replica computes its own copy.
- **A chart is fetched from the URL the index lists**, never from a URL the
  client names. The first request for a chart reads the index (served from the
  last good copy if the upstream is down), finds the entry, downloads the
  archive and stores it under the registry's prefix; every later request is
  answered from storage without asking the upstream for anything, the index
  included. `.prov` files are fetched from `<chart url>.prov`, cached, and passed
  on as they are (a missing one is `404`); kurra does not verify them, `helm
pull --verify` does.
- **Integrity.** Helm never checks the `digest` of an index entry against the
  bytes it downloads, so kurra does: a chart whose sha256 differs from the
  entry's digest is refused (`502`) and nothing is cached. An entry with **no
  digest** is cached anyway, flagged: kurra logs a warning once when the chart
  is first cached, records `digest_verified: false` in the chart's record in
  the registry's storage (`helm-entries/<name>/<version>.json`) and reports it in
  the chart's artifact detail (see below); the served index
  entry carries no digest, because kurra does not invent one.
- **Hosts and credentials.** The upstream credential is sent only to a URL with
  the repository's own scheme, host **and port**, and a redirect to any other
  origin, the same host on another port included, is followed without it. Chart
  URLs on another host (GitHub release assets, a CDN) are fetched only if the
  host is listed in the mirror's `chart_hosts` setting (`["github.com"]`,
  `host:port` allowed); a chart on any other host is `403` with a message that
  names the setting. Dials are checked against the private-network rules and the
  organization's allowlist as for every upstream.
- **Pruned versions.** Upstreams drop old versions from their indexes (Bitnami
  removed most of its history), which breaks a `Chart.lock` that pins one. A
  version kurra has cached keeps being served by its chart route either way. The
  setting `merge_pruned_versions` (default **off**) decides whether the mirror's
  _index_ still lists it: off, the index lists exactly what the upstream lists;
  on, it also lists every version cached for this mirror that the upstream no
  longer lists, from the entry kept when it was cached, so a pinned dependency
  still resolves through `helm dependency update`. A version that was never
  cached never appears. On also re-serves versions an upstream withdrew on
  purpose; turning it on or off, and changing `chart_hosts`, is audited
  (`registry.merge_pruned_versions`, `registry.chart_hosts`). With it on, a
  newly cached version makes the next index request render again.
- **Minimum release age.** The publish time is the `created` field of the
  chart's index entry, which whoever runs the index tool writes (a rebuilt index
  restamps it). With a minimum age set, a chart version is therefore also held
  for the age after this registry first saw it (organization setting
  `min_age_first_seen`, `enforce` by default; `off` only records the times).
  The first lookup reads the whole index, so every version it lists is first
  seen at that moment. A chart cached before the policy was enabled counts from
  when it was cached. OCI charts have no publish time. See
  [Minimum release age](../minimum-release-age/README.md#publish-times-a-publisher-states).
- **Outage.** The index is served stale (`200`, `Warning: 110`, `Age`,
  `X-Kurra-Stale: true`) when the upstream is down, times out or answers 5xx or
  429, up to 24 hours after it last answered; cached charts are served
  regardless. With no copy the error is `502`, or the upstream's `429`/`503` with
  `Retry-After` while it is throttling. An upstream `401` or `403` is `502`, so a
  client does not take it for a bad kurra token.
- **Reservations.** A reserved chart-name prefix of the organization's hosted
  registries (`acme-`) removes the matching charts from the index and answers
  `403` on their chart and provenance routes, cached copies included, in the OCI
  mirror on every route and path (the chart name is the last segment of the
  repository path: `bitnamicharts/acme-db` is covered). References to a chart are
  repository-qualified (`helm install <repo>/<chart>`, a dependency's
  `repository:` URL), so the record of names once published to a hosted registry
  does not make a mirror refuse them: only explicit reservations do. A denied
  classic chart is therefore _not found_ to `helm install`, and a direct download
  of it is `403`; `helm pull oci://` reports the `403`.
- **Provenance of an OCI chart.** A chart pushed with its `.prov` file (packaged
  with `helm package --sign`) carries it as a provenance layer. A mirror checks
  that layer, once the chart's manifest is fetched by digest or resolved from a
  tag, against the OpenPGP keys registered on the mirror and the digest of the
  chart layer, and keeps the result as the chart's registry signature, which the
  signature policy judges as it does a classic repository's. A chart with no
  provenance layer is `unsigned`; one whose layer is signed by a key not
  registered on the mirror, or when none is registered, is `unverifiable`; one
  whose file does not hold up is `invalid`. A chart can also be signed with a
  cosign key, as an image is: that signature is checked against the cosign keys
  registered on the mirror (`key_type` `cosign`, see the Docker registry's
  [mirror signatures](../docker/README.md#mirror-registries)), and the chart's
  registry signature is the better of the forms. A Notation signature attached
  to the chart is checked against the Notation certificates registered on the
  mirror (`key_type` `notation`), as for an image. A key of a type the chart
  is not signed with does not count against it: a mirror with only OpenPGP keys
  reads an unsigned chart as `unsigned`. The chart's keyless cosign signature is
  a second record, judged under the build attestation policy.
- **Where the flag shows:** the artifact detail of a cached chart
  (`GET .../artifacts/lookup`, ecosystem `helm`, the chart's `.tgz` path) carries
  an `integrity` object, `digest_verified` with the digest when the bytes were
  checked and a `warning` when they were cached without a check. The console and
  the artifact lists do not show it.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how bytes
reach clients. The default is `proxy`: kurra streams everything. See
[Delivery mode](../delivery-mode.md) for the setting, inheritance from the tenant
and the `delivery` object in registry responses.

**OCI registries** (hosted or mirror, addressed by hostname) can redirect:

- **Redirected:** with `redirect`, a `GET` of `/v2/{repo}/blobs/{digest}` for a
  blob of at least `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or published
  (hosted) is a `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** manifests and tags, `tags/list`,
  referrers, every `HEAD`, small blobs, and everything when the store cannot
  presign. A mirror miss that is tailed (a large blob fetched by its digest,
  read as it arrives) streams too.
- The classic repository of the same registry (below) is never redirected.

**Classic chart repositories** (path-addressed, `/helm/<slug>/`) are proxy only,
hosted and mirror alike: `index.yaml`, charts and `.prov` files always stream
through kurra. Helm sends its credentials again to a redirect target on the same
host and another port, and does not check a chart's digest, so a redirect would
leak the credential to storage and leave the chart unchecked. Setting
`delivery_mode` to `redirect` on such a registry is refused with `422`
`validation_error` on the field `settings.delivery_mode`.

Clients of a redirecting OCI registry must reach the bucket's public endpoint
over https (see [Object storage](../storage.md)), and a corporate egress
allowlist must allow that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: an OCI client checks a blob against the digest in the manifest, and
manifests are still served by kurra. Redirected bytes are metered as
`bytes_redirected`, streamed bytes as `bytes_served`.

## Missing features / known gaps

- **No SLSA/in-toto build provenance ingestion.** A chart pushed alongside an
  attestation lands as an ordinary extra manifest, unexamined.
- **No per-repository RBAC.** Reading and pushing are tenant-wide permissions
  (`helm:pull`, `helm:publish`, `helm:delete`), not scoped to a repository or chart name.
- **The OCI view needs a registry base domain.** Without one only
  path-addressed (classic) registries can be created.
- The real-client matrix (`make test-clients-run E=helm`) runs Helm 4.3.0 and Helm 3.17.3
  through login, push, pull, show, repo add, update, search, pull and template.
  Everything else it checks (removal, restore, strict mode, immutability and
  provenance) runs with Helm 4; `helm install --verify` is not run, because
  verifying needs a signed chart and a keyring, which is the client's side.

## Control coverage

<!-- controlcoverage:begin -->

Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control             | Coverage                        | Needs             | Detail                                                                                                                                                                                                                                                                                                                                                                                       |
| ------------------- | ------------------------------- | ----------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Name reputation     | ● Covered                       |                   |                                                                                                                                                                                                                                                                                                                                                                                              |
| Minimum release age | ○ Partial, the rest not offered |                   | Classic chart repositories, by the created time in their index, which whoever runs the index tool writes, so a chart is also held for the age after this registry first saw it. OCI charts are images and have no publish time.                                                                                                                                                              |
| Advisory blocking   | ✕ Gap                           |                   | Not covered yet. A chart lists no installed packages: its risk is the images it deploys, which Kurra does not find or evaluate. An OCI chart's SBOM is generated but not matched against advisories.                                                                                                                                                                                         |
| License policy      | — Not offered                   |                   | A chart has no per-artifact license source.                                                                                                                                                                                                                                                                                                                                                  |
| Registry signature  | ● Covered                       | Keys you register | Package signature: the provenance (.prov) file of a chart, against keys registered on the mirror, whether it sits beside a classic repository's chart or is the provenance layer `helm push` uploads with an OCI chart. A chart with none is recorded as unsigned. A classic index.yaml is not signed. An OCI chart's keyless cosign signature is judged under the build attestation policy. |
| Build attestation   | ○ Partial, the rest not offered |                   | OCI charts only (keyless cosign signature). Classic chart repositories publish no attestation.                                                                                                                                                                                                                                                                                               |
| Digest check        | ○ Partial                       |                   | Classic repositories: the digest in index.yaml; a chart without one is cached and flagged. OCI charts: held by digest, not by tag.                                                                                                                                                                                                                                                           |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control            | Coverage                  | Needs             | Detail                                                                                                                                                                                                                                                                                                                                                                                          |
| ------------------ | ------------------------- | ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Registry signature | ○ Partial, the rest a gap | Keys you register | Package signature: a chart's provenance (.prov) file, against the OpenPGP keys registered on the registry and the chart's own digest, when the chart is published. The registry's signature_policy (verify or require) decides whether a chart whose file does not verify, or that has none, is refused. The cosign signature of an OCI chart is not checked: that is left to whoever pulls it. |
| Build attestation  | ✕ Gap                     |                   | A chart in an OCI registry can carry a cosign signature, which a push does not judge: that is left to whoever pulls it. A classic chart repository carries no attestation.                                                                                                                                                                                                                      |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.

<!-- controlcoverage:end -->
