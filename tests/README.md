# tests/

Manual, per-ecosystem smoke tests for kurra's caching proxy, run with
real package-manager clients against a locally running server. One folder
per supported ecosystem — see its own README for exact steps.

Scripted equivalents of these — real clients (or, where one is
unverified/unavailable, the same curl steps below) driven against `make
dev-up`, asserting a cache hit via the usage API instead of a human
reading it off — live in [`scripts/`](scripts) and run as `make
test-functional` (or `make test-functional-<ecosystem>` for one at a
time). CI runs the full suite on every PR/push as `ci.yml`'s
`functional` job, against the same image `build-image` already built —
see that file's header comment for the job graph. The manual walkthroughs below stay
the source of truth for what each ecosystem's protocol/auth shape
actually is — the scripts just automate the "does it still work"
follow-through.

Each of PyPI/Maven/NuGet/Cargo/Go modules/Terraform (modules)/Composer/RPM/RubyGems also has
a **"Publish flow"** section — a tenant using kurra as the *origin* for
its own artifacts, not just a mirror. That's an enterprise-only
capability (`entitlement.FeaturePrivateRegistry`), so it needs
`make dev-up-ee` running instead of the plain `make dev-up` above (see
"Prerequisites" below) — the scripted equivalents are a separate
aggregate for the same reason: `make test-functional-publish` (or
`make test-functional-<ecosystem>-publish` for one at a time).
Terraform registries are addressed by hostname, so its scripts need the
registry listener (`make dev-up` starts it, see `tests/terraform/README.md`); its
publish script covers modules, and providers (which need a signing key) are
covered by the real-client matrix.

## Real-client matrix (`make test-clients`)

Containerised real clients (Maven, Gradle, dotnet, go, crane, terraform,
npm, ...) driven against the **already running** dev stack, one script per
client group under [`scripts/matrix/`](scripts/matrix), each printing one
`PASS:`/`FAIL:` line per check and exiting non-zero on any failure. They
cover regressions that `curl` cannot prove (client challenge
behaviour, HEAD, archive URLs, publish semantics). Run all with `make
test-clients` or one with `make test-clients-<name>`; `make help` lists them.

- Needs Docker, the dev TLS cert and dev license (`make dev-up-ee` once
  creates them) and the dev stack's rustfs on `:9000` (blob storage). By
  default `make test-clients` builds an **isolated** enterprise stack from
  the committed tree ([`stack.sh`](scripts/matrix/stack.sh): `kurra-matrix-kurra`
  on `:18080`/`:18081` with its own `kurra-matrix-pg` and a throwaway
  `kurra-matrix-registry`), runs the matrix, and removes the stack. The
  stack mints its own license under the dev keypair with every feature,
  hosted registries included, which the dev stack's license may predate. The
  dev stack is never started, reset or restarted. `make
  test-clients-stack-up` keeps the stack for running single targets
  (`make test-clients-<name>`; `make test-clients-stack-down` removes it).
  `MX_STACK=dev make test-clients-run` runs against the already-running dev
  stack instead (its image may predate the commits under test).
- [`scripts/matrix/lib.sh`](scripts/matrix/lib.sh) is the harness: it mints
  a throwaway admin token on the stack's tenant (revoked at exit), starts a
  `kurra-matrix-ns-*` socat container forwarding `localhost:8080/8081/9000`
  to the stack and rustfs via `host.docker.internal`, and runs each client in
  that network namespace so `https://localhost:8080` validates against
  `deploy/dev-tls/cert.pem` (no verification skipped). Everything it
  creates is named `kurra-matrix-*`, labelled, and removed on exit.
- Mirror checks that need real package bytes pull a tiny public package
  through the dev stack's mirror (the only external traffic besides image
  pulls); each script says which.
- Images are pulled on demand and left in place; remove big ones yourself
  (`docker image rm`) if disk is tight.

