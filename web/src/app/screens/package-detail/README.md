# Package detail pane

The right-hand side of the Packages page once a package is selected. The seam with the list is described in
`../package-browser/README.md` ("The detail seam").

## Conventions

- **Version** is the real version everywhere (picker labels, selected value, header). `format.ts` `rowVersion` uses the
  API's `version` when present, else parses npm tarballs and PyPI filenames. The filename lives in the Path row, never
  in the Version field.
- **A link with a version and no file** (the security advisories list links this way) opens that version's most recently
  cached file: the hook fills in the path from the versions list once it has loaded. A version nothing cached reads
  "Nothing cached for this selection".
- **Decisions** are Allowed and Blocked. Manual decisions are set only from the header's Actions menu:
  "Block version" ("package" when the row records no version, so the decision covers every version) opens a modal
  dialog with an optional Reason textarea (`governance-actions.tsx`); Block is the danger action. A package that an
  automatic check blocks offers "Add exception", a dialog with a required Reason that posts an `allow` override
  covering every check. A manual block offers "Clear manual decision" behind a confirm dialog. Entries stay visible but
  unavailable, with the reason, without `governance:write` or the plan. Which entries exist is `governance-entries.ts`.
  The plan is the organization's (`entitlements:read`, an organization key) or else the tenant's view
  (`GET /tenants/{t}/entitlements`, `tenants:read`); with neither it is unknown and nothing is marked locked (`entitled()` in
  `use-package-detail.ts`): the server decides.
- **Header** never prints the version: the Version drop-down (`VersionRow`) is the one place it is shown, and it is
  always rendered, as a combobox with a single option when only one version exists (tags for images). The subtitle is
  the ecosystem name, then, for a package on a well-known registry, a "View on <registry>" link. The ecosystem tile is
  the `lg` (32px) tile stretched to the height of the title and subtitle lines and 40px wide from a 480px pane (32 below).
- **Actions menu glyphs** are one per entry (`governance-entries.ts`): Block `octagon-stop`, Add exception `plus`,
  Clear manual decision `undo` ("back to the automatic rules"). Decision glyphs stay reserved to the decision pill (ICN-07).
