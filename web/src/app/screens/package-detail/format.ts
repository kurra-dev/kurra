// Pure selection, parsing and formatting helpers for the package detail pane. Ported from
// web/src/screens/package-detail/format.ts (same names and behavior); UI helpers (badge variants, row props) dropped.
import { numberFormat } from "@/lib/i18n";

import { splitCatalogEcosystem } from "../../lib/ecosystem-id";
import type {
  ArtifactSummary,
  OCIManifestEntry,
} from "../../lib/types-package-detail";

// docker/helm rows are digest-addressed manifests/blobs.
export const OCI_ECOSYSTEMS = new Set(["docker", "helm"]);

/** Whether a package is an image or chart: a mirror's, or one published to a hosted registry (docker-published). */
export function isOCIEcosystem(ecosystem: string): boolean {
  return OCI_ECOSYSTEMS.has(splitCatalogEcosystem(ecosystem).ecosystem);
}

// Ecosystems that cache several files per version under a real Version: terraform archives, maven jar/sources/
// javadoc/pom, the go info/mod/zip triple. PyPI belongs here in spirit but needs client-side grouping first.
export const MULTI_FILE_ECOSYSTEMS = new Set(["terraform", "maven", "go"]);

/** Whether a package is of the ecosystem `base`: a mirror's, or one published to a hosted registry (terraform-published). */
export function isEcosystem(ecosystem: string, base: string): boolean {
  return splitCatalogEcosystem(ecosystem).ecosystem === base;
}

/** Whether a package's rows are several files of one version, for a mirror and a hosted registry alike. */
export function isMultiFileEcosystem(ecosystem: string): boolean {
  return MULTI_FILE_ECOSYSTEMS.has(splitCatalogEcosystem(ecosystem).ecosystem);
}

export const HELM_CONFIG_MEDIA_TYPE =
  "application/vnd.cncf.helm.config.v1+json";

// A manifest row's Path is always "manifests/<digest>"; also the synthetic path built for a tag selection (a tag
// pull is never cached, so it has no row to read a real path from).
export const manifestPathPrefix = "manifests/";

// A homebrew bottle row's Path is "blobs/<digest>".
const bottlePathPrefix = "blobs/";

export function bottleDigestOf(path: string | undefined): string {
  return path?.startsWith(bottlePathPrefix)
    ? path.slice(bottlePathPrefix.length)
    : "";
}

export function manifestDigestOf(path: string | undefined): string {
  return path?.startsWith(manifestPathPrefix)
    ? path.slice(manifestPathPrefix.length)
    : "";
}

const oneDecimal = numberFormat({
  minimumFractionDigits: 1,
  maximumFractionDigits: 1,
});

