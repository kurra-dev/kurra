import type { ImageEvaluation } from "../../lib/types-package-detail";
import type { usePackageDetailMessages } from "./package-detail.messages";

/** Why a container image has no advisory result yet. Never "clean": nothing is known. */
export function imageNotEvaluatedText(
  image: ImageEvaluation,
  t: ReturnType<typeof usePackageDetailMessages>,
): string {
  switch (image.reason) {
    case "sbom_pending":
      return t.imageSbomPending;
    case "queued":
      return t.imageQueued;
    case "sbom_failed":
      return t.imageSbomFailed;
    default:
      return t.imageNoSbom;
  }
}

/** `pkg:pypi/pyjwt@2.3.0?x=y` as `pyjwt 2.3.0`; a purl it cannot read is shown as given. */
export function purlLabel(purl: string): string {
  const m = /^pkg:[^/]+\/(?:.*\/)?([^/@?#]+)(?:@([^?#]+))?/.exec(purl);
  if (!m) return purl;
  const name = decodeURIComponent(m[1]!);
  return m[2] ? `${name} ${decodeURIComponent(m[2])}` : name;
}

export interface NotCheckedGroup {
  /** A reason code, or `awaiting` for packages whose advisory data is still syncing. */
  code: string;
  packages: { purl: string; detail?: string }[];
}

/** The packages not checked, one group per reason, most packages first; those awaiting data lead. */
export function notCheckedGroups(image: ImageEvaluation): NotCheckedGroup[] {
  const groups: NotCheckedGroup[] = [];
  if (image.awaiting?.length) {
    groups.push({
      code: "awaiting",
      packages: image.awaiting.map((purl) => ({ purl })),
    });
  }
  const byCode = new Map<string, NotCheckedGroup>();
  for (const g of image.unevaluated ?? []) {
    let group = byCode.get(g.code);
    if (!group) {
      group = { code: g.code, packages: [] };
      byCode.set(g.code, group);
    }
    for (const purl of g.purls) group.packages.push({ purl, detail: g.detail });
  }
  return [
    ...groups,
    ...[...byCode.values()].sort(
      (a, b) => b.packages.length - a.packages.length,
    ),
  ];
}
