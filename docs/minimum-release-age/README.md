# Minimum release age

An organization or tenant can require that a package version has been published for a number of days before kurra will serve it. A
version that is too new is kept out of what package managers list, so they pick an older one, and a direct request for it is
refused until it clears. This blunts the window in which a freshly published malicious or broken release can reach a build.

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

- **Listings.** Package listings kurra relays hide versions that are too new, and fix what depends on them (`latest` tags, version
  counts), so `npm install`, `pip`, `go get`, `cargo`, `bundle`, `composer`, `dotnet restore` and Maven resolve to the newest version
  that is old enough.
- **Downloads.** A request for a too-new version, including one pinned in a lockfile or cached before the policy was set, is refused
  with `451` and a message saying when it becomes available. The check runs on every download, cache hits included, so raising the
  minimum takes effect at once.
- **Package detail.** The package detail screen shows when the version was published (for every organization, licensed or not) and,
  in the trust section, how the policy treats it.
- **Audit trail.** A refused pull is recorded as `artifact.age_blocked`, with the reason and, when known, the publish time and when
  the version becomes available. The same caller asking again for the same version within ten minutes is recorded once, so a build
  that retries does not fill the trail; every retry is still refused. Changes to the settings are audited like any other settings
  change.

## Where the publish time comes from

| Ecosystem | Source                                                    | Set by                        | Listing filtered                                           |
| --------- | --------------------------------------------------------- | ----------------------------- | ---------------------------------------------------------- |
| npm       | `time` in the package document                            | the registry                  | package document (`versions`, `time`, `dist-tags`)         |
| PyPI      | `upload-time` of each file (PEP 700)                      | the registry                  | project index, JSON and HTML                               |
| Go        | `Time` of the module's `.info`                            | **the publisher** (commit time) | `@v/list`; a hidden `@latest` answers 404                  |
| NuGet     | `published` of the registration entry                     | the registry                  | registration index and pages, and the flat-container list  |
| Composer  | the later of `time` and `published-time`                  | the registry, where it states one | `p2` documents                                          |
| Cargo     | `pubtime` of the sparse-index line                        | the registry                  | sparse-index files                                         |
| RubyGems  | `created_at` of the compact-index line                    | the registry                  | `info/<gem>` files                                         |
| Maven     | `Last-Modified` of the version's `.pom`                   | the repository                | artifact-level `maven-metadata.xml`                        |

Not covered, because their registries give no publish time that can be trusted: **Docker and other OCI images, Helm, apt, rpm, apk
and Terraform**. The package detail screen of a mirror in one of those ecosystems says the check does not apply. Hosted registries
are not covered either, since they hold your own code, and their package pages show nothing about it.

## Unknown publish times

When an upstream states no time for a version, `min_age_unknown_action` decides. The default is `block`, so a version whose age
cannot be established does not slip through. A lookup that fails (the upstream is down) is treated the same way. Times already known
are stored, so an outage affects only versions kurra has not seen.

## Limitations

- **Go and Composer times can be backdated.** For Go, kurra can only use the time the module proxy reports, which is the tagged
  commit's timestamp. A publisher who backdates a commit can make a new version look old. A Composer repository that does not provide
  `published-time` (Packagist does) reports the VCS time, with the same weakness. The minimum age guards against fresh publishes by
  ordinary maintainers, not against a deliberately backdated one.
- **Maven times come from the repository.** On Maven Central `Last-Modified` is the deploy time. Another repository manager may
  stamp something else. SNAPSHOT versions are mutable, have no stable publish time, and are not covered. `maven-metadata.xml` lists
  are resolved for the newest 200 versions; older ones stay visible and the download check still applies.
- **A client's cache.** Bundler trusts a cached `info` file while the upstream's index still describes it, so a version a client
  already saw stays visible to it until the upstream changes that gem's entry. The download check still refuses it. Gems and
  packages already installed locally stay usable.
- **NuGet search** is not filtered, so `dotnet add package` can pick a version that then fails at download.
- **Lockfiles.** A lockfile that pins a version which is still too new fails at download (`npm ci`, `cargo build --locked`, and so
  on). That is the intended result.
- **Listings change with the clock.** A version appears as it ages in, even though the upstream did not change.
- **PyPI indexes without upload times** (a private index that does not implement PEP 700, or one that serves HTML only) give every
  file an unknown time. With the default unknown action the project then looks empty to an organization with a policy.
