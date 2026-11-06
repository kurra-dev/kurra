# tests/

Manual, per-ecosystem smoke tests for kurra's caching proxy, run with
real package-manager clients against a locally running server. One folder
per supported ecosystem — see its own README for exact steps.

Scripted equivalents of these — real clients (or, where one is
unverified/unavailable, the same curl steps below) driven against `make
dev-up`, asserting a cache hit via the usage API instead of a human
reading it off — live in [`scripts/`](scripts) and run as `make
test-functional` (or `make test-functional E=<ecosystem>` for one at a
time). CI runs the full suite as `ci.yml`'s `functional` job, against
the same image `build-image` already built, on every push to main and
nightly, and on a PR that touches anything but the web console — see
that file's header comment for the job graph. The manual walkthroughs below stay
the source of truth for what each ecosystem's protocol/auth shape
actually is — the scripts just automate the "does it still work"
follow-through.

Each of PyPI/Maven/NuGet/Cargo/Go modules/Terraform (modules)/Composer/RPM/apt/apk/RubyGems also has
a **"Publish flow"** section — a tenant using kurra as the *origin* for
its own artifacts, not just a mirror. That runs against the plain
`make dev-up` above — the scripted equivalents are a separate
target: `make test-functional-publish` (or
`make test-functional-publish E=<ecosystem>` for one at a time).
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
test-clients` or one with `make test-clients E=<name>` (comma-separate several);
the suite names are the first column of the table below.

- Needs Docker, the dev TLS cert and dev license (`make dev-up EDITION=enterprise` once
  creates them). By default `make test-clients` builds an **isolated**
  enterprise stack from the committed tree
  ([`stack.sh`](scripts/matrix/stack.sh): `kurra-matrix-kurra` on `:18080`
  with its own `kurra-matrix-pg`, its own `kurra-matrix-rustfs` reachable by
  kurra only, a TLS proxy in front of it at
  `https://storage.local.kurra.dev` for clients, and a throwaway
  `kurra-matrix-registry`), runs the matrix, and removes the stack. The
  stack mints its own license under the dev keypair with every feature,
  hosted registries included, which the dev stack's license may predate. The
  dev stack is never started, reset or restarted. `make
  test-clients-stack-up` keeps the stack for running single suites
  (`make test-clients-run E=<name>`; `make test-clients-stack-down` removes it).
  `MX_STACK=dev make test-clients-run` runs against the already-running dev
  stack instead (its image may predate the commits under test).
- [`scripts/matrix/lib.sh`](scripts/matrix/lib.sh) is the harness: it mints
  a throwaway service-principal token on the stack's tenant (deleted at exit), starts a
  `kurra-matrix-ns-*` socat container forwarding `localhost:8080` to the
  stack and `localhost:443` to the storage proxy via `host.docker.internal`,
  and runs each client in that network namespace so `https://localhost:8080`
  and `https://storage.local.kurra.dev` (a public name for 127.0.0.1)
  validate against `deploy/dev-tls/cert.pem` (no verification skipped). The
  storage proxy logs every request it forwards, so a check can prove a
  client followed a presigned URL and sent storage no kurra credentials.
  `.github/workflows/client-matrix.yml` runs the whole matrix nightly and on
  demand (it needs the enterprise deploy key, like `ci-enterprise.yml`). Everything it
  creates is named `kurra-matrix-*`, labelled, and removed on exit.
- Mirror checks that need real package bytes pull a tiny public package
  through the dev stack's mirror (the only external traffic besides image
  pulls); each script says which.
- Images are pulled on demand and left in place; remove big ones yourself
  (`docker image rm`) if disk is tight.

