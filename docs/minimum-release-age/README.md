# Minimum release age

kurra serves a package version only once it has been published for a number of days, 7 unless an organization or tenant sets another number. A
version that is too new stays in what package managers list, and a request for it is refused until it clears, with a message that
names the policy and the age it requires. This blunts the window in which a freshly published malicious or broken release can reach
a build.

It is on in every edition: with nothing set, a version must be **7 days** old. Set `min_age_days` to `0` to turn it off.

## Settings

Set under **Compliance → Policies** (organization level and tenant level), or through the organization and tenant settings API.

| Key                           | Value                                      | Meaning                                                                                              |
| ----------------------------- | ------------------------------------------ | ---------------------------------------------------------------------------------------------------- |
| `min_age_days`                | number of days; `7` when absent, `0` for none | A version must have been published at least this long.                                            |
| `min_age_overrides`           | `{ "<ecosystem>": days }`                  | A longer minimum for one ecosystem. The effective value is the larger of this and `min_age_days`.    |
| `min_age_unknown_action`      | `block` (default) or `allow`               | What to do with a version whose publish time the upstream does not state.                            |
| `min_age_security_fix_bypass` | `auto` (default) or `off`                  | With `auto`, a version that an advisory names as its fix skips the age check. See below.             |
| `min_age_first_seen`          | `off` (default) or `enforce`               | Organization only. Whether a version whose publish time the publisher states is also held for the age after this registry first saw it. See [Publish times a publisher states](#publish-times-a-publisher-states). |

### How organization and tenant settings combine

The organization sets a **floor**; a tenant may match it or be stricter, never looser.

- Days: the larger of the organization's and the tenant's value wins. An ecosystem override only ever tightens the base. The
  7-day default is not a floor: a tenant can lower it or set `0`, unless the organization sets a number itself. An organization
  that sets `0` turns the default off for tenants that set nothing.
- Unknown age: `block` on either side wins.
- Security-fix bypass: `off` on either side wins.
- An organization that requires an age, for every ecosystem or for one, and leaves the unknown age unset holds its tenants to
  `block`. To let tenants choose, the organization sets `allow` itself. The bypass has no such rule: it is `auto` unless the
  organization or the tenant sets `off`.
- `min_age_first_seen` is not merged: only the organization can set it, a tenant write that includes it is rejected with a 422, and
  a value stored on a tenant is ignored. Changing it is recorded in the audit trail with its value.

A tenant write that is looser than the organization's is rejected with a 422 that names the field. If the organization raises its
floor later, tenants below it are simply raised to it.

### Exceptions and the organization's floor

A tenant administrator can allow a package despite a refusal (a governance exception, scoped to `min_age` or to every check). When
the organization requires a minimum age, that exception does not lift the age check unless the organization allows it: the
organization setting `floor_exceptions` is `forbid` when unset, and only an organization owner can set it to `allow`. The same rule
covers the other organization requirements: a required registry signature or build attestation, and advisory blocking (including
the refusal made when the advisory source cannot be reached). Under `forbid`:

- Writing an exception that covers a required check is refused with a 422 that names the check, on the single and the batch
  endpoint alike. An exception scoped to a check the organization does not require (for example `license`) is unaffected.
- An exception that is already stored, or restored with a tenant, stays listed with `status: ineffective` and waives nothing for the
  required check. An unscoped exception still waives the checks that are not required.
- Setting `floor_exceptions` is recorded in the audit trail with its value. It is organization-only: a tenant cannot set it.

### The security-fix bypass

A fresh release is sometimes the one you need: the patch for a vulnerability you are exposed to. With `auto`, a version skips the
age check when an advisory names exactly that version as its fix, both on download and in listings. The advisory data is kurra's own
copy of [OSV](https://osv.dev), so the bypass covers **Cargo, Go, Maven, NuGet and PyPI** and nothing else: npm, Composer and
RubyGems versions are never waived, because kurra has no fixed-version data for them. It also needs OSV advisories to be synced on
the deployment (the default; `KURRA_OSV_SYNC_ENABLED=false` turns it off, and the waiver then never applies), and it only waives the release named as the fix, not later ones. A lookup that fails leaves the age check in force.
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
| Go        | `Time` of the module's `.info`                            | **the publisher** (commit time), so also counted from first seen | not marked; refused at download |
| NuGet     | `published` of the registration entry                     | the registry                  | not marked; refused at download                            |
| Composer  | the later of `time` and `published-time`                  | **the publisher** (`time`) and the registry, where it states one, so also counted from first seen | not marked; refused at download |
| Cargo     | `pubtime` of the sparse-index line                        | the registry                  | not marked; refused at download                            |
| RubyGems  | `created_at` of the compact-index line                    | the registry                  | not marked; refused at download                            |
| Maven     | `Last-Modified` of the version's `.pom`                   | the repository                | not marked; refused at download                            |
| Terraform | `published_at` of the provider or module version document | the registry (the public Terraform Registry) | not marked; refused at download        |
| Helm      | `created` of the chart's entry in the repository index    | the repository's index tool, so also counted from first seen | not marked; refused at download |
| apt       | `Last-Modified` of the `.deb` in the pool                 | the repository                | not marked; refused at download                            |
| apk       | `t:` (build time) of the package in `APKINDEX`            | the package's builder, so also counted from first seen | not marked; refused at download   |
| rpm       | `file` time of the package in `primary.xml` (its `build` time when there is no file time) | the repository | not marked; refused at download |

"Also counted from first seen" applies when the organization sets `min_age_first_seen` to `enforce`; see
[Publish times a publisher states](#publish-times-a-publisher-states).

Not covered:

- **Docker and other OCI images, and Helm charts kept in an OCI registry.** The distribution API states no push time. The `created`
  field of an image config is written by whoever built the image, so it says nothing about when the registry received it, and a tag
  can be pushed again later. A registry's own API may state a push time (Docker Hub does), but that is not part of the protocol and
  differs from one registry to the next.

The package detail screen of a mirror in one of those ecosystems says the check does not apply. Hosted registries are not covered
either, since they hold your own code, and their package pages show nothing about it.

## Publish times a publisher states

For npm, PyPI, Cargo, RubyGems, NuGet and Terraform the registry assigns the time when it accepts a version, so a publisher cannot
choose it. For Go, apk, Helm and Composer the time is stated by the publisher or builder (a commit date, a build time, an index
field), and a publisher can set it years in the past to make a brand new version look old.

For those four ecosystems kurra also records when **this registry first saw each version**. With the organization's
`min_age_first_seen` set to `enforce`, it counts the minimum age from the later of the two times. It is `off` by default, so the
upstream's time alone decides until an organization turns it on; the times are recorded either way. With `enforce`:

- A version seen for the first time is refused for the full minimum age, however old the upstream says it is. The refusal is the
  same `451` as any other, with the reason "first seen here 2 hours ago (the upstream states 400 days ago, which this ecosystem lets a
  publisher choose); policy requires 7 days (available ...)". Nothing is fetched from the upstream while it is refused.
- The first-seen time is stored per tenant and registry, written once, and never moved later. It is stamped by the database clock,
  so replicas agree, and it survives restarts, cache purges and idle pruning. It is taken the first time kurra looks up the age of
  a version (a download, or the package detail screen). For Helm, apk and Composer that lookup reads the whole index, so every
  version the index lists is first seen at that moment, not only the one asked for.
- The package detail screen and the audit trail show the first-seen time for a refusal that rests on it
  (`first_seen_at`, `floored`).
- A governance exception scoped to `min_age`, and the security-fix bypass, waive it like any other age refusal. An exempt version is
  not recorded.
- Listings are not marked for these ecosystems (they were not before: only npm and PyPI mark them). The download is refused.

First-seen times are discarded for a mirror when its upstream URL or its upstream credential is changed, so a different upstream
cannot inherit what the old one earned; every version then counts as new. Other replicas stop using the old values within ten
minutes.

If the database holding first-seen times cannot be read, a request for these ecosystems is refused ("release age check failed")
rather than treated as old.

### Turning it on

Enabling the policy on a registry that has been serving versions would otherwise hold every version first cached in the last
minimum-age period, including ones already in use. Two things limit that:

- A version the registry cached before the policy recorded it counts from when it was first cached (the cache catalog is
  consulted for a version that would otherwise be held). Versions whose cached copies were since deleted lose this, and are held
  once.
- **Observe first.** Leave the organization's `min_age_first_seen` at `off`, the default: first-seen times are still recorded but
  the upstream's time alone decides. Wait for the minimum age, then set it to `enforce`. Versions pulled during the wait are then
  already old enough.

With `enforce`, on a fresh mirror every new-to-you version of a Go module, an Alpine package, a chart or a Composer package waits one
minimum age on its first use. There is no grace period: any grace shorter than the minimum age is a window for the attack.

### Not covered by this

- The version string, not the bytes: if a publisher moves a tag or republishes a different file under the same version, kurra does
  not notice. Go modules are held to the checksum database's hash for that.
- A version cached while the policy was off (or observed) is trusted, backdated or not, from then on.
- The Composer repositories that give a version no commit reference are outside minimum age altogether (see Limitations).
- maven, apt and rpm times are the repository's file times. They are trusted where the repository is a public one; a repository run
  by the publisher can preserve old file times.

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

- **Go and Composer times can be backdated.** For Go, the module proxy reports the tagged commit's timestamp, and a Composer
  repository's `time` is the VCS time (Packagist adds a `published-time`, which old versions lack). A publisher who backdates
  either can make a new version look old. With the default `min_age_first_seen=off` that works; set it to `enforce` to also hold
  these versions for the age after the registry first saw them (see above), at the cost that a Composer version that is old on
  Packagist but new to your registry pays one minimum age on first use.
- **Composer versions without a dist reference are outside minimum age.** A version whose `dist.reference` is missing or malformed
  is served through a token download URL, which carries no version key; the age check does not run for it. Packagist always states a
  reference, so this concerns other Composer repositories, where a publisher can omit it.
- **`min_age_unknown_action=allow` waves through a version with no stated time.** A publisher who omits the time, or an upstream
  that fails the lookup, is allowed under `allow`, and first seen has nothing to floor. The default `block` does not have this gap.
- **Every time is what the configured upstream says.** First-seen only backs the four ecosystems whose publisher states the time. A
  mirror of a private or self-run npm, PyPI, Cargo, RubyGems, NuGet, Terraform, Maven, apt or rpm upstream is trusted to state
  accurate times, so whoever runs that upstream controls them.
- **Helm times come from the repository's index tool.** `created` is written when a chart version is added and kept when the index
  is merged, so it states when the repository recorded the version. A repository that rebuilds its index from scratch gives every
  version the time of the rebuild, which makes old versions look new (and refused until they age), not the reverse. Whoever runs the
  repository controls the field, so a chart is also counted from first seen under `enforce`.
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
