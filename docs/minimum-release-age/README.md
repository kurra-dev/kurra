# Minimum release age

An organization or tenant can require that a package version has been published for a number of days before kurra will serve it. A
version that is too new stays in what package managers list, and a request for it is refused until it clears, with a message that
names the policy and the age it requires. This blunts the window in which a freshly published malicious or broken release can reach
a build.

It is an **Enterprise** feature (the `minimum_age` entitlement). In a build or organization without it the settings below have no
effect.

## Settings

Set under **Compliance → Policies** (organization level and tenant level), or through the organization and tenant settings API.

| Key                           | Value                                      | Meaning                                                                                              |
| ----------------------------- | ------------------------------------------ | ---------------------------------------------------------------------------------------------------- |
| `min_age_days`                | number of days, `0` or absent for none     | A version must have been published at least this long.                                               |
| `min_age_overrides`           | `{ "<ecosystem>": days }`                  | A longer minimum for one ecosystem. The effective value is the larger of this and `min_age_days`.    |
| `min_age_unknown_action`      | `block` (default) or `allow`               | What to do with a version whose publish time the upstream does not state.                            |
| `min_age_security_fix_bypass` | `off` (default) or `auto`                  | With `auto`, a version that an advisory names as its fix skips the age check. See below.             |

### How organization and tenant settings combine

The organization sets a **floor**; a tenant may match it or be stricter, never looser.

- Days: the larger of the organization's and the tenant's value wins. An ecosystem override only ever tightens the base.
- Unknown age: `block` on either side wins.
- Security-fix bypass: `off` on either side wins.

A tenant write that is looser than the organization's is rejected with a 422 that names the field. If the organization raises its
floor later, tenants below it are simply raised to it.

### The security-fix bypass

