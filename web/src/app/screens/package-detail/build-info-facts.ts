import type {
  OCIBuildInfo,
  OCIBuildMaterial,
} from "../../lib/types-package-detail";
import type { PackageDetailMessages } from "./package-detail.messages";
import { SHORT_COMMIT } from "./provenance-facts";

/** The entry to show when an image came through several mirrors: one that read provenance, else the first. */
export function pickBuildInfo(
  entries: readonly OCIBuildInfo[],
): OCIBuildInfo | undefined {
  return entries.find((e) => e.state === "fetched") ?? entries[0];
}

/** Why there is no provenance to show, or undefined when there is. */
export function buildInfoStatus(
  b: OCIBuildInfo,
  t: PackageDetailMessages,
): string | undefined {
  switch (b.state) {
    case "fetched":
      return undefined;
    case "pending":
      return t.buildInfoPending;
    case "none":
      return t.buildInfoNone;
    case "not_cached":
      return t.buildInfoNotCached;
    case "unlinked":
      return t.buildInfoUnlinked;
    case "skipped":
      return t.buildInfoOff;
    default:
      return t.buildInfoFailed(b.reason ?? b.state);
  }
}

/** A digest cut to the length git abbreviates a commit to: "sha256:7378260c0a09". */
export function shortDigest(digest: string): string {
  const [algo, hex] = digest.split(":");
  return hex ? `${algo}:${hex.slice(0, SHORT_COMMIT)}` : digest;
}

/** What a build input was to the build, when anything says so. */
export type MaterialRole = "base" | "frontend" | "source";

/**
 * The role of one input: the BuildKit frontend as the provenance marks it, the base image when the input is pinned
 * to the digest the image's own annotations name as its base, a source repository for a git input, else nothing.
 * The provenance itself never says which input is the base: a multi-stage build lists every stage's.
 */
export function materialRole(
  m: OCIBuildMaterial,
  baseDigest: string | undefined,
): MaterialRole | undefined {
  if (m.frontend) return "frontend";
  if (baseDigest && m.digest === baseDigest) return "base";
  if (m.digest?.startsWith("sha1:") || /^https?:\/\//.test(m.ref))
    return "source";
  return undefined;
}

/** A revision as people read it: a full commit hash shortened, a ref or tag as it is. */
export function shortRevision(revision: string): string {
  return /^[0-9a-f]{40}$/.test(revision)
    ? revision.slice(0, SHORT_COMMIT)
    : revision;
}
