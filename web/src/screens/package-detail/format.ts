import { cn } from "@/lib/utils";
import type { ArtifactSummary, OCIManifestEntry } from "@/lib/types";

// Ecosystems whose cached rows are docker/helm-style digest-addressed
// manifests/blobs (see manifestDigestOf) — share the same "only sha256
// matters" Metadata card and a Layers/Chart-contents table instead of the
// generic single-checksum-set card.
export const OCI_ECOSYSTEMS = new Set(["docker", "helm"]);

// Ecosystems that already cache more than one file per version under a
// real, correctly-set Version (registry.Artifact.Version) — terraform's
// per-platform archives, maven's jar/sources/javadoc/pom, go's info/mod/
// zip triple. These get a Files/Platforms table showing every cached row
// for the selected version at once instead of hiding all but one behind
// the Platform selector. PyPI belongs here in spirit (npm/pypi/docker/
// helm never set Version at all) but needs its own client-side grouping
// reconstruction first — handled separately, see parsePyPIFilename.
export const MULTI_FILE_ECOSYSTEMS = new Set(["terraform", "maven", "go"]);

// manifestPathPrefix is how a manifest row's Path is always shaped — see
// registry.Artifact.Path's doc — and is also the synthetic Path this
// screen builds for a tag selection, which has no cached_artifacts row
// of its own to read a real Path from (see manifestDigestOf's doc).
export const manifestPathPrefix = "manifests/";

// manifestDigestOf returns path's digest when it's a manifest row
// ("manifests/sha256:…"), else "". Used both to detect "is the current
// selection a container/Helm image" and to drive the Layers panel's
// lookup — a manifest's structure is addressed by digest, not by the
// tag a user happened to pick it through.
export function manifestDigestOf(path: string | undefined): string {
  return path?.startsWith(manifestPathPrefix) ? path.slice(manifestPathPrefix.length) : "";
}

// helmChartContentLabel names a Helm chart's Chart contents row the way
// PackageDetailHelm.dc.html does — a chart has exactly two layers, its
// config blob and its one content layer (see HelmMechanicsBanner) —
// falling back to the raw role for anything else so this stays a no-op
// for docker's Role column, which never calls it.
export function helmChartContentLabel(role: OCIManifestEntry["role"]): string {
  switch (role) {
    case "layer":
      return "Chart archive";
    case "config":
      return "Chart config";
    default:
      return role;
  }
}

export const GOVERNANCE_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "warning",
} as const;

// Same decision vocabulary as Governance, since both wrap policy.Verdict
// server-side — but see the Reputation panel below for why it's a
// separate, read-only card rather than GovernanceStatus reused.
export const REPUTATION_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "warning",
} as const;

// npm's own five-tier advisory severity vocabulary, mapped onto Badge's
// four variants (no dedicated "warning" variant exists) — critical/high
// read as dangerous, moderate as worth a second look (outline), low/info
// as the least alarming (default). Used by both the Vulnerabilities
// card and the Security advisories screen's worst-severity column, so
// the same advisory always reads the same color everywhere.
export const SEVERITY_BADGE_VARIANT = {
  critical: "danger",
  high: "danger",
  moderate: "outline",
  low: "default",
  info: "default",
} as const;

// selectionKey/parseSelectionKey pack a version+path pair into the single
// string value Radix's Select needs — version alone isn't a unique row
// identity. Terraform's adapter is the sharpest example of why: its
// Artifact.Path is the whole opaque upstream download URL, one per OS/
// arch, so "hashicorp/random" v3.9.0 can have several cached rows that
// all share the version string but differ by path and platform (see
// internal/registry/registry.go's Artifact.Platform doc). Selecting by
// version text alone and always looking up path "" — what this screen
// did before this fix — 404s the moment a real row's path isn't empty.
// "\x1f" (unit separator) matches internal/catalog/postgres's own cursor
// encoding, chosen for the same reason: vanishingly unlikely to appear in
// either a version string or an upstream URL.
export function selectionKey(version: string, path: string): string {
  return version + "\x1f" + path;
}

export function parseSelectionKey(key: string): { version: string; path: string } {
  const [version, path = ""] = key.split("\x1f");
  return { version: version ?? "", path };
}

// groupKey is what the Version selector actually groups/identifies rows
// by: the real version when the ecosystem sets one, falling back to path
// when it doesn't. npm/PyPI/docker/helm never set Version at all
// (registry.Artifact.Version's doc — a real cached row's version is
// legitimately "" for these), so grouping by the raw version string
// collapsed every one of a repo's manifests/blobs into one blank entry;
// path is always the real distinguishing identity there (a manifest or
// blob digest). Every ecosystem that does set a real version (nuget,
// maven, cargo, go modules, Terraform) is completely unaffected — this
// only changes behavior when version is already empty.
export function groupKey(v: { version: string; path: string }): string {
  return v.version || v.path;
}

