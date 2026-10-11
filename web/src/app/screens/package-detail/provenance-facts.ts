import type {
  ArtifactDetail,
  Provenance,
} from "../../lib/types-package-detail";

/**
 * The provenance a file's verified attestation carries. The build attestation beside a registry signature (npm) is
 * its own record; for an ecosystem whose attestation is its only check (PyPI) it is the registry signature itself.
 * An attestation that did not verify has no build to describe.
 */
export function provenanceOf(a: ArtifactDetail): Provenance | undefined {
  for (const rs of [a.upstream_attestation, a.registry_signature]) {
    if (
      rs?.scheme === "attestation" &&
      rs.state === "verified" &&
      rs.provenance
    )
      return rs.provenance;
  }
  return undefined;
}

/** A link target only when it is an https URL: these values come from a certificate, so nothing else becomes a link. */
export function httpsHref(url: string | undefined): string | undefined {
  if (!url) return undefined;
  try {
    return new URL(url).protocol === "https:" ? url : undefined;
  } catch {
    return undefined;
  }
}

/** An https URL as people read it, without the scheme: "github.com/certifi/python-certifi". */
export function bareUrl(url: string): string {
  return url.replace(/^https:\/\//, "").replace(/\/$/, "");
}

/** The first characters of a commit hash, as git abbreviates it. */
export const SHORT_COMMIT = 12;

export type Platform =
  | { kind: "github_actions" }
  | { kind: "gitlab" }
  | { kind: "other"; host: string };

/** The CI system an OIDC issuer stands for; any other issuer is named by its host. */
export function platformOf(issuer: string | undefined): Platform | undefined {
  if (!issuer) return undefined;
  if (issuer === "https://token.actions.githubusercontent.com")
    return { kind: "github_actions" };
  if (issuer === "https://gitlab.com") return { kind: "gitlab" };
  const host = bareUrl(issuer).split("/")[0];
  return host ? { kind: "other", host } : undefined;
}

export type Statement =
  | { kind: "pypi_publish" }
  | { kind: "slsa"; version: string }
  | { kind: "other"; raw: string };

const SLSA = /^https:\/\/slsa\.dev\/provenance\/v?([0-9][0-9.]*)$/;

/** What the attestation says, by its in-toto predicate type. */
export function statementOf(
  predicateType: string | undefined,
): Statement | undefined {
  if (!predicateType) return undefined;
  if (predicateType === "https://docs.pypi.org/attestations/publish/v1")
    return { kind: "pypi_publish" };
  const slsa = SLSA.exec(predicateType);
  if (slsa?.[1]) return { kind: "slsa", version: slsa[1] };
  return { kind: "other", raw: predicateType };
}

export type Runner =
  | { kind: "github_hosted" }
  | { kind: "self_hosted" }
  | { kind: "other"; raw: string };

export function runnerOf(runner: string | undefined): Runner | undefined {
  if (!runner) return undefined;
  if (runner === "github-hosted") return { kind: "github_hosted" };
  if (runner === "self-hosted") return { kind: "self_hosted" };
  return { kind: "other", raw: runner };
}