| Target | Client(s) | What it checks |
|---|---|---|
| `test-clients-smoke` | curl | harness self-check |
| `test-clients-maven` | Maven 3.9, Gradle 8 | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake repository whose jars redirect to a second host (no Maven Central traffic through kurra; the seeded `maven-central` mirror is pointed at the fake for the run): the 401 carries `WWW-Authenticate: Basic`; a version stays invisible until the `maven-metadata.xml` upload commits it; both clients resolve with credentials only and the URLs they use carry `/maven/<slug>/`; a wrong password is rejected; a 404 from a hosted registry or a mirror lets Gradle fall through; the unprefixed path is gone; Maven's `deploy:deploy-file` publishes a release, an identical re-deploy and two snapshot builds, and Gradle's `maven-publish` a release with checksums and module metadata, and Gradle resolves the latest snapshot build; different bytes for a released file are 409 and the original stays; checksum sidecars, `x-checksum-*`, ETag and generated metadata agree; strict mode is 403 until the group is reserved; DELETE is 405 (no yank in Maven); an admin removal fails a pinned resolution from a clean cache in both clients, a restore brings it back and a member token cannot remove; the same coordinates in two hosted registries are independent; a mirror with a credential sends Authorization only to the index host (never the file host or the client's token), one without sends none, metadata and jars are relayed unmodified, a write to a mirror is 405; the public-name guardrail is 409 until an override, then a name a hosted registry deployed is 403 on both mirrors (cached copy included) and never asked of the upstream; an oversize deploy is 413. Maven downloads its deploy plugin from Maven Central |
| `test-clients-nuget` | dotnet 8 (`mcr.microsoft.com/dotnet/sdk:8.0`; Basic credentials in NuGet.Config, raw token for `-k`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake v3 feed whose registration and search sit on a second port (no nuget.org traffic through kurra; the seeded `nuget-org` mirror is pointed at the fake for the run). Every dotnet run is a fresh container with its own HOME, packages folder and HTTP cache. Hosted: the 401 carries a Basic challenge; Basic and `X-NuGet-ApiKey` accepted; the service index has no `RepositorySignatures` and every URL in it, in registration, in the restore's assets file and in the restored package's recorded source is under `/nuget/<slug>/`; a lock file records the pushed package's hash and a locked-mode restore passes; HEAD, Range and `ETag` revalidation; `dotnet package search`; a duplicate push is 409 (also another spelling of the version or the id, different bytes) and `--skip-duplicate` succeeds, with the original bytes unchanged; strict mode refuses an unreserved id with 403 (also with `--skip-duplicate`) until it is reserved; `dotnet nuget delete` unlists (hidden from search and registration, still restorable by exact version) and a POST relists; the deprecation admin route shows in `dotnet list package --deprecated`; admin removal makes a pinned restore on a clean cache fail (NU1101), the removed version cannot be pushed again (403), and the admin restore route brings it back byte-identical; the same id in two hosted registries is independent. Mirror: restore with and without an upstream credential; the service index, registration and search are rewritten under the mirror's prefix; the fake records that Authorization reached only its index host, never the second host; a write is 405; the public-id guardrail refuses a push of an id the mirrors serve until an admin override exists; afterwards every mirror answers 404 for that id (version list, cached package, nuspec, registration, search) and a restore with a hosted and a mirror source together takes the hosted version with no source mapping. A 2 MiB push is 413 (the stack sets 1 MiB limits) |
| `test-clients-oci` | crane, skopeo, Docker 29 with the classic image store and with the containerd image store (`docker:dind` daemons, one container each), the OCI Distribution v1.1 conformance suite | against three hosted Docker registries and two mirrors (one with an upstream credential) the script creates, of a throwaway fake registry that runs the token flow of a public registry and redirects blobs to a second host name (no external registry traffic; the stack's `matrix-registry` mirror serves the hello-world checks). Each registry has its own hostname (`<slug>.kurra.test` on the stack's registry listener, port 18443, with the stack's wildcard certificate handed to the clients as their CA; mapped to the host with `--add-host`). The 401 realm is the registry's own host, `crane auth login` stores the token per host, a wrong password is rejected. Hosted: strict mode refuses a push (crane and both docker stores, with the message docker prints) until a prefix is reserved; `crane append`, `skopeo copy` and `docker push` push; `crane`, skopeo and `docker pull` read the image back with the digest unchanged and the registry's own host in the printed reference and in docker's RepoDigests; HEAD and ranged blob reads; the push is in the audit log; pushing the same image again changes nothing, another image under the same tag moves the tag and the first digest still serves its original bytes; deleting a tag unlists it and the digest still pulls (the protocol has no yank or deprecate); the same repository in two registries is two independent images; a read-only token pulls but its push is DENIED; an oversize layer and an oversize manifest are 413; an administrator's removal of an image makes a pinned pull fail in crane and in both docker stores, the removed digest cannot be pushed again, and the restore brings it back; removing and restoring a whole registry does the same. Mirrors: pulls through the upstream's token flow with and without a credential (the credential reaches only the token endpoint and the credentialed requests, never the host the blobs redirect to), a prefix a reservation covers is a 403 on every mirror including a manifest and a layer cached earlier, a repository that was only hosted is still served (the ever-hosted record does not feed the deny list here) and can be released, a push into a mirror is refused (UNSUPPORTED), the challenge never names an upstream. The conformance suite runs one category at a time (pull, push, content discovery, content management) against a hosted registry. The stack raises the per-tenant rate limit because the suite and its token exchange send hundreds of requests a second |
| `test-clients-terraform` | terraform, OpenTofu | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake registry whose archives, zips and signatures sit on a second port (no registry.terraform.io traffic). Each registry has its own hostname (`<slug>.kurra.test` on the stack's registry listener, port 18443, with a throwaway wildcard certificate handed to the clients as their CA; the hostnames are mapped to the host with `--add-host`). Discovery is public and root-relative; a request without a token is 401; the module download is 204 with a root-relative `X-Terraform-Get` carrying `archive=tar.gz` and `checksum=sha256:`; HEAD, GET, Range and If-None-Match work on the archive and zip routes without Authorization, an archive URL edited to name another module or presented to another registry is 401. `terraform init` and `tofu init` install a hosted module (a version range picks the newest) and a hosted provider (signed with a throwaway gpg key registered on the registry, SHA256SUMS signed in binary form), the registry's hostname is in `modules.json` and the lock file, and a wrong token fails. A duplicate upload (also with build metadata, a leading `v` or other bytes) is 409 and the archive is unchanged; strict mode refuses a namespace no reservation covers until it is reserved; the protocols have no yank, unlist or deprecate, so write methods on protocol routes are 405 and change nothing; an admin removal makes a pinned module or provider install fail (and a download link issued earlier a 404) until the restore route brings it back; the same name in two hosted registries is two independent releases. Mirrors: installs with and without a credential, which reaches the upstream's index host and never its file host; a reserved namespace is 403 on every mirror, a cached archive included, and lifting the reservation undoes it, while a name that was only hosted is still served (the ever-hosted record does not feed a hostname-addressed deny list); a mirror takes no writes or uploads. An oversize module or provider upload is 413. The registries are removed on exit |
| `test-clients-npm` | npm 10 (node:20), npm 11 (node:24) | against two hosted registries and a mirror of a throwaway fake registry container (no npmjs traffic): scoped and unscoped publish; lockfile `resolved` URLs under `/npm/<slug>/`; packument `time` and `npm install --before`; `view`, `whoami`, `ping`, `audit`; a duplicate publish is refused and the tarball unchanged; strict mode refuses an unreserved name until it is reserved; `deprecate` (still installable, warning shown); `dist-tag add/rm`; `owner add` is refused (real client, and the `-rev` PUT on the wire is 501) and removes nothing; `unpublish` is 403 for a publish-only token and works with `npm:unpublish`, after which a pinned lockfile install is a 404 on a clean cache until the admin restore route brings it back; the same name in two hosted registries is independent; the mirror answers 403 for a name a hosted registry published and its audit route does not forward it; a 2 MiB publish is 413 (the stack sets 1 MiB limits) |
| `test-clients-pypi` | pip (current and 22.1), twine, uv (`uv pip`, `uv lock`, `uv publish`), Poetry (python:3.11-slim) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake index whose files sit on a second port (no pypi.org traffic through kurra; the seeded `pypi` mirror is pointed at the fake for the run): twine upload of an sdist and a wheel; pip (JSON index) and pip 22.1 (HTML index) install with Basic credentials; uv and Poetry install, lock and publish with URLs under `/pypi/<slug>/`; `.metadata` served and fetched by pip; HEAD and Range on a file; a duplicate upload is 200 and different bytes 400 with the original unchanged; strict mode refuses an unreserved name (what twine, twine `--verbose` and `uv publish` print) until it is reserved; yank, removal and restore; the same name in two hosted registries is independent; an all-removed project is an empty index; mirrors serve JSON and HTML from either kind of upstream, send the credential to the index host only, and answer 403 for a name a hosted registry published (index, cached file, `.metadata`); a 2 MiB upload is 413. The clients are installed once into `$TMPDIR/kurra-matrix/pytools` (the only public-index traffic; delete it to reinstall). uv skips certificate verification for kurra alone, because its TLS stack rejects the dev certificate (a CA certificate used as the server certificate) |
| `test-clients-cargo` | cargo (rust:1-slim; sparse protocol, raw token from `CARGO_REGISTRIES_<NAME>_TOKEN`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake sparse index whose crate downloads sit on a second port (no crates.io traffic; the seeded `crates-io` mirror is pointed at the fake for the run): `cargo publish`, `cargo add` and `cargo build` with lockfile sources and `config.json` under `/cargo/<slug>/`; a pinned lockfile builds on a clean `CARGO_HOME`; a crate depending on another hosted crate under a rename and a `dep:` feature round-trips (index `name`/`package`); a duplicate publish is refused by cargo and, on the raw wire (cargo pre-checks the index and cannot send one), is 409 with the original crate byte-identical; strict mode refuses an unreserved name until it is reserved; `cargo yank` and `--undo` (a new resolution skips a yanked version, a pinned lockfile still builds); `owner --list` works, `owner --add` and `search` print the unsupported message; an admin removal makes a pinned install fail on a clean cache until the restore route brings it back; the same name in two hosted registries is independent; mirrors build with and without a credential, the credential reaches the index host and never the download host, and a mirror refuses a publish; a name a hosted registry published is 403 on every mirror (index and cached download); a 2 MiB publish is 413 (the stack sets 1 MiB limits) |
| `test-clients-rubygems` | gem and Bundler 2.5 (ruby:3.3-slim; compact index, raw API key for `gem push`, Basic credentials in the Gemfile source) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake gem source (no rubygems.org traffic; the seeded `rubygems` mirror is pointed at the fake for the run): `gem push`, `bundle install` and `bundle lock` with lockfile remotes under `/rubygems/<slug>/`; the index checksum equals the sha256 of the stored gem and the stored bytes equal what `gem build` made; a pinned lockfile installs on a clean Bundler cache; a gem depending on another hosted gem resolves; `gem install --source` against a hosted registry fails at the Marshal indexes and the legacy index body points to Bundler; a duplicate push (same or different bytes) is refused with gem's message and, on the raw wire, is 409 with the original gem byte-identical; strict mode refuses an unreserved name until it is reserved; `gem owner --add` prints the unsupported message; `gem yank` is a removal (`-` in versions, the pinned install fails with Bundler's "has removed it", no repush, a second yank prints the already-yanked message) and the admin restore route brings it back, as it does for an admin removal; the same name in two hosted registries is independent; mirrors install with and without a credential (Authorization reaches the upstream only when configured, never the client's own token) and a mirror refuses a push; a name a hosted registry pushed is 403 on every mirror (info and cached gem) and drops out of the mirror's `versions`; a 2 MiB push is 413 (the stack sets 1 MiB limits). RubyGems serves gems from the upstream's own host, so there is no second download host to check |
| `test-clients-gomod` | go (golang:latest and golang:1.26; `GOPROXY`, netrc Basic, `GOAUTH` Basic and Bearer) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake module proxy whose zips are redirected to a second host (no proxy.golang.org traffic; the seeded `go-proxy` mirror is pointed at the fake for the run). Go has no publish protocol, so modules are uploaded through the admin API. `go get`, `go mod download` and `go run` of uploaded modules (a dependency on another hosted module, a capital-letter path, a `/v2` path); go's errors name `/go/<slug>/`; a wrong netrc password is rejected; a pinned `go.mod`/`go.sum` downloads on a clean module cache; validators, `HEAD`, `Range` and the read-only protocol; a duplicate upload (same or different bytes) is 409 with the original zip byte-identical; a pseudo-version and a `v2` version without the `/v2` suffix are refused; strict mode refuses an unreserved path until it is reserved; a path a mirror's upstream already serves is refused until overridden; a retracted version stays served while `go list -m -versions` hides it and `go get @latest` skips it; a `Deprecated:` comment is read by go; an admin removal makes the pinned download fail on a clean cache, the version can never be uploaded again, and the restore route brings it back; a purged version cannot be restored; the same path in two hosted registries is two modules; mirrors serve with and without a credential (Authorization reaches the upstream only when configured, never the host a zip is redirected to, never the client's own token); `GOPROXY=<hosted>,<mirror>` falls through on the hosted 404 while a path a hosted registry uploaded is 403 on every mirror (list, latest and cached files) and go does not fall through on it; releasing the path lets the mirror serve it again; a mirror refuses an upload; a 2 MiB upload is 413 (the stack sets 1 MiB limits) |
| `test-clients-composer` | Composer 2 (composer:2; `packages.json`, the p2 `metadata-url`, Basic credentials from `COMPOSER_AUTH`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake repository whose far package's archive sits on a second host (no Packagist traffic; the seeded `packagist` mirror is pointed at the fake for the run). Composer has no push protocol, so packages built with `composer archive` are uploaded through the admin API. `packages.json` and the lockfile's dist URLs are under `/composer/<slug>/`; the stored zip equals what `composer archive` made and the lock's shasum matches; a pinned lock installs on a clean Composer cache; a package depending on another hosted package resolves; a duplicate upload (same bytes, different bytes or another spelling of the version) is 409 with the original zip byte-identical; a dev branch uploaded again supersedes the earlier upload, which a lock still installs while `composer update` follows the new one; strict mode refuses an unreserved vendor until it is reserved; the repository routes refuse writes; the abandoned flag makes Composer warn (naming the replacement) while the package still installs, and clears again; an admin removal makes the pinned install fail on a clean cache, the version can never be uploaded again, and the restore route brings it back; a package whose every version is removed is an empty list and Composer does not fall through to the same name in the next repository; the same name in two hosted registries is independent; mirrors install with and without a credential (Authorization reaches the upstream's own host only when configured, never the second host an archive sits on, never the client's own token) and refuse uploads; a public name is refused until an override is recorded, and once a hosted registry uploads it every mirror answers 403 (`p2`, `~dev`, the cached dist, and the advisory route drops it) while the hosted registry still serves it; a 2 MiB upload is 413 (the stack sets 1 MiB limits) |

## Prerequisites

```sh
make dev-db
make run
```

The Postgres data in `make dev-db` persists in a docker volume across
restarts, so bootstrap (and its one-time admin token) only happens once.
If it already ran in a previous session, reset to a clean slate first:

```sh
make db-reset
```

For a "Publish flow" section specifically, use `make dev-up-ee` instead
of `make run`/`make dev-up` — it needs the enterprise build and a
license with `private_registry` in its feature set, which `dev-up-ee`
mints locally (see `make/Makefile.enterprise.mk`'s `license-generate`
target). It runs the same `cmd/devseed` fixture-seeding as `make dev-up`
on the same `https://localhost:8080`, so nothing else below changes.

On first run against an empty database, the server logs a one-time admin
token and the organization/tenant it belongs to:

```json
{"msg":"bootstrapped default organization/tenant ...", "organization_id":"...", "tenant_id":"...", "admin_token":"cg_..."}
```

`make dev-up` prints the equivalent token `cmd/devseed` mints, and saves
it to `.dev-admin-token` at the repo root — `tests/scripts/lib.sh`
defaults `KURRA_TOKEN` from that file, so exporting it by hand is only
needed if you're driving a README's `curl` commands directly:

```sh
export KURRA_TOKEN=cg_...
```

## Confirming a cache hit

Every ecosystem's README ends the same way: query usage before and after
the repeated request and watch `CacheHitCount` increase for that
ecosystem. `<tenant-id>` is the one printed at bootstrap.

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/usage
```