// distinctVersions collapses versionList (one row per cached
// ecosystem/name/version/path) down to one entry per groupKey, keeping
// each group's first (most-recently-cached) row — that's what the
// Version selector offers; picking among rows that share a group is the
// Platform selector's job below. Exported (along with its siblings) so
// this selection logic is unit-testable without driving a real Radix
// Select open/close in jsdom, which needs more DOM shims than it's
// worth chasing in a test.
export function distinctVersions(list: ArtifactSummary[]): ArtifactSummary[] {
  const seen = new Set<string>();
  const out: ArtifactSummary[] = [];
  for (const v of list) {
    const key = groupKey(v);
    if (!seen.has(key)) {
      seen.add(key);
      out.push(v);
    }
  }
  return out;
}

// rowsForVersion's `version` argument is really a groupKey (see above) —
// callers passing a real, non-empty version string get exactly the same
// result either way, since groupKey only ever falls back to path when
// version is empty.
export function rowsForVersion(list: ArtifactSummary[], version: string): ArtifactSummary[] {
  return list.filter((v) => groupKey(v) === version);
}

// platformLabel prefers the real platform value the backend now records
// (see registry.Artifact.Platform's doc) and only falls back to guessing
// a filename out of path for rows cached before that existed. Doubles as
// the Version selector's own label fallback for a blank version (see
// versionLabel) — the same "last path segment, else the raw path" guess
// reads just as sensibly there (a digest, a tarball filename) as it does
// for an actual platform archive name.
// lastPathSegment is the filename/leaf a path ends in — the same "last
// segment, else the raw path" extraction platformLabel already did
// inline, pulled out so the multi-file tables (Filename/File columns)
// below can reuse it without a platform label's ecosystem-specific
// fallback logic.
export function lastPathSegment(path: string): string {
  const segments = path.split("/").filter(Boolean);
  return segments[segments.length - 1] || path;
}

export function platformLabel(v: ArtifactSummary): string {
  if (v.platform) return v.platform;
  return lastPathSegment(v.path) || "(unspecified)";
}

// mavenClassifier reads a jar/pom's classifier straight off its filename
// — internal/api/maven.go's adapter sets a real Version already, so
// unlike PyPI there's no grouping bug to route around, just a filename to
// label (gson-2.10.1-sources.jar → "sources", gson-2.10.1.pom → "pom").
export function mavenClassifier(path: string): "sources" | "javadoc" | "pom" | "none" {
  const filename = lastPathSegment(path);
  if (filename.endsWith(".pom")) return "pom";
  if (filename.endsWith("-sources.jar")) return "sources";
  if (filename.endsWith("-javadoc.jar")) return "javadoc";
  return "none";
}

// goFileRole labels one of the module proxy protocol's fixed three rows
// (docs/go/api.md) — internal/api/gomod.go sets Path to literally "info"/
// "mod"/"zip", nothing to parse.
export function goFileRole(path: string): string {
  switch (path) {
    case "info":
      return "Version metadata (JSON)";
    case "mod":
      return "go.mod contents";
    case "zip":
      return "Module source archive";
    default:
      return path;
  }
}

// parsePyPIFilename reconstructs a PyPI-cached file's version (and, for a
// wheel, its python/abi/platform tag) from its filename — a client-side
// workaround, not a fix: internal/api/pypi.go never sets
// registry.Artifact.Version, so every cached file's real Version is "",
// and the generic version selector's path-fallback grouping
// (see groupKey) shows one raw hash-path "version" per file instead of
// one entry per release. See PackageDetailPyPI.dc.html's "Grouping gap"
// card for the same diagnosis — the real fix belongs in the adapter, not
// here. Best-effort: a package name containing a run of characters that
// also looks like a version-ish token can still mis-split; good enough
// for a detail-page display, not a source of truth.
//
// The name/version boundary is matched with a PEP 503-loose pattern (the
// package name with each run of -_. treated as interchangeable,
// case-insensitively) rather than normalizing the whole filename first —
// normalizing would collapse a real version's dots ("1.26.4") into
// dashes right along with the name's, corrupting it before it's even
// split out.
export function parsePyPIFilename(
  pkgName: string,
  filename: string,
): { version: string; type: "sdist" | "wheel" | "other"; tag: string } {
  let type: "sdist" | "wheel" | "other" = "other";
  let stem = filename;
  if (filename.endsWith(".whl")) {
    type = "wheel";
    stem = filename.slice(0, -".whl".length);
  } else if (filename.endsWith(".tar.gz")) {
    type = "sdist";
    stem = filename.slice(0, -".tar.gz".length);
  } else if (filename.endsWith(".zip")) {
    type = "sdist";
    stem = filename.slice(0, -".zip".length);
  } else {
    return { version: "", type, tag: "" };
  }

  const escapedName = pkgName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const namePattern = escapedName.replace(/[-_.]+/g, "[-_.]+");
  const match = stem.match(new RegExp(`^${namePattern}[-_.]+(.+)$`, "i"));
  if (!match) return { version: "", type, tag: "" };

  const parts = (match[1] ?? "").split("-");
  const version = parts[0] ?? "";
  const tag = type === "wheel" ? parts.slice(1).join("-") : "";
  return { version, type, tag };
}