A fresh release is sometimes the one you need: the patch for a vulnerability you are exposed to. With `auto`, a version skips the
age check when an advisory names exactly that version as its fix, both on download and in listings. The advisory data is kurra's own
copy of [OSV](https://osv.dev), so the bypass covers **Cargo, Go, Maven, NuGet and PyPI** and nothing else: npm, Composer and
RubyGems versions are never waived, because kurra has no fixed-version data for them. It also needs OSV advisories to be synced on
the deployment, and it only waives the release named as the fix, not later ones. A lookup that fails leaves the age check in force.
The package detail screen shows a waived version as allowed, with the reason.

## What it does

- **Listings.** A too-new version is never removed from a listing, so a client that asks for it, or whose range selects it, reaches
  the refusal and reads why. Where the listing format can carry a note on a version, kurra adds one: npm's packument marks it
  `deprecated` and moves `latest` off it, and a PyPI index marks the file `yanked`. Both carry the refusal message, and npm, pnpm,
  pip and uv prefer an unmarked version when a range allows one. Every other ecosystem lists the version as the upstream does.
  NuGet, RubyGems, Composer, Go and Maven have no marker their resolvers read. Cargo has `yanked`, but it carries no message and
  would turn away a client that pins the version exactly without telling it why, so kurra does not use it.
- **Downloads.** A request for a too-new version, including one pinned in a lockfile or cached before the policy was set, is refused
  with `451` and a message like "Access is denied: lodash 4.17.22 is blocked by kurra's minimum release age policy: released 2 days
  ago; policy requires 7 days (available 2026-10-14)". The check runs on every download, cache hits included, so raising the
  minimum takes effect at once. How much of the message a client prints depends on the client; see the ecosystem pages.
- **Package detail.** The package detail screen shows when the version was published (for every organization, licensed or not) and,
  in the trust section, how the policy treats it.
- **Audit trail.** A refused pull is recorded as `artifact.age_blocked`, with the reason and, when known, the publish time and when
  the version becomes available. The same caller asking again for the same version within ten minutes is recorded once, so a build
  that retries does not fill the trail; every retry is still refused. Changes to the settings are audited like any other settings
  change.

## Where the publish time comes from

| Ecosystem | Source                                                    | Set by                        | Marked in the listing                                      |
| --------- | --------------------------------------------------------- | ----------------------------- | ---------------------------------------------------------- |
| npm       | `time` in the package document                            | the registry                  | `deprecated` on the version; `latest` moves off it         |
| PyPI      | `upload-time` of each file (PEP 700)                      | the registry                  | `yanked` on the file, in the JSON and HTML index           |
| Go        | `Time` of the module's `.info`                            | **the publisher** (commit time) | not marked; refused at download                          |
| NuGet     | `published` of the registration entry                     | the registry                  | not marked; refused at download                            |
| Composer  | the later of `time` and `published-time`                  | the registry, where it states one | not marked; refused at download                        |
| Cargo     | `pubtime` of the sparse-index line                        | the registry                  | not marked; refused at download                            |
| RubyGems  | `created_at` of the compact-index line                    | the registry                  | not marked; refused at download                            |
| Maven     | `Last-Modified` of the version's `.pom`                   | the repository                | not marked; refused at download                            |
| Terraform | `published_at` of the provider or module version document | the registry (the public Terraform Registry) | not marked; refused at download        |
| Helm      | `created` of the chart's entry in the repository index    | the repository's index tool   | not marked; refused at download                            |
| apt       | `Last-Modified` of the `.deb` in the pool                 | the repository                | not marked; refused at download                            |
| apk       | `t:` (build time) of the package in `APKINDEX`            | the package's builder         | not marked; refused at download                            |
| rpm       | `file` time of the package in `primary.xml` (its `build` time when there is no file time) | the repository | not marked; refused at download |

Not covered:

- **Docker and other OCI images, and Helm charts kept in an OCI registry.** The distribution API states no push time. The `created`
  field of an image config is written by whoever built the image, so it says nothing about when the registry received it, and a tag
  can be pushed again later. A registry's own API may state a push time (Docker Hub does), but that is not part of the protocol and
  differs from one registry to the next.

The package detail screen of a mirror in one of those ecosystems says the check does not apply. Hosted registries are not covered
either, since they hold your own code, and their package pages show nothing about it.

## Distribution repositories (apt, apk, rpm)

The minimum age applies to the package files of apt, apk and rpm mirrors like any other ecosystem, with three things to know before
setting one.

- **Security updates are new versions.** A distribution publishes its security fixes as new package versions, so a minimum age
  holds them back for as long as any other release. The base minimum applies to every covered ecosystem at once and an override
  can only lengthen it, so a minimum set for the language ecosystems holds distribution updates back the same time. The
  security-fix bypass does not cover them (see above). A package can be let through with a manual decision (allow, scoped to the
  minimum age).
- **The index still lists the newest version.** These repositories' signed indexes cannot be filtered, and the clients have no way
  to skip a version. `apt`, `apk` and `dnf` choose the newest candidate, ask for its file, and fail with the policy message when it
  is refused; they do not fall back to an older version. Pin the version you want, or wait until the newest clears.
- **The times differ in kind.** apt and rpm use the repository's own file times, so a mirror that copies files without their times
  makes everything look new, not old. apk uses the build time its builder wrote. Alpine's index lists only the current version of
  each package, so an older `.apk` has no time and falls to `min_age_unknown_action`.

## Unknown publish times

When an upstream states no time for a version, `min_age_unknown_action` decides. The default is `block`, so a version whose age
cannot be established does not slip through. A lookup that fails (the upstream is down) is treated the same way. Times already known
are stored, so an outage affects only versions kurra has not seen.

## Limitations

- **Go and Composer times can be backdated.** For Go, kurra can only use the time the module proxy reports, which is the tagged
  commit's timestamp. A publisher who backdates a commit can make a new version look old. A Composer repository that does not provide
  `published-time` (Packagist does) reports the VCS time, with the same weakness. The minimum age guards against fresh publishes by
  ordinary maintainers, not against a deliberately backdated one.
- **Helm times come from the repository's index tool.** `created` is written when a chart version is added and kept when the index
  is merged, so it states when the repository recorded the version. A repository that rebuilds its index from scratch gives every
  version the time of the rebuild, which makes old versions look new (and refused until they age), not the reverse. Whoever runs the
  repository controls the field.
- **Terraform times need the public registry's version document.** Only the public Terraform Registry states `published_at`; a
  registry that does not (OpenTofu's, a private one) gives an unknown age, which `min_age_unknown_action` then decides.
- **Maven times come from the repository.** On Maven Central `Last-Modified` is the deploy time. Another repository manager may
  stamp something else. SNAPSHOT versions are mutable, have no stable publish time, and are not covered.
- **Ranges can select a too-new version.** Outside npm and PyPI a listing does not mark a too-new version, so a range or an
  unpinned install can pick it and then fail at download with the policy message. Pin the version, or wait until it clears.
- **Lockfiles.** A lockfile that pins a version which is still too new fails at download (`npm ci`, `cargo build --locked`, and so
  on). That is the intended result.
- **Markers change with the clock.** A version loses its `deprecated` or `yanked` note as it ages in, even though the upstream did
  not change.
- **PyPI indexes without upload times** (a private index that does not implement PEP 700, or one that serves HTML only) give every
  file an unknown time. With the default unknown action every file is then marked yanked and refused at download.
