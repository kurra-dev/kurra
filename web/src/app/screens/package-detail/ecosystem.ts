import { ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";

import {
  baseEcosystem,
  SERVER_TO_TILE,
} from "../package-browser/ecosystem-map";

// The hosted npm, PyPI and Maven registries check a provenance bundle when a file is published.
const PUBLISHED_WITH_PROVENANCE = new Set([
  "npm-published",
  "pypi-published",
  "maven-published",
]);

/** Whether a hosted registry of this ecosystem checks a provenance bundle at publish. */
export function isPublishedWithProvenance(ecosystem: string): boolean {
  return PUBLISHED_WITH_PROVENANCE.has(ecosystem);
}

/** The design-system tile for a server ecosystem id; an unknown one is named as sent. */
export function tileProps(ecosystem: string) {
  const tile = SERVER_TO_TILE[baseEcosystem(ecosystem)];
  return tile
    ? ({ ecosystem: tile } as const)
    : ({ ecosystem: "unknown", name: ecosystem } as const);
}

export function ecosystemName(ecosystem: string): string {
  const tile = SERVER_TO_TILE[baseEcosystem(ecosystem)];
  return tile ? ECOSYSTEM_NAMES[tile] : ecosystem;
}
