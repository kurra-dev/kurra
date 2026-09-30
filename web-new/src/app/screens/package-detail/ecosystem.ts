import { ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";

import { SERVER_TO_TILE } from "../package-browser/ecosystem-map";

/** The design-system tile for a server ecosystem id; an unknown one is named as sent. */
export function tileProps(ecosystem: string) {
  // npm-published is npm's own self-published rows.
  const id = ecosystem === "npm-published" ? "npm" : ecosystem;
  const tile = SERVER_TO_TILE[id];
  return tile
    ? ({ ecosystem: tile } as const)
    : ({ ecosystem: "unknown", name: ecosystem } as const);
}

export function ecosystemName(ecosystem: string): string {
  const tile = SERVER_TO_TILE[ecosystem === "npm-published" ? "npm" : ecosystem];
  return tile ? ECOSYSTEM_NAMES[tile] : ecosystem;
}