// displayPath strips a leading "http://"/"https://" for the Metadata
// card's Path field. Terraform's Path is the full opaque upstream
// download URL (see registry.Artifact.Path's doc) — the scheme is dead
// weight for a human scanning the field, and every other ecosystem's
// Path (a filename, a manifest/blob digest) never had one to strip
// anyway. Display-only: the underlying path value used for version
// selection/lookup (selectionKey, groupKey, the artifact query itself)
// is never touched.
export function displayPath(path: string): string {
  return path.replace(/^https?:\/\//, "");
}

// versionLabel is what the Version selector displays — the real version
// when there is one, never a blank string.
export function versionLabel(v: ArtifactSummary): string {
  return v.version || platformLabel(v);
}

// npmVersionFromFilename recovers a cached npm tarball's real semver from
// its filename — internal/api/npm.go never sets registry.Artifact.Version
// (npm rows are grouped by path, not a real Version field — see
// groupKey's doc), but every npm tarball is named "<name>-<version>.tgz"
// by protocol (scoped packages drop the "@scope/" prefix from the
// filename), so the version is recoverable losslessly here, unlike
// PyPI's ambiguous filenames (see parsePyPIFilename). Used only to build
// a real, pinned installCommand below — every other use of an npm row's
// version already goes through groupKey/versionLabel's path fallback and
// has no need for a real semver string.
export function npmVersionFromFilename(pkgName: string, filename: string): string {
  const stem = filename.endsWith(".tgz") ? filename.slice(0, -".tgz".length) : filename;
  const shortName = pkgName.includes("/") ? pkgName.slice(pkgName.lastIndexOf("/") + 1) : pkgName;
  const prefix = `${shortName}-`;
  return stem.startsWith(prefix) ? stem.slice(prefix.length) : "";
}

// installCommand is the one-line CLI a developer would run to pull this
// exact version through kurra — shown behind the Actions menu's "Copy
// install command" item (PackageMoreActionsOpen.dc.html). Returns
// undefined for an ecosystem with no single-line client equivalent
// (terraform is declared in a provider block, not installed via a CLI
// verb; maven/helm resolve through repository config, not a one-shot
// command) — the menu hides the item entirely rather than showing a
// command that isn't really how that ecosystem is used.
export function installCommand(
  ecosystem: string,
  name: string,
  version: string,
): string | undefined {
  switch (ecosystem) {
    case "npm":
      return version ? `npm install ${name}@${version}` : `npm install ${name}`;
    case "pypi":
      return version ? `pip install ${name}==${version}` : `pip install ${name}`;
    case "cargo":
      return version ? `cargo add ${name}@${version}` : `cargo add ${name}`;
    case "nuget":
      return version ? `dotnet add package ${name} --version ${version}` : `dotnet add package ${name}`;
    case "go":
      return version ? `go get ${name}@${version}` : `go get ${name}`;
    case "composer":
      return version ? `composer require ${name}:${version}` : `composer require ${name}`;
    case "rpm":
      return version ? `dnf install ${name}-${version}` : `dnf install ${name}`;
    case "docker":
      return version ? `docker pull ${name}:${version}` : `docker pull ${name}`;
    default:
      return undefined;
  }
}

export function truncateHash(hash: string): string {
  return hash.length > 20 ? `${hash.slice(0, 8)}...${hash.slice(-8)}` : hash;
}

// isSafeHttpUrl gates a Vulnerabilities card advisory's `url` field
// before it's rendered as an <a href> — that value comes straight off a
// third-party advisory feed (npm's bulk endpoint, OSV records; see
// internal/api/vulnerability_status.go), not something kurra generates
// or validates server-side. A compromised/malicious feed entry could set
// it to a "javascript:" URI, which `rel="noreferrer"` does nothing to
// stop — only an explicit scheme check does. Every other advisory
// reference this screen has ever shown has been a plain http(s) link;
// anything else is dropped rather than guessed at.
export function isSafeHttpUrl(url: string): boolean {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

// isRowSelected/selectableRowProps are the click-to-select + highlight
// behavior every multi-file table row shares — selecting a row targets
// it for Download (via ActionsMenu) and Governance exactly the way the
// Version/Platform selectors already do, via the same applySelection.
export function isRowSelected(
  row: { version: string; path: string },
  selected: { version: string; path: string } | undefined,
): boolean {
  return Boolean(selected) && selected!.version === row.version && selected!.path === row.path;
}

export function selectableRowProps(isSelected: boolean, onClick: () => void) {
  return {
    onClick,
    "aria-selected": isSelected,
    className: cn("cursor-pointer", isSelected && "bg-surface-alt"),
  };
}