// Binary steps with the conventional KB, MB, GB labels. The digits follow the active locale.
export function formatBytes(n: number): string {
  if (n < 1024) return `${numberFormat().format(n)} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = n / 1024;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i++;
  }
  return `${oneDecimal.format(value)} ${units[i]}`;
}

// A version+path pair is the identity of one cached row: Terraform's Path is the whole upstream URL, so several
// rows can share a version. "\x1f" (unit separator) matches internal/catalog/postgres's own cursor encoding.
// Two registries can cache the same version and path: the storage key then tells the rows apart.
export function selectionKey(
  version: string,
  path: string,
  storageKey?: string,
): string {
  const key = version + "\x1f" + path;
  return storageKey ? key + "\x1f" + storageKey : key;
}

export function parseSelectionKey(key: string): {
  version: string;
  path: string;
  storageKey?: string;
} {
  const [version, path = "", storageKey] = key.split("\x1f");
  return {
    version: version ?? "",
    path,
    ...(storageKey ? { storageKey } : {}),
  };
}

/** The `selectionKey`s (version and path only) that more than one row shares: two registries cached the same file. */
export function duplicatedRows(list: readonly ArtifactSummary[]): Set<string> {
  const seen = new Set<string>();
  const dups = new Set<string>();
  for (const v of list) {
    const key = selectionKey(v.version, v.path);
    if (seen.has(key)) dups.add(key);
    else seen.add(key);
  }
  return dups;
}

/** A row's selection key: it carries the storage key only when another row shares its version and path. */
export function rowKey(row: ArtifactSummary, dups: Set<string>): string {
  const key = selectionKey(row.version, row.path);
  return dups.has(key)
    ? selectionKey(row.version, row.path, row.storage_key)
    : key;
}

/** Which registry cached a row: its upstream's name, else the start of its storage key (which begins with the registry id). */
export function registryLabel(row: ArtifactSummary, unknown = ""): string {
  return row.upstream?.name || row.storage_key?.slice(0, 8) || unknown;
}

// npm/PyPI/docker/helm never set Version, so a row's identity falls back to its path.
export function groupKey(v: { version: string; path: string }): string {
  return v.version || v.path;
}

// One entry per groupKey, keeping each group's first (most recently cached) row.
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

export function rowsForVersion(
  list: ArtifactSummary[],
  version: string,
): ArtifactSummary[] {
  return list.filter((v) => groupKey(v) === version);
}

export function lastPathSegment(path: string): string {
  const segments = path.split("/").filter(Boolean);
  return segments[segments.length - 1] || path;
}

/** `unspecified` is the message shown when a row records neither a platform nor a path. */
export function platformLabel(v: ArtifactSummary, unspecified = ""): string {
  if (v.platform) return v.platform;
  return lastPathSegment(v.path) || unspecified;
}

export function versionLabel(v: ArtifactSummary, unspecified = ""): string {
  return v.version || platformLabel(v, unspecified);
}

export function mavenClassifier(
  path: string,
): "sources" | "javadoc" | "pom" | "none" {
  const filename = lastPathSegment(path);
  if (filename.endsWith(".pom")) return "pom";
  if (filename.endsWith("-sources.jar")) return "sources";
  if (filename.endsWith("-javadoc.jar")) return "javadoc";
  return "none";
}

// PyPI never sets a row's Version, so the version (and a wheel's tags) is reconstructed from the filename. The
// name/version boundary uses a PEP 503-loose name pattern rather than normalizing the whole filename, which would
// collapse the version's dots.
export function parsePyPIFilename(
  pkgName: string,
  filename: string,
): { version: string; type: "sdist" | "wheel" | "other"; tag: string } {
  let type: "sdist" | "wheel" | "other" = "other";
  // A .metadata or .asc sibling shares its file's version.
  const sibling = /\.(metadata|asc)$/.exec(filename);
  if (sibling) {
    const own = parsePyPIFilename(pkgName, filename.slice(0, sibling.index));
    return { version: own.version, type, tag: "" };
  }
  let stem: string;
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

// Terraform's Path is the full upstream URL: the scheme is dead weight for a person scanning it. Display only.
export function displayPath(path: string): string {
  return path.replace(/^https?:\/\//, "");
}

// An npm tarball is "<name>-<version>.tgz" (a scoped name drops "@scope/"), so the semver is recoverable.
export function npmVersionFromFilename(
  pkgName: string,
  filename: string,
): string {
  const stem = filename.endsWith(".tgz")
    ? filename.slice(0, -".tgz".length)
    : filename;
  const shortName = pkgName.includes("/")
    ? pkgName.slice(pkgName.lastIndexOf("/") + 1)
    : pkgName;
  const prefix = `${shortName}-`;
  return stem.startsWith(prefix) ? stem.slice(prefix.length) : "";
}

// The real version of a cached row. Prefers the API's own `version`; npm and PyPI rows carry none, so it is parsed
// from the filename. Empty when unknowable (never the filename: that belongs in the Path row).
export function rowVersion(
  ecosystem: string,
  pkgName: string,
  row: { version: string; path: string },
): string {
  if (row.version) return row.version;
  const file = lastPathSegment(row.path);
  if (isEcosystem(ecosystem, "npm"))
    return npmVersionFromFilename(pkgName, file);
  if (isEcosystem(ecosystem, "pypi"))
    return parsePyPIFilename(pkgName, file).version;
  return "";
}

// The one-line client command that pulls this version through kurra; undefined where no single command exists
// (terraform is a provider block, maven and helm resolve through repository config).
export function installCommand(
  ecosystem: string,
  name: string,
  version: string,
): string | undefined {
  switch (ecosystem) {
    case "npm":
      return version ? `npm install ${name}@${version}` : `npm install ${name}`;
    case "pypi":
      return version
        ? `pip install ${name}==${version}`
        : `pip install ${name}`;
    case "cargo":
      return version ? `cargo add ${name}@${version}` : `cargo add ${name}`;
    case "nuget":
      return version
        ? `dotnet add package ${name} --version ${version}`
        : `dotnet add package ${name}`;
    case "go":
      return version ? `go get ${name}@${version}` : `go get ${name}`;
    case "docker":
      return version ? `docker pull ${name}:${version}` : `docker pull ${name}`;
    default:
      return undefined;
  }
}

// An advisory url comes straight off a third-party feed: only http(s) may become a link (a "javascript:" URI
// survives rel="noreferrer"). Security audit 2026-09-22, finding 11.
export function isSafeHttpUrl(url: string): boolean {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export function isRowSelected(
  row: { version: string; path: string },
  selected: { version: string; path: string } | undefined,
): boolean {
  return (
    Boolean(selected) &&
    selected!.version === row.version &&
    selected!.path === row.path
  );
}

// "v" prefix for display, unless the version already has one (Go modules do).
export function displayVersion(version: string): string {
  return version.startsWith("v") ? version : `v${version}`;
}

/** One Dockerfile step of an image: its instruction, and the layer it produced (none for ENV, CMD, LABEL and the like). */
export interface ImageStep {
  id: string;
  command?: string;
  layer?: OCIManifestEntry;
}

// A build records a RUN with its line continuations flattened: each `\` + newline + indent became one run of spaces,
// the space before the backslash plus the indent. Three or more spaces mark one, so the Dockerfile's own lines and
// indents can be rebuilt from them. Anything else, and a command that already has line breaks, is left as recorded.
export function formatInstruction(command: string): string {
  if (!command.startsWith("RUN ") || command.includes("\n")) return command;
  return command.replace(
    / {3,}/g,
    (run) => ` \\\n${" ".repeat(run.length - 1)}`,
  );
}

// The image's steps in build order. The history's non-empty-layer entries line up 1:1, in order, with the manifest's
// layer entries. An image with no recorded history lists its layers alone, and a layer the history doesn't account
// for follows the steps.
export function imageSteps(
  entries: OCIManifestEntry[],
  history: { empty_layer: boolean; created_by: string }[],
): ImageStep[] {
  const layers = entries
    .filter((e) => e.role === "layer")
    .sort((a, b) => a.position - b.position);
  let next = 0;
  const steps: ImageStep[] = history.map((h, i) => ({
    id: `step-${i}`,
    command: h.created_by,
    layer: h.empty_layer ? undefined : layers[next++],
  }));
  return [
    ...steps,
    ...layers.slice(next).map((layer) => ({
      id: `layer-${layer.position}`,
      layer,
    })),
  ];
}

// An index's images, one per platform. The "unknown/unknown" entries are attestations about an image, not images.
export function imagePlatforms(
  entries: OCIManifestEntry[],
): OCIManifestEntry[] {
  return entries.filter(
    (e) => e.role === "manifest" && e.platform !== "unknown/unknown",
  );
}

// The image's real compressed size: config blob plus every layer blob. Zero for a multi-arch index, where no single
// size exists.
export function imageSize(entries: OCIManifestEntry[]): number {
  return entries
    .filter((e) => e.role === "config" || e.role === "layer")
    .reduce((sum, e) => sum + e.size_bytes, 0);
}

export function isHelmChartManifest(entries: OCIManifestEntry[]): boolean {
  return entries.some(
    (e) => e.role === "config" && e.media_type === HELM_CONFIG_MEDIA_TYPE,
  );
}
