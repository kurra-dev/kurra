# Package detail pane

The right-hand side of the Packages page once a package is selected. The seam with the list is described in
`../package-browser/README.md` ("The detail seam").

## Conventions

- **Version** is the real version everywhere (picker labels, selected value, header). `format.ts` `rowVersion` uses the
  API's `version` when present, else parses npm tarballs and PyPI filenames. The filename lives in the Path row, never
  in the Version field.
- **Decisions** are Allowed, Quarantined and Blocked. Manual decisions are set only from the header's Actions menu:
  "Quarantine version" and "Block version" ("package" when the row records no version, so the decision covers every
  version) open a modal dialog with an optional Reason textarea (`governance-actions.tsx`). Block is the danger
  action; Quarantine is the dialog's primary. A quarantined package's menu offers "Block version" (or "Block package")
  and, when the decision is manual, "Clear manual decision", each behind a confirm dialog. Entries stay visible but
  unavailable, with the reason, without `governance:write` or the plan. Which entries exist is `governance-entries.ts`.
  The plan is the organization's (`entitlements:read`, an organization key) or else the tenant's view
  (`GET /tenants/{t}/entitlements`, `tenants:read`); with neither it is unknown and nothing is marked locked (`entitled()` in
  `use-package-detail.ts`): the server decides.
- **Header** never prints the version: the Version drop-down (`VersionRow`) is the one place it is shown, and it is
  always rendered, as a combobox with a single option when only one version exists (tags for images). The subtitle is
  the ecosystem name, then, for a package on a well-known registry, a "View on <registry>" link. The ecosystem tile is
  the `lg` (32px) tile stretched to the height of the title and subtitle lines and 40px wide from a 480px pane (32 below).
- **Actions menu glyphs** are one per entry (`governance-entries.ts`): Quarantine `attention` (pause, the quarantine
  decision's own shape), Block `octagon-stop`, Block on a quarantined package `warning`, Clear manual decision `undo`
  ("back to the automatic rules"). Decision glyphs stay reserved to the decision pill (ICN-07).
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
  plain anchor (`/dashboard-new/registry/mirrors?mirror=<id>`, the Mirrors page with that mirror's drawer open); a
  well-known mirror (a Docker Hub mirror) keeps its package-page link and gets an extra "Mirror" link beside it.
- **Per-file downloads.** Every row of the Platforms/Files tables (and the Terraform SHASUMS/signature list) has its own
  icon button "Download <filename>" (`RowDownloadButton`, the table's `actions` column). It mints a presigned URL for
  that row's version and path (`artifacts/download`) and opens it in a new tab, so nothing is buffered in memory; the
  button shows busy while its own request runs. The Actions menu's Download still acts on the selected row.
- **Sidebar facts** use the full width of the column: side by side with the main column (pane 960px and up) each row
  is label over value, otherwise the usual inline row. Long values (hashes, paths, digests) go through `FitText`:
  the head takes all the room there is and is cut in the middle only when it runs out, the tail always stays, and the
  whole value stays in the DOM and in a tooltip when cut. Do not use `truncate="middle"` of `description-list` here:
  it shortens to 19 characters whatever the room.
- **Manual decision** chip appears only when `governance.source === "manual"` (a stored manual decision). Automatic
  decisions get "Automatic decision"; the default allow gets no chip.
- **Trust** holds no controls. Its Governance row appears only for a blocked or quarantined package and shows the
  recorded reason (the API carries no who/when). It shows a decision pill on a row only when that row's decision differs from the header decision. With nothing
  to verify, signature verification is one muted row in Trust; the Signature card appears only for real data
  (Terraform GPG).
- Every section, sidebar or main, is a `Section` (Panel with a header strip).

## Backend needed

- **Vulnerability `checked_at`** is the cache entry's check time for npm but `time.Now()` for OSV ecosystems, so the
  label says "Advisories last checked". A stable evaluation time for OSV would make it meaningful there.
