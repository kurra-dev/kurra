# Package detail pane

The right-hand side of the Packages page once a package is selected. The seam with the list is described in
`../package-browser/README.md` ("The detail seam").

## Conventions

- **Version** is the real version everywhere (picker labels, selected value, header). `format.ts` `rowVersion` uses the
  API's `version` when present, else parses npm tarballs and PyPI filenames. The filename lives in the Path row, never
  in the Version field.
- **Verdict vocabulary** is Allowed / Quarantined / Blocked. Governance acts only from the header's Actions menu:
  "Quarantine version…" and "Block version…" ("package" when the row records no version, so the decision covers every
  version) open a modal dialog with an optional Reason textarea (`governance-actions.tsx`). Block is the danger
  action; Quarantine is the dialog's primary. A decided package's menu offers "Escalate to block…" (quarantine) and
  "Clear override…" (manual) instead, each behind a confirm dialog. Entries stay visible but unavailable, with the
  reason, without `governance:write` or the entitlement. Which entries exist is `governance-entries.ts`.
- **Header** shows the version once, in the subtitle after the ecosystem. The Version row below it drops a lone item
  that only repeats it (`VersionRow` `headerVersion`); it stays for two or more versions. The ecosystem tile is the
  `lg` (32px) tile stretched to the height of the title and subtitle lines and 40px wide from a 480px pane (32 below).
- **Sidebar facts** use the full width of the column: side by side with the main column (pane 960px and up) each row
  is label over value, otherwise the usual inline row. Long values (hashes, paths, digests) go through `FitText`:
  the head takes all the room there is and is cut in the middle only when it runs out, the tail always stays, and the
  whole value stays in the DOM and in a tooltip when cut. Do not use `truncate="middle"` of `description-list` here:
  it shortens to 19 characters whatever the room.
- **Manual override** chip appears only when `governance.source === "manual"` (a stored override). Automated decisions
  get "Automated"; the default allow gets no chip.
- **Trust** holds no controls. Its Governance row appears only for a blocked or quarantined package and shows the
  recorded reason (the API carries no who/when). It shows a verdict pill on a row only when that row's decision differs from the header verdict. With nothing
  to verify, signature verification is one muted row in Trust; the Signature card appears only for real data
  (Terraform GPG).
- Every section, sidebar or main, is a `Section` (Panel with a header strip).

## Backend needed

- **Upstream registry of a cached artifact.** Neither `ArtifactSummary` nor `ArtifactDetail` (`internal/api/artifacts.go`)
  carries the upstream it came from, so the header cannot show a provenance line. Needed: an `upstream` (name, and ideally
  host) field on `artifactSummary`/`artifactDetail`, populated from the row's `UpstreamID`. The list filter already
  accepts `upstream:`.
- **Vulnerability `checked_at`** is the cache entry's check time for npm but `time.Now()` for OSV ecosystems, so the
  label says "Advisories last checked". A stable evaluation time for OSV would make it meaningful there.
