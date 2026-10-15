import { ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";

import { SERVER_TO_TILE } from "../package-browser/ecosystem-map";

// A file published to a hosted npm, PyPI or Maven registry carries the ecosystem's id with "-published", and it is
// these registries that verify a provenance bundle when the file is published.
const PUBLISHED_AS: Record<string, string> = {
  "npm-published": "npm",
  "pypi-published": "pypi",
  "maven-published": "maven",
};

/** Whether a hosted registry of this ecosystem checks a provenance bundle at publish. */
export function isPublishedWithProvenance(ecosystem: string): boolean {
  return Object.hasOwn(PUBLISHED_AS, ecosystem);
}

const serverId = (ecosystem: string) => PUBLISHED_AS[ecosystem] ?? ecosystem;

/** The design-system tile for a server ecosystem id; an unknown one is named as sent. */
export function tileProps(ecosystem: string) {
  const tile = SERVER_TO_TILE[serverId(ecosystem)];
  return tile
    ? ({ ecosystem: tile } as const)
    : ({ ecosystem: "unknown", name: ecosystem } as const);
}

export function ecosystemName(ecosystem: string): string {
  const tile = SERVER_TO_TILE[serverId(ecosystem)];
  return tile ? ECOSYSTEM_NAMES[tile] : ecosystem;
}
