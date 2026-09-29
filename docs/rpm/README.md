# rpm

A pull-through cache for the yum/dnf repository format ([`createrepo`'s
`repodata/` convention](https://linux.die.net/man/8/createrepo)): the
protocol Fedora, EPEL, CentOS/RHEL, and vendor yum repos all speak
identically, just from different hosts. `internal/registry/rpm` +
`internal/api/rpm.go` implement it.

Like apt and unlike npm/PyPI/Maven/NuGet/Cargo/Go modules, yum/dnf has no
single canonical upstream: EPEL, Fedora, a vendor repo are all equally
valid. So a *tenant* configures each upstream explicitly
(`internal/rpmupstream`, `POST .../rpm-upstreams`), dispatched by a **URL
path segment** on kurra's one shared listener
(`GET /rpm/{upstream_slug}/...`): a real `dnf` `baseurl` accepts an
arbitrary path prefix, so no per-upstream hostname is needed. One
ordinary wildcard route on the existing gin engine, the slug resolved
and parsed like any other path segment: the same mechanism as apt
(`docs/apt/README.md`).

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `repodata/repomd.xml` and `repodata/repomd.xml.asc` are live-proxied
  through `cache.Gateway.FetchMetadataLive`: the same never-durably-cached
  mechanism apt's `InRelease` and Maven's `maven-metadata.xml` use. This
  is the trust root a real client verifies (repomd.xml's detached GPG
  signature, and every other `repodata/` file against the checksums it
  names): kurra passes the bytes through exactly as upstream sent them and
  is not a party to that verification: no signing, no re-signing, no
  verification.
- Every other `repodata/` file (createrepo's checksum-named
  `{sha256}-primary.xml.gz`, `-filelists`, `-other`, sqlite/comps/
  updateinfo variants) and every `.rpm` under the repo are cache-through,
  immutable once published. The checksum-in-filename convention is what
  makes the index files safe to cache from day one, same as apt's
  `by-hash`.
- `.rpm` filenames are parsed lexically for `Name`/`Version` on the
  catalog side: `name-version-release.arch.rpm`, split **from the right**
  (arch after the last `.`, then Release after the last `-`, then Version
  after the next `-`). RPM packaging policy forbids `-` in Version and
  Release, so `Name` is the only field that may contain one and the split
  is unambiguous. Anything that doesn't parse (e.g. a non-`.rpm` file) is
  still proxied, just without a parsed `Name`/`Version`.
- Multiple simultaneous tenant-configured upstreams via
  `internal/rpmupstream`: admin CRUD
  (`POST`/`GET`/`DELETE /api/v1/tenants/{tenantID}/rpm-upstreams`), a
  per-tenant count quota (`tenant.MaxUpstreams`, counted independently of
  OCI/apt/Composer), and validation on `upstream_base` (absolute http(s)
  URL, no embedded credentials, SSRF-checked host).
- Each upstream has a `kind`: `"mirror"` (the default; kurra proxies
  `upstream_base`) or `"published"` (kurra is the origin; see below).
- Outbound credential support, one per upstream row
  (`internal/credential`, `ecosystem:"rpm"` + `upstream_id`), same shape
  apt/docker/helm use.
- HTTP Basic inbound auth (password = token) on the pull-through route,
  the `baseurl=https://user:pass@host/...` convention.
- Every new tenant is seeded a default `epel` upstream (slug `epel`,
  EPEL 9 x86_64:
  `https://download.fedoraproject.org/pub/epel/9/Everything/x86_64`),
  so a fresh tenant can pull without a manual admin-API call.

## Self-hosted publish (enterprise-only)

A tenant can also use kurra as the *origin* for its own RPMs: an
**enterprise-only capability** (`api.Deps.RPMPublish`, implemented in
`enterprise/rpmpublish` + `enterprise/rpmpackage`), gated by
`entitlement.FeaturePrivateRegistry`. `api.RPMPublishExtension` is the
extension-point seam this plugs into.

- A `kind:"published"` upstream skips the mirror path entirely:
  `rpmHandler` dispatches every request for it to `ServePath`, which owns
  writing every response (including 404s). `upstream_base` is still
  required at creation but never read for this kind.
- Real yum/dnf has no client push protocol (a repo is just `createrepo`
  output), so the write side is an admin upload, not an ecosystem route:
  `POST /api/v1/tenants/{tenant}/rpm-upstreams/{upstream_id}/packages`,
  multipart field `rpm`, permission `rpm_packages:write` (`admin` and
  `member`). See [api.md](api.md).
- The `.rpm` header is parsed at upload with
  `github.com/cavaliergopher/rpm` (name, epoch, version, release, arch,
  summary, description, license, build time, installed size, provides,
  requires). Nothing but the file itself is taken from the request.
  `rpmlib(...)` pseudo-requires are filtered out.
- `repodata/repomd.xml`, `primary.xml.gz`, `filelists.xml.gz` and
  `other.xml.gz` are hand-generated from `rpm_packages` rows on every
  read: never a stored blob, same posture as npm's packument and
  Composer's `p2` document. The `.rpm` bytes are stored once, under the
  `rpm-published` ecosystem.
- **Always unsigned.** kurra cannot GPG-sign `repomd.xml` on a tenant's
  behalf without holding their private key, the same non-goal as apt. A
  client pointing at a published upstream needs `repo_gpgcheck=0`.
  `gpgcheck=1` can still work: the per-package signature lives in the
  RPM's own header, is never touched by upload or serve, and is passed
  through untouched, so a tenant who signed their own packages and
  imported their public key client-side gets package-level verification.
  (A real improvement over apt, where a `.deb` has no comparable
  per-file signature.)
- NEVRA (name, epoch, version, release, arch) is immutable once
  published: re-uploading the same one is a 409.

## Missing features / known gaps

- **Verified with real dnf5** (`fedora:latest`, 2026-09-29): `dnf
  makecache`/`download` against the EPEL mirror works (`gpgcheck=0` in the
  tests, no EPEL key imported), a second cold run is served from cache, and
  on a published upstream `dnf install -y kurra-test` works from
  kurra-generated unsigned repodata (`gpgcheck=0`, `repo_gpgcheck=0`);
  `rpm -q` sees it and the downloaded rpm is byte-identical to the upload.
  **Still unverified:** yum on non-Fedora distributions, and dnf with
  `gpgcheck=1` against a tenant-signed package.
- **Requires extraction is incomplete or unproven**: a plain
  `Requires: bash >= 4.0` was once observed missing from the parsed
  requires of a Fedora-built test package. The cause was not investigated
  (it may be the parsing library, the filtering, or the fixture), and the
  real-dnf install test's fixture has no explicit `Requires`, so this was
  not re-checked. Dependency
  resolution against a published repo may therefore under-report
  requirements.
- **Published `filelists.xml`/`other.xml` are near-empty** (no `<file>` or
  `<changelog>` entries). dnf only needs them for file-based dependency
  resolution and changelog display; a package that another package
  requires by file path won't resolve from this repo.
- **Published primary.xml has no `header-range`**, so tooling that
  range-fetches just the RPM header can't do so; a normal install is
  unaffected.
- **`GetPackage` ignores epoch** (a real repo's package path doesn't
  encode it). Uploads differing only in epoch share a filename and would
  collide at serve time, although the DB accepts both.
- **Published repos are unsigned** (see above): no `repomd.xml.asc`, so
  `GET .../repodata/repomd.xml.asc` on a published upstream is a 404.
- **Mirror `upstream_base` served through a redirecting host**
  (`download.fedoraproject.org` 302s to a mirror) works because the
  adapter's HTTP client follows redirects, but which mirror answers is
  not controlled by kurra.
- **Client-certificate upstreams are unsupported** (`sslclientcert`-style
  auth): only Basic/bearer/raw-header credentials.
- **Source RPMs** get no parsed `Name`/`Version` on the mirror path;
  they're still proxied.
- The "shared path-addressed upstream package" refactor (apt, Composer,
  RPM each have their own copy) is a named follow-up, not done.
- No repository index / directory listing beyond `repodata/` and package
  paths.
