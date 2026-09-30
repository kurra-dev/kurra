# Package detail pane

The right-hand side of the Packages page once a package is selected. The seam with the list is described in
`../package-browser/README.md` ("The detail seam").

## Conventions

- **Version** is the real version everywhere (picker labels, selected value, header). `format.ts` `rowVersion` uses the
  API's `version` when present, else parses npm tarballs and PyPI filenames. The filename lives in the Path row, never
  in the Version field.
- **Verdict vocabulary** is Allowed / Quarantined / Blocked. Actions are "Quarantine version" and "Block version"
  ("package" when the row records no version, so the decision covers every version). Block keeps the danger style and a
  confirm dialog; Quarantine is a plain secondary button.
- **Manual override** chip appears only when `governance.source === "manual"` (a stored override). Automated decisions
  get "Automated"; the default allow gets no chip.
- **Trust** shows a verdict pill on a row only when that row's decision differs from the header verdict. With nothing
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