| Suite (`E=`) | Client(s) | What it checks |
|---|---|---|
| `smoke` | curl | harness self-check |
| `maven` | Maven 3.9, Gradle 8 | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake repository whose jars redirect to a second host (no Maven Central traffic through kurra; the seeded `maven-central` mirror is pointed at the fake for the run): the 401 carries `WWW-Authenticate: Basic`; a version stays invisible until the `maven-metadata.xml` upload commits it; both clients resolve with credentials only and the URLs they use carry `/maven/<slug>/`; a wrong password is rejected; a 404 from a hosted registry or a mirror lets Gradle fall through; the unprefixed path is gone; Maven's `deploy:deploy-file` publishes a release, an identical re-deploy and two snapshot builds, and Gradle's `maven-publish` a release with checksums and module metadata, and Gradle resolves the latest snapshot build; different bytes for a released file are 409 and the original stays; checksum sidecars, `x-checksum-*`, ETag and generated metadata agree; strict mode is 403 until the group is reserved; DELETE is 405 (no yank in Maven); an admin removal fails a pinned resolution from a clean cache in both clients, a restore brings it back and a member token cannot remove; the same coordinates in two hosted registries are independent; a mirror with a credential sends Authorization only to the index host (never the file host or the client's token), one without sends none, metadata and jars are relayed unmodified, a write to a mirror is 405; the public-name guardrail is 409 until an override, then a name a hosted registry deployed is 403 on both mirrors (cached copy included) and never asked of the upstream; an oversize deploy is 413. Maven downloads its deploy plugin from Maven Central |
| `nuget` | dotnet 8 (`mcr.microsoft.com/dotnet/sdk:8.0`; Basic credentials in NuGet.Config, raw token for `-k`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake v3 feed whose registration and search sit on a second port (no nuget.org traffic through kurra; the seeded `nuget-org` mirror is pointed at the fake for the run). Every dotnet run is a fresh container with its own HOME, packages folder and HTTP cache. Hosted: the 401 carries a Basic challenge; Basic and `X-NuGet-ApiKey` accepted; the service index has no `RepositorySignatures` and every URL in it, in registration, in the restore's assets file and in the restored package's recorded source is under `/nuget/<slug>/`; a lock file records the pushed package's hash and a locked-mode restore passes; HEAD, Range and `ETag` revalidation; `dotnet package search`; a duplicate push is 409 (also another spelling of the version or the id, different bytes) and `--skip-duplicate` succeeds, with the original bytes unchanged; strict mode refuses an unreserved id with 403 (also with `--skip-duplicate`) until it is reserved; `dotnet nuget delete` unlists (hidden from search and registration, still restorable by exact version) and a POST relists; the deprecation admin route shows in `dotnet list package --deprecated`; admin removal makes a pinned restore on a clean cache fail (NU1101), the removed version cannot be pushed again (403), and the admin restore route brings it back byte-identical; the same id in two hosted registries is independent. Mirror: restore with and without an upstream credential; the service index, registration and search are rewritten under the mirror's prefix; the fake records that Authorization reached only its index host, never the second host; a write is 405; the public-id guardrail refuses a push of an id the mirrors serve until an admin override exists; afterwards every mirror answers 404 for that id (version list, cached package, nuspec, registration, search) and a restore with a hosted and a mirror source together takes the hosted version with no source mapping. A 2 MiB push is 413 (the stack sets 1 MiB limits) |
| `oci` | crane, skopeo, Docker 29 with the classic image store and with the containerd image store (`docker:dind` daemons, one container each), the OCI Distribution v1.1 conformance suite | against three hosted Docker registries and two mirrors (one with an upstream credential) the script creates, of a throwaway fake registry that runs the token flow of a public registry and redirects blobs to a second host name (no external registry traffic; the stack's `matrix-registry` mirror serves the hello-world checks). Each registry has its own hostname (`<slug>.kurra.test` on the stack's registry listener, port 18443, with the stack's wildcard certificate handed to the clients as their CA; mapped to the host with `--add-host`). The 401 realm is the registry's own host, `crane auth login` stores the token per host, a wrong password is rejected. Hosted: strict mode refuses a push (crane and both docker stores, with the message docker prints) until a prefix is reserved; `crane append`, `skopeo copy` and `docker push` push; `crane`, skopeo and `docker pull` read the image back with the digest unchanged and the registry's own host in the printed reference and in docker's RepoDigests; HEAD and ranged blob reads; the push is in the audit log; pushing the same image again changes nothing, another image under the same tag moves the tag and the first digest still serves its original bytes; deleting a tag unlists it and the digest still pulls (the protocol has no yank or deprecate); the same repository in two registries is two independent images; a read-only token pulls but its push is DENIED; an oversize layer and an oversize manifest are 413; an administrator's removal of an image makes a pinned pull fail in crane and in both docker stores, the removed digest cannot be pushed again, and the restore brings it back; removing and restoring a whole registry does the same. Mirrors: pulls through the upstream's token flow with and without a credential (the credential reaches only the token endpoint and the credentialed requests, never the host the blobs redirect to), a prefix a reservation covers is a 403 on every mirror including a manifest and a layer cached earlier, a repository that was only hosted is still served (the ever-hosted record does not feed the deny list here) and can be released, a push into a mirror is refused (UNSUPPORTED), the challenge never names an upstream. The conformance suite runs one category at a time (pull, push, content discovery, content management) against a hosted registry. The stack raises the per-tenant rate limit because the suite and its token exchange send hundreds of requests a second |
| `helm` | Helm 4 (`alpine/helm:4.3.0`) and Helm 3 (`alpine/helm:3.17.3`) | against three hosted Helm registries the script creates (two with an OCI view on their own hostname, `<slug>.kurra.test` on the stack's registry listener, one path-addressed classic repository only; the clients get a CA bundle of the API host's certificate and the stack's wildcard certificate, and the hostnames are mapped to the host with `--add-host`), no external registry traffic. `helm registry login` stores the token per host and a wrong password is rejected; `helm push` and `helm pull oci://` round trip byte for byte, also a version with build metadata (a `+` pushed under an underscore tag); the same charts are in the classic repository at `/helm/<slug>/` at once (`helm repo add` with Basic credentials, `update`, `search`, `pull`, `template`), the index digest is the archive's sha256 and its URLs are relative; a ChartMuseum upload (chart and provenance) is pulled with `helm pull oci://` and `helm pull --prov` returns the provenance file. Rules: pushing the same chart again (a new manifest) is accepted, other content for a published version is refused over OCI and the upload, provenance can be added but not dropped, a chart name has one repository, the upload refuses a name that is not a valid OCI repository name (422). Strict mode refuses a chart no reservation covers until a prefix is reserved (Helm 4 prints the registry's reason, Helm 3 only the 403, and the classic upload is refused too); a reserved prefix covers another chart that starts with it under any repository path; another registry cannot reserve the same prefix (409); the ever-hosted record holds the published chart name and not a refused one, and releasing a name with versions left needs confirmation; the same chart in two registries is independent. Removal: deleting a tag, the ChartMuseum `DELETE` and the admin route remove a version from the index, the downloads and the pulls at once, it cannot be pushed again until the restore, and a removed registry stops serving. A read-only token reads and cannot push, upload or remove. An oversize chart is refused (the stack sets 1 MiB). Helm 4 serves charts it cached after a removal, so no check pulls a removed chart through a client that holds it; provenance is stored as pushed and verifying it against a keyring is the client's job |
| `helm-mirror` | Helm 4 (`alpine/helm:4.3.0`) and Helm 3 (`alpine/helm:3.17.3`) | against classic Helm mirrors (path-addressed, `/helm/<slug>/`) of throwaway fake `index.yaml` repositories built with `helm package` and `helm repo index` (one with relative chart URLs, one with absolute URLs behind Basic credentials; no external registry traffic), plus a hosted registry that reserves a prefix. `helm repo add`, `update`, `search repo` and `pull` read the mirror's index and charts and return the upstream's archive byte for byte, the served index points at the registry and shows none of the upstream's addresses, and a second client's pull is answered from the bucket. `helm pull --prov` returns the provenance file the upstream serves. A mirror with an upstream credential sends it to the upstream and nothing else (never the client's token); one without it answers 502. A chart whose bytes differ from the index's digest is refused and not cached; an index with no digests is served and pulled, and kurra adds none. After the upstream drops a version from its index the default mirror stops listing it and a mirror with `merge_pruned_versions` keeps listing it, and both serve the cached archive. A reserved chart name is absent from the index and its download is 403, though a copy is cached; a neighbouring name is served. A wrong token is refused and a mirror takes no upload or delete (405). Last, with the upstream switched off `helm repo update` still works (the index is marked stale) and a cached chart still pulls. Helm 3 runs the index, search, pull and template checks; the rest runs with Helm 4. A Helm OCI mirror shares its handler with the Docker mirror (the `oci` suite); this script covers the classic shape |
| `terraform` | terraform, OpenTofu | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake registry whose archives, zips and signatures sit on a second port (no registry.terraform.io traffic). Each registry has its own hostname (`<slug>.kurra.test` on the stack's registry listener, port 18443, with a throwaway wildcard certificate handed to the clients as their CA; the hostnames are mapped to the host with `--add-host`). Discovery is public and root-relative; a request without a token is 401; the module download is 204 with a root-relative `X-Terraform-Get` carrying `archive=tar.gz` and `checksum=sha256:`; HEAD, GET, Range and If-None-Match work on the archive and zip routes without Authorization, an archive URL edited to name another module or presented to another registry is 401. `terraform init` and `tofu init` install a hosted module (a version range picks the newest) and a hosted provider (signed with a throwaway gpg key registered on the registry, SHA256SUMS signed in binary form), the registry's hostname is in `modules.json` and the lock file, and a wrong token fails. A duplicate upload (also with build metadata, a leading `v` or other bytes) is 409 and the archive is unchanged; strict mode refuses a namespace no reservation covers until it is reserved; the protocols have no yank, unlist or deprecate, so write methods on protocol routes are 405 and change nothing; an admin removal makes a pinned module or provider install fail (and a download link issued earlier a 404) until the restore route brings it back; the same name in two hosted registries is two independent releases. Mirrors: installs with and without a credential, which reaches the upstream's index host and never its file host; a reserved namespace is 403 on every mirror, a cached archive included, and lifting the reservation undoes it, while a name that was only hosted is still served (the ever-hosted record does not feed a hostname-addressed deny list); a mirror takes no writes or uploads. An oversize module or provider upload is 413. The registries are removed on exit |
| `npm` | npm 10 (node:22), npm 11 (node:24) | against two hosted registries and a mirror of a throwaway fake registry container (no npmjs traffic): scoped and unscoped publish; lockfile `resolved` URLs under `/npm/<slug>/`; packument `time` and `npm install --before`; `view`, `whoami`, `ping`, `audit`; a duplicate publish is refused and the tarball unchanged; strict mode refuses an unreserved name until it is reserved; `deprecate` (still installable, warning shown); `dist-tag add/rm`; `owner add` is refused (real client, and the `-rev` PUT on the wire is 501) and removes nothing; `unpublish` is 403 for a publish-only token and works with `npm:delete`, after which a pinned lockfile install is a 404 on a clean cache until the admin restore route brings it back; the same name in two hosted registries is independent; the mirror answers 403 for a name a hosted registry published and its audit route does not forward it; a 2 MiB publish is 413 (the stack sets 1 MiB limits) |
| `pypi` | pip (current and 22.1), twine, uv (`uv pip`, `uv lock`, `uv publish`), Poetry (python:3.11-slim) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake index whose files sit on a second port (no pypi.org traffic through kurra; the seeded `pypi` mirror is pointed at the fake for the run): twine upload of an sdist and a wheel; pip (JSON index) and pip 22.1 (HTML index) install with Basic credentials; uv and Poetry install, lock and publish with URLs under `/pypi/<slug>/`; `.metadata` served and fetched by pip; HEAD and Range on a file; a duplicate upload is 200 and different bytes 400 with the original unchanged; strict mode refuses an unreserved name (what twine, twine `--verbose` and `uv publish` print) until it is reserved; yank, removal and restore; the same name in two hosted registries is independent; an all-removed project is an empty index; mirrors serve JSON and HTML from either kind of upstream, send the credential to the index host only, and answer 403 for a name a hosted registry published (index, cached file, `.metadata`); a 2 MiB upload is 413. The clients are installed once into `$TMPDIR/kurra-matrix/pytools` (the only public-index traffic; delete it to reinstall). uv skips certificate verification for kurra alone, because its TLS stack rejects the dev certificate (a CA certificate used as the server certificate) |
| `cargo` | cargo (rust:1-slim; sparse protocol, raw token from `CARGO_REGISTRIES_<NAME>_TOKEN`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake sparse index whose crate downloads sit on a second port (no crates.io traffic; the seeded `crates-io` mirror is pointed at the fake for the run): `cargo publish`, `cargo add` and `cargo build` with lockfile sources and `config.json` under `/cargo/<slug>/`; a pinned lockfile builds on a clean `CARGO_HOME`; a crate depending on another hosted crate under a rename and a `dep:` feature round-trips (index `name`/`package`); a duplicate publish is refused by cargo and, on the raw wire (cargo pre-checks the index and cannot send one), is 409 with the original crate byte-identical; strict mode refuses an unreserved name until it is reserved; `cargo yank` and `--undo` (a new resolution skips a yanked version, a pinned lockfile still builds); `owner --list` works, `owner --add` and `search` print the unsupported message; an admin removal makes a pinned install fail on a clean cache until the restore route brings it back; the same name in two hosted registries is independent; mirrors build with and without a credential, the credential reaches the index host and never the download host, and a mirror refuses a publish; a name a hosted registry published is 403 on every mirror (index and cached download); a 2 MiB publish is 413 (the stack sets 1 MiB limits) |
| `rubygems` | gem and Bundler 2.5 (ruby:3.3-slim; compact index, raw API key for `gem push`, Basic credentials in the Gemfile source) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake gem source (no rubygems.org traffic; the seeded `rubygems` mirror is pointed at the fake for the run): `gem push`, `bundle install` and `bundle lock` with lockfile remotes under `/rubygems/<slug>/`; the index checksum equals the sha256 of the stored gem and the stored bytes equal what `gem build` made; a pinned lockfile installs on a clean Bundler cache; a gem depending on another hosted gem resolves; `gem install --source` against a hosted registry fails at the Marshal indexes and the legacy index body points to Bundler; a duplicate push (same or different bytes) is refused with gem's message and, on the raw wire, is 409 with the original gem byte-identical; strict mode refuses an unreserved name until it is reserved; `gem owner --add` prints the unsupported message; `gem yank` is a removal (`-` in versions, the pinned install fails with Bundler's "has removed it", no repush, a second yank prints the already-yanked message) and the admin restore route brings it back, as it does for an admin removal; the same name in two hosted registries is independent; mirrors install with and without a credential (Authorization reaches the upstream only when configured, never the client's own token) and a mirror refuses a push; a name a hosted registry pushed is 403 on every mirror (info and cached gem) and drops out of the mirror's `versions`; a 2 MiB push is 413 (the stack sets 1 MiB limits). RubyGems serves gems from the upstream's own host, so there is no second download host to check |
| `gomod` | go (golang:latest and golang:1.26; `GOPROXY`, netrc Basic, `GOAUTH` Basic and Bearer) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake module proxy whose zips are redirected to a second host (no proxy.golang.org traffic; the seeded `go-proxy` mirror is pointed at the fake for the run). Go has no publish protocol, so modules are uploaded through the admin API. `go get`, `go mod download` and `go run` of uploaded modules (a dependency on another hosted module, a capital-letter path, a `/v2` path); go's errors name `/go/<slug>/`; a wrong netrc password is rejected; a pinned `go.mod`/`go.sum` downloads on a clean module cache; validators, `HEAD`, `Range` and the read-only protocol; a duplicate upload (same or different bytes) is 409 with the original zip byte-identical; a pseudo-version and a `v2` version without the `/v2` suffix are refused; strict mode refuses an unreserved path until it is reserved; a path a mirror's upstream already serves is refused until overridden; a retracted version stays served while `go list -m -versions` hides it and `go get @latest` skips it; a `Deprecated:` comment is read by go; an admin removal makes the pinned download fail on a clean cache, the version can never be uploaded again, and the restore route brings it back; a purged version cannot be restored; the same path in two hosted registries is two modules; mirrors serve with and without a credential (Authorization reaches the upstream only when configured, never the host a zip is redirected to, never the client's own token); `GOPROXY=<hosted>,<mirror>` falls through on the hosted 404 while a path a hosted registry uploaded is 403 on every mirror (list, latest and cached files) and go does not fall through on it; releasing the path lets the mirror serve it again; a mirror refuses an upload; a 2 MiB upload is 413 (the stack sets 1 MiB limits) |
| `composer` | Composer 2 (composer:2; `packages.json`, the p2 `metadata-url`, Basic credentials from `COMPOSER_AUTH`) | against two hosted registries and two mirrors (one with an upstream credential) of a throwaway fake repository whose far package's archive sits on a second host (no Packagist traffic; the seeded `packagist` mirror is pointed at the fake for the run). Composer has no push protocol, so packages built with `composer archive` are uploaded through the admin API. `packages.json` and the lockfile's dist URLs are under `/composer/<slug>/`; the stored zip equals what `composer archive` made and the lock's shasum matches; a pinned lock installs on a clean Composer cache; a package depending on another hosted package resolves; a duplicate upload (same bytes, different bytes or another spelling of the version) is 409 with the original zip byte-identical; a dev branch uploaded again supersedes the earlier upload, which a lock still installs while `composer update` follows the new one; strict mode refuses an unreserved vendor until it is reserved; the repository routes refuse writes; the abandoned flag makes Composer warn (naming the replacement) while the package still installs, and clears again; an admin removal makes the pinned install fail on a clean cache, the version can never be uploaded again, and the restore route brings it back; a package whose every version is removed is an empty list and Composer does not fall through to the same name in the next repository; the same name in two hosted registries is independent; mirrors install with and without a credential (Authorization reaches the upstream's own host only when configured, never the second host an archive sits on, never the client's own token) and refuse uploads; a public name is refused until an override is recorded, and once a hosted registry uploads it every mirror answers 403 (`p2`, `~dev`, the cached dist, and the advisory route drops it) while the hosted registry still serves it; a 2 MiB upload is 413 (the stack sets 1 MiB limits) |
| `rpm` | dnf5 (fedora:latest), dnf4 and yum (rockylinux:9) | against three hosted registries (one with tenant signing) and two mirrors (one with an upstream credential) of a throwaway fake repository made by createrepo_c, whose far package is redirected to a second host (no public mirror traffic). Packages are built with rpmbuild in a fedora container, and every client runs in a fresh container with its own configuration and metadata cache. yum and dnf have no push protocol, so packages are uploaded through the admin API. Install by name and pinned, `dnf upgrade`, `repoquery` and `repoquery --location` (URLs under `/rpm/<slug>/`); the stored package equals what rpmbuild made, and HEAD and Range work; an rpm 6 package; a file dependency, a Requires and a Conflicts between hosted packages resolve in dnf5 and yum; a duplicate upload (same bytes, different bytes or another epoch) is 409 with the original unchanged; strict mode refuses an unreserved name until it is reserved; a package that obsoletes a name another registry reserves is accepted with a warning; the repository routes refuse writes; rpm has no yank, unlist or deprecate, so an admin removal is the only withdrawal: the file is a 404 at once, the metadata drops it, the pinned install fails until the restore route brings it back, and the version can never be uploaded again; with tenant signing the registry serves nothing until the tenant signs the pending `repomd.xml`, dnf5 installs under `repo_gpgcheck=1` (and refuses an unsigned repository), and after a removal the signed listing still names the package while its file is a 404; the same name in two hosted registries is independent and a name with every version removed does not fall through. Mirrors install with and without a credential (Authorization reaches the upstream's own host only when configured, never the host a package is redirected to, never the client's own token) and refuse uploads; a public name is refused until an override is recorded, and once a hosted registry uploads it every mirror answers 403 (a cached package included, in dnf5 and yum) while the mirror's metadata still lists it and the hosted registry serves it; a 2 MiB upload is 413 (the stack sets 1 MiB limits). Each run installs rpm-build and createrepo_c into a throwaway fedora container |
| `apt` | apt of Debian 12 (apt 2.6, gpgv) and Debian 13 (apt 3.0, sqv), each in a container that lives for the run | against five hosted registries (three with tenant signing) and three mirrors (one with an upstream credential, one of a flat repository) of a throwaway signed archive made by apt-ftparchive, whose far package is redirected to a second host (no Debian mirror traffic). Packages are built with dpkg-deb and signatures made with gpg in a tools image (`files/apt-tools.Dockerfile`, built on the first run, which needs network for it); kurra only sees public keys. apt has no push protocol, so packages are uploaded through the admin API. The tenant fetches the pending `Release`, signs it outside kurra and uploads `Release.gpg` and `InRelease`; apt updates and installs with the tenant key in `signed-by` (pinned, by name, upgrade, a dependency between hosted packages, an architecture-independent package on every declared architecture) and refuses a key kurra never registered, an unsigned repository and a registry that was never signed; with only `Release.gpg` apt falls back from `InRelease`; a second update is a `Hit`; `Release` says `Acquire-By-Hash`, apt fetches its indexes by hash and the index of the previous `Release` stays available by hash; a version superseded by a newer upload is still downloadable from the index apt already holds (a supersede is not a removal) while a fresh index no longer lists it; `Valid-Until` is set per registry and apt refuses a `Release` it considers expired; `Packages.diff` is a 404 and apt updates without it; there is no `Sources` index, so `apt-get source` finds nothing; a flat (`./`) line is refused by a hosted registry; pool files answer HEAD, `Range` and `If-None-Match`, and apt resumes a partial download with a `Range` request; `Release` has an `ETag` and `Last-Modified` and answers 304 to both validators, and a `Release` changed in the same second never answers 304 to the old date. Duplicate, other-bytes and older uploads are 409 with the original unchanged, `.udeb` and `.dsc` are 422, strict mode refuses an unreserved name until it is reserved, a mirror refuses an upload and an upload of 2 MiB is 413 (the stack sets 1 MiB limits). Mirrors install with the upstream's key in `signed-by` (and refuse another key), serve the upstream's signed bytes, cache a by-hash index after its hash is checked, send Authorization to the upstream's own host only when a credential is configured (never the host a package is redirected to, never the client's token), serve a flat upstream under a `./` line without the `./` reaching it, and answer 403 for a name a hosted registry uploaded, which stops an unpinned install while pinning the name to the hosted registry installs it without asking the mirror. A name a mirror already lists and has cached is refused on upload (409) until an administrator records an override, and the cached copy is a 403 afterwards. An administrator removes a package: its file is a 404 at once (GET and HEAD), an install from the index apt already holds fails on the download, a fresh index no longer lists it once the tenant signs the snapshot, the same version cannot be uploaded again, the same name in another registry is untouched, and restore brings it back (pinned install works again). Purge deletes the file for good, cannot be restored and can be repeated, and a removed package can never be uploaded again, so each run leaves uniquely named packages on the stack |
| `apk` | apk of Alpine 3.20 (apk-tools 2) and of the newest Alpine (apk-tools 3), each in a container that lives for the run | against three hosted registries (one with tenant signing, one never signed) and two mirrors (one with an upstream credential) of a throwaway signed Alpine repository served by a fake upstream (no Alpine mirror traffic). Packages are built with `abuild-tar` and signed with `abuild-sign`, the upstream index signed and the tenant's signature made with `openssl`, in a tools image (`files/apk-tools.Dockerfile`, built on the first run, which needs network for it); kurra only sees public keys. apk has no push protocol, so packages are uploaded through the admin API. The tenant fetches the pending `APKINDEX`, signs it outside kurra and uploads the signature; apk updates and installs with the tenant key in `/etc/apk/keys` and no `--allow-untrusted` (upgrade after the next signature, a dependency between hosted packages, a noarch package in every declared architecture) and refuses another key under the tenant's key name, no key and a registry that was never signed; an unsigned registry needs `--allow-untrusted`. Packages answer HEAD, `Range` and `If-None-Match`. Duplicate and other-bytes uploads are 409 with the original unchanged, an unsigned package, one signed by an unknown key and a file that is not an apk are 422, strict mode refuses an unreserved name until it is reserved, a mirror refuses an upload and an upload of 2 MiB is 413 (the stack sets 1 MiB limits). An administrator removes a package: its file is a 404 at once (GET and HEAD), an install from the index apk already holds fails on the download, a fresh index no longer lists it once the tenant signs the snapshot, the same version cannot be uploaded again, restore brings it back and purge deletes the file for good. Mirrors install with the upstream's key (and refuse another), relay the upstream's signed index byte for byte, fetch a package from the upstream once and then serve it from the cache, answer HEAD on a package with 405, send Authorization to the upstream only when a credential is configured (never the client's token), and answer 403 for a name a hosted registry uploaded. A removed package can never be uploaded again, so each run leaves uniquely named packages on the stack |
| `homebrew` | brew of `homebrew/brew` (4.6.20, Linux, the engine's architecture), in a container that lives for the run | against a homebrew mirror, with real ghcr.io and formulae.brew.sh behind the stack's fault proxy (`files/homebrew-fault-proxy.py`; the image is built with the test-only `homebrewfault` tag, which points the homebrew adapter at it). The client resolves ghcr.io, formulae.brew.sh and the bottle host to 127.0.0.1, so anything brew did not get through kurra fails. The suite waits for the seed job (within 5 minutes of the mirror) to serve the platform's signed metadata. brew installs a formula and one with a dependency with the four variables the console's snippet sets; a reinstall from a clean brew cache is served from kurra's cache (the proxy sees no bottle request). With ghcr.io answering every index with 503, the stored index and the cached bottle install twice in a row (the second while the backoff window is open); a bottle never cached does not install while ghcr.io fails it, nor through a dropped connection, and installs once ghcr.io recovers. A blocked formula is refused, and installs once cleared. A netrc file instead of the token variable installs, and no credential means no install (no fallback) |
| `delivery` | npm 10 (node:22), curl | redirect delivery when something goes wrong, against one hosted npm registry of the isolated stack (it restarts the stack's storage proxy, so it does not run against the dev stack). The 307 carries `Cache-Control: no-store` and a URL signed for the stack's presign TTL, and an install is metered as `bytes_redirected`. With the storage proxy stopped, the public-endpoint check reports it unreachable, npm fails in redirect mode and the same install works once the registry is switched to proxy. With a proxy that rewrites `Host`, the check reports `signature_mismatch`, the presigned URL is a 403 and npm fails. A URL used after the TTL is a 403, so is a `Range` request resuming on it, and asking kurra again gives a fresh URL the download resumes on, ending with the published bytes. A denylisted version answers 451 with no `Location` and storage is never contacted. The expiry checks wait out the stack's 60s TTL |

See [Delivery mode results](#delivery-mode-results) for what each ecosystem's
clients did with a redirect.

### Delivery mode results

Each ecosystem script runs its real clients against a mirror and a hosted
registry in both delivery modes (see
[`docs/delivery-mode.md`](../docs/delivery-mode.md)). In `proxy` mode the
storage proxy must see no request at all. In `redirect` mode kurra must answer
the artifact file with a `307` to `https://storage.local.kurra.dev/...`, the
client must fetch it there with no `Authorization` header, and the bytes must
hash to what was published (or to the upstream's file). Metadata, indexes and
unauthenticated requests are checked to stream or answer 401, never redirect.
Results of the last full run against the isolated stack:

| Ecosystem | Kind | Clients that followed the redirect without credentials | Notes |
|---|---|---|---|
| Docker / OCI | hosted, mirror | crane, skopeo, oras, podman, ctr (containerd), Docker 29 with the classic and with the containerd image store | Only blobs redirect; manifests and tag lists stream |
| Helm OCI | hosted | Helm 4, Helm 3 | The same registry's classic repository keeps streaming with the registry on redirect |
| Helm classic | hosted, mirror | none, by design | Proxy only: redirect is refused with 422, and with the tenant on redirect Helm 4 and Helm 3 still pull through kurra without touching storage |
| PyPI | hosted | pip, pip 22.1, uv, Poetry | `.metadata` and the index stream |
| PyPI | mirror | pip, uv, Poetry | |
| npm | hosted, mirror | npm 10, npm 11, pnpm 9, Yarn 4 | Yarn 1 would send its registry token to storage too, so kurra recognises it by its User-Agent and always streams to it: with the registry on redirect, Yarn 1 installs and storage sees no request |
| Maven | hosted | Maven 3.9 (default transport, preemptive auth, wagon transport), Gradle 8 | POMs, checksums and metadata stream |
| Maven | mirror | Maven 3.9 (default transport, preemptive auth), Gradle 8 | |
| NuGet | hosted, mirror | dotnet 8 | `.nuspec`, version lists and registration stream |
| Cargo | hosted, mirror | cargo | `config.json` and the index stream |
| Go | hosted, mirror | go (golang:latest and golang:1.26) | `.info`, `.mod` and the list stream |
| RubyGems | hosted, mirror | Bundler | `gem install` is not run against these registries (it needs the Marshal indexes kurra does not serve) |
| Composer | hosted, mirror | Composer 2 | |
| Terraform | hosted, mirror | terraform and OpenTofu, modules and providers | SHA256SUMS, its signature and version lists stream |
| apt | hosted | apt 2.6 (Debian 12), apt 3.0 (Debian 13) | `Release` and `InRelease` stream |
| apt | mirror | none in this run | The tenant's hosted registries uploaded packages, so the mirror has a deny list and streams every `.deb` (it reads each control file), as its capability says. The redirect of an apt mirror without a deny list is covered by the Go tests only |
| rpm | hosted, mirror | dnf5 (Fedora), dnf4 and yum (Rocky Linux 9) | `repomd.xml` streams |
| apk | hosted, mirror | none, by design | Proxy only: redirect is refused with 422, and with the tenant on redirect apk-tools 2 and 3 still install through kurra without touching storage |

Refusing a redirect from https kurra to plain http storage
(`mx_dlv_downgrade`, the public endpoint switched to `http://` for the check):
go and apt (2.6 and 3.0) refuse it with their own error and never reach
storage. The other clients were not checked for it; a public endpoint must be
https in production anyway.

The `delivery` suite covers the failure modes with npm 10: storage
unreachable (the install fails; switching the registry to proxy fixes it), a
proxy that rewrites `Host` (`signature_mismatch` in the public-endpoint check,
403 from storage, the install fails), a URL and a resumed `Range` used after
the presign TTL (403, and asking kurra again resumes the download), and a
denylisted version (451, no redirect, storage untouched).

Not covered here: Docker Hub and other public registries (no external
traffic), AWS S3 itself (the stack runs RustFS), and a Docker daemon on the
host pulling through the redirect (the matrix daemons run in containers that
resolve the storage host to the holder).

## Prerequisites

```sh
make dev-deps
make run
```

The Postgres data from `make dev-deps` persists in a docker volume across
restarts, so bootstrap (and its one-time admin token) only happens once.
If it already ran in a previous session, reset to a clean slate first:

```sh
make db-reset
```

A "Publish flow" section runs against the same `make run`/`make dev-up`
stack; no license or enterprise build is needed.

On first run against an empty database, the server logs the organization/tenant
it bootstrapped and writes the one-time admin token to a file (it never logs the
token itself):

```json
{"msg":"bootstrapped default organization/tenant ...", "organization_id":"...", "tenant_id":"...", "token_file":"...", "expires_at":"..."}
```

`make dev-up` mints an equivalent admin token and saves it to
`.dev-admin-token` at the repo root — `tests/scripts/lib.sh` defaults
`KURRA_TOKEN` from that file, so exporting it by hand is only needed if
you're driving a README's `curl` commands directly:

```sh
export KURRA_TOKEN=kurra_...
```

## Confirming a cache hit

Every ecosystem's README ends the same way: query usage before and after
the repeated request and watch `CacheHitCount` increase for that
ecosystem. `<tenant-id>` is the one printed at bootstrap.

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/usage
```

## Checking the EPSS sync by hand

Against a `make dev-up` stack (the sync is off there by default: set
`env.epssEnabled` in `deploy/kind/values.yaml`, or run it from the Jobs
admin), confirm the job ran, the table filled, and the API carries scores.
The database is the stack's Postgres pod; `psql` runs inside it.

```sh
export KUBECONFIG=deploy/kind/.work/kubeconfig
# one row, with the score date of the last applied feed and 0 failures
kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra \
  -c "SELECT score_date, row_count, last_success_at, consecutive_failures, last_error FROM epss_sync_state"
# about 395,000 rows
kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra -c "SELECT count(*) FROM epss_scores"
# advisories that resolve to a scored CVE carry "epss" and "worst_epss"
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  "https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/security/advisories" | jq '.meta, .data[0]'
```

To run it again on demand, use "run now" on `epss.sync` in the Jobs admin; to
re-apply the same day's file first reset the state as described in
`deploy/README.md`.

## Checking the KEV sync by hand

Against a `make dev-up` stack (the sync is off there by default: set
`env.kevEnabled` in `deploy/kind/values.yaml`, or run it from the Jobs
admin), confirm the job ran, the table filled, and the API carries entries.

```sh
export KUBECONFIG=deploy/kind/.work/kubeconfig
# one row: the catalogue's release time, its size, and no error
kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra \
  -c "SELECT date_released, row_count, last_success_at, last_error FROM kev_sync_state"
# about 1,750 rows
kubectl -n kurra-deps exec deploy/postgres -- psql -U kurra -d kurra -c "SELECT count(*) FROM kev_entries"
# an advisory whose CVE is on the catalogue carries "kev" (artifact detail) or
# "worst_kev" and "kev_count" (this list), and the meta carries "kev_as_of"
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  "https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/security/advisories" | jq '.meta, .data[] | select(.worst_kev)'
```

A real case needs no seeding once the OSV import has finished: `jquery@3.4.0`
from the npm mirror has an advisory (GHSA-jpcq-cgw6-v4j6) whose CVE
(CVE-2020-11023) is on the catalogue, so its row has `kev_count` 1.

For what the live catalogue cannot give (a ransomware-linked entry, several
entries on one advisory, an entry with no due date), seed a row with the sync
**off**: a seeded CVE that an advisory carries is by definition not on the live
catalogue, so the next run would delete it. Start the stack with
`KURRA_KEV_ENABLED=false`, then:

```sql
INSERT INTO kev_entries (cve_id, vendor_project, product, vulnerability_name, required_action, date_added, known_ransomware)
VALUES ('CVE-2020-11023', 'Seed', 'Seed', 'Seeded entry', 'Apply updates.', '2025-01-23', true)
ON CONFLICT (cve_id) DO UPDATE SET known_ransomware = true;
-- The API omits every KEV field until a catalogue has been applied, so give the
-- state row a release date. The old date matters: a date of now() would make
-- the real catalogue look older once the sync is re-enabled, and the seeded
-- row would never be removed.
UPDATE kev_sync_state SET date_released = '2000-01-01', row_count = 1, last_success_at = now();
```

Re-enabling the sync replaces the seed on its first run.