- **Upstream provenance.** The API returns `upstream {id?, name, host, well_known}` on the artifact summary and detail.
  `well_known` is decided server-side (`internal/api/artifact_upstream.go`): an ecosystem with one built-in registry
  (npm, PyPI, Maven Central, crates.io, NuGet, the Go module proxy, RubyGems, Terraform) reports that registry when the cached row
  names no mirror (no `id`); a cached row that names a **mirror registry** (the old tenant upstream rows and the
  `npm_upstream_url` setting are gone: every upstream is a mirror) reports it with the registry id, well-known only when
  its host is a public registry the server recognises (Docker Hub, GHCR, Quay, Packagist), otherwise a custom upstream
  shown by its configured name. No `upstream` field means unknown.
  `upstream-source.ts` holds the tested per-ecosystem package-page URL builder (`sourcePackageUrl`; no link for
  unknown ecosystems, custom upstreams or a missing upstream) and the mirror link (`upstreamConfigUrl`: any upstream with an id).
  The header link and the Cached (Summary for multi-file, Cached for the rest) section's "Upstream" row open the
  registry page in a new tab (`rel=noopener`, external-link icon). The row always states the source: registry name and
  host, the custom upstream's name and host, or "Not recorded". A mirror links to its page in this app by a
  plain anchor (`/dashboard/registry/mirrors?mirror=<id>`, the Mirrors page with that mirror's drawer open); a
  well-known mirror (a Docker Hub mirror) keeps its package-page link and gets an extra "Mirror" link beside it.
- **Per-file downloads.** Every row of the Platforms/Files tables (and the Terraform SHASUMS/signature list) has its own
  icon button "Download <filename>" (`RowDownloadButton`, the table's `actions` column). It mints a presigned URL for
  that row's version and path (`artifacts/download`) and opens it in a new tab, so nothing is buffered in memory; the
  button shows busy while its own request runs. The Actions menu's Download still acts on the selected row. The URL is
  the storage's own presigned one, except when the tenant's bucket has no public endpoint, where a browser may not reach
  the address Kurra dials: the answer's `url` is then the same request with `stream=true`, which Kurra serves as an
  attachment after the same checks. A failed request's toast ends with the server's reason.
- **Sidebar facts** use the full width of the column: side by side with the main column (pane 960px and up) each row
  is label over value, otherwise the usual inline row. Long values (hashes, paths, digests) go through `FitText`:
  the head takes all the room there is and is cut in the middle only when it runs out, the tail always stays, and the
  whole value stays in the DOM and in a tooltip when cut. Do not use `truncate="middle"` of `description-list` here:
  it shortens to 19 characters whatever the room. An image's or bottle's **SBOM** is the sidebar's last section, under
  the checksums.
- **Manual decision** chip appears only when `governance.source === "manual"` (a stored manual decision). Automatic
  decisions get "Automatic decision"; the default allow gets no chip.
- **Trust** is the first section of the main column for every ecosystem. It holds no controls. Its Governance row appears only for a blocked package and shows the
  recorded reason (the API carries no who/when). It shows a decision pill on a row only when that row's decision differs from the header decision. With nothing
  to verify, signature verification is one muted row in Trust; the Signature card appears only for real data
  (Terraform GPG).
- **Upstream verification** is one Trust row, `RegistrySignatureRow`, driven by the API's `registry_signature` and
  written without reference to any ecosystem: the server includes the field for a mirror whose upstream publishes
  something a file can be checked against, so a registry that gains it gets the row with no change here. The field's
  `scheme` says what was compared and so how the row reads: `signature` (a signature over the registry's metadata, npm)
  is "Registry signature"; `checksum_database` (the file's hash against a signed public log, Go) is
  "Checksum database", a hash mismatch badge rather than "Invalid", and never "Unsigned" (a version the log does not list
  is "Unverified"). It takes the place of the muted
  "no signature" line. The state (verified, unsigned, invalid, unverifiable, not applicable, not recorded) is shown to
  everyone with `artifacts:read`; only enforcing it is the `registry_signatures` plan feature, so without the plan the
  row says what was found and adds a lock footnote instead of hiding. `policy`, `blocked` and `pending` need
  `governance:read`. The page reads only what was kept when the file was cached, so it works with the upstream down.
  A refused version also appears on Blocked packages under the Upstream verification gate.
- **A verified row is one sentence**: no signing key and no policy sentence. The policy shows only on a row that did not
  verify or that blocks, where it explains the outcome. A hosted registry's file is the exception for the key: it was
  signed with one of the tenant's own keys, so the row names it (and links it for a registry admin).
- **Build attestation** (`scheme: attestation`) is a Trust row in plain words: it says the file is attested and, like
  the checksum database, has no box naming the publisher. Who built it, and how, is the Provenance panel. For an
  ecosystem whose attestation is its only check (PyPI, RubyGems, OCI) the attestation is `registry_signature`; npm has
  it as a second record, `upstream_attestation`, beside a real registry signature. The API never repeats one record
  under both names, so the Trust ledger shows one attestation row per file. An OCI image's attestation is a keyless
  Sigstore bundle about it or its index: a cosign signature, or SLSA build provenance (GitHub's attest-build-provenance,
  `cosign attest`); the Provenance panel's Attestation card names which ("SLSA provenance v1").
- **Provenance** is the last `Section` of the main column, driven by the `provenance` object on that attestation record
  (`provenance.tsx`, with `provenance-facts.ts` choosing the record and naming platforms, runners and statements). It
  is absent unless an attestation **verified** and its certificate names the build, so a file with none shows no
  panel. It is a flow of up to three cards in an ordered list, each shown only if it has a row: Source (repository,
  ref, commit), then Build (platform, workflow, trigger, runner, run), then Attestation (type, when it was signed,
  transparency log entry), joined by a connector (`chevron-right`, "next"). The cards sit in a row once the panel itself
  is 640px wide (a container query on the panel, not the pane, since the sidebar takes a share of the pane from 1100px)
  and stack below that with the connectors pointing down; long paths wrap at their slashes. Values come
  from the signer's certificate and are shown as text; a link is made only from an `https` URL (`httpsHref`), and the
  commit and workflow links exist only for GitHub, the one host whose URL layout the server knows. It is read from what
  was cached, so a file verified before provenance was kept shows no panel until it is verified again. The build
  provenance of a file published to a hosted npm, PyPI or Maven registry (`attestations`, kind `slsa_provenance`) is
  still the Trust row, not this panel.
- **Build provenance** is the Trust row for a file published to a hosted npm, PyPI or Maven registry (the pane's ids
  `npm-published`, `pypi-published` and `maven-published`, which also take their own ecosystem's tile and name; the
  API names them by ecosystem plus `hosted`). Those
  registries check a Sigstore bundle at publish, and the row reports the outcome: verified (the repository, builder,
  ref, workflow and trust root), failed (the reason, then the identity the bundle stated, worded as not verified and
  read from `attestations.claimed`, which is absent when the bundle stated none), or none supplied. It is locked
  without the `slsa_provenance` plan feature, and absent for every other ecosystem. A file with several attestations
  shows the newest recorded one.
- **Build info** (`build-info.tsx`) is a `Section` after Layers for a Docker image pulled through a mirror (never a chart
  or a hosted image), for the platform the page shows. It reads `GET /oci-images/build-info` once the manifest has loaded
  (until then the page does not know whether the digest is an index's), shows the entry of the mirror that read the
  provenance when several did, and is absent when no mirror recorded the image. Everything in it is the upstream's word:
  the description names the host and says the provenance is unsigned, so Kurra checks it belongs to this image
  (digests, and the statement's subject) but not who wrote it; with no provenance read it says the annotations are
  unsigned. It never says "verified", the page's word for a signature that was checked (Trust, Provenance). Three blocks, each framed the same way: the facts (base image
  from the image's annotations, source, revision, Dockerfile path, builder, statement type), then "Pulled into the
  build", a sub-heading with one line of explanation over a bordered, sortable table of the build's inputs (Input,
  Role, Platform, Digest), then the Dockerfile itself (`CodeBlock` labelled with its path in the repository, docker
  highlighting, line numbers), under a line that says how it differs from Layers: Layers is the image's own config
  history (the final stage's steps, after the base image's, commands as run), the Dockerfile is the source the build
  read (every stage, comments and arguments as written), so the two rarely match line for line. An input's Role
  is named only when something says it (`materialRole`): "Dockerfile syntax" for the BuildKit frontend, "Base image"
  for the input pinned to the digest the annotations name as the base (the provenance never says which input is the
  base: a multi-stage build lists every stage's), "Source repository" for a git input; any other input shows a dash.
  A state other than `fetched` is one muted line saying why, and the annotations still show. Links only for https URLs
  (`httpsHref`). When the image also has signed provenance that verified (the Provenance panel shows), the panel opens
  with a success note linking to it, since everything else in it is unsigned.
- Every section, sidebar or main, is a `Section` (Panel with a header strip).

## Advisories and exploit likelihood

- **Vulnerability `checked_at`** is the cache entry's check time for npm but `time.Now()` for OSV ecosystems. Only the
  empty state shows it ("No known advisories as of <time>"); the Advisories heading does not. It says nothing about how
  fresh the OSV data is; `osv_checked_at` does (the newest sync activity of the ecosystem), and this page does not show
  it either.
- **Exploit likelihood** (EPSS) is an optional `epss` on each advisory: the highest-probability reading among the
  advisory's CVEs, with a server-decided `tier` on a five-level scale (Very high 90% or more, High 50-89%, Moderate 20-49%,
  Low 5-19%, Very low under 5%); the range is always shown with the name. The table has a sortable "Exploit likelihood" column; an advisory with no
  CVE or no score reads "No EPSS score" (never 0%) and stays last whichever way the column is sorted. The default sort is
  still severity. The percent shown is clamped into the tier's own range (`web/src/lib/epss.ts`), so it cannot contradict the
  tier. The Advisory check row adds a hedged count ("N advisories with a high exploit-likelihood score") when matched
  advisories are in the top two tiers (50% and up); the score is per CVE, not per package version.
- **Advisory check without a result** says why from `advisory_check` (the tenant's policy, sent only with
  `governance:read`): blocking off for the tenant, in which case a stored verdict is ignored because it was never
  checked against a threshold, or a version cached since the last periodic pass. Without `advisory_check` it falls back to
  "Kurra hasn't evaluated this exact version yet." Its Skipped pill keeps the neutral colour and gains a warning glyph,
  with "N known advisories affect this version" and a link to the panel, when the version has advisories.
- **No source line** under the advisories table: when the EPSS, KEV and advisory data were last updated is not for the
  people reading this page. The security advisories list keeps that line (`EpssFooter`).
- **Advisories table columns**, in order: ID (176px, a GHSA id on one line), Severity, Advisory, Exploit signals. The
  severity filter (All and a count per level) sits in the panel heading, where nothing else competes for the space.
- **Known exploited (CISA KEV)** is an optional `kev` on each advisory: the catalogue entries for its CVEs, ransomware-linked
  first and then the earliest listed, at most five. An advisory with one shows a "Known exploited (CISA)" badge (a filled badge
  with a flame glyph, apart from every tinted pill; "+N" counts further entries) in the same column as the likelihood pill, which
  is named "Exploit signals". The column ranks every advisory with an entry above every likelihood tier, ransomware-linked ones
  first, and keeps an advisory with neither signal last whichever way it is sorted (`kevScore` in `web/src/lib/kev.ts`). Absence
  renders nothing: the catalogue is a floor, so there is no "Not on KEV" badge. Under the table a "Known exploited (CISA)" section
  gives each such advisory's facts in CISA's own words (what it is, when CISA listed it, "Required action (CISA)", CISA's due date
  for US federal agencies, the ransomware flag) and its catalogue links, shown only as https links with their host. The Advisory
  check row adds "N advisories have CVEs on CISA's Known Exploited Vulnerabilities list" for the matched advisories, and a CVE on
  the list makes the priority line "Patch first" whatever the severity or score. The match is by CVE id, so an advisory with no
  CVE id cannot be matched.
