import { ECOSYSTEM_NAMES, type Ecosystem } from "@/components/ecosystem-tile";

// The server names the OCI ecosystem "docker"; the design system's registry calls it "oci".
export const SERVER_TO_TILE: Record<string, Ecosystem> = {
  docker: "oci",
  npm: "npm",
  pypi: "pypi",
  maven: "maven",
  go: "go",
  cargo: "cargo",
  nuget: "nuget",
  helm: "helm",
  terraform: "terraform",
  apt: "apt",
  composer: "composer",
  rpm: "rpm",
  apk: "apk",
  rubygems: "rubygems",
};

// Product names, written as the glossary spells them. They aren't translated.
/* eslint-disable lingui/no-unlocalized-strings -- product names */
const DISPLAY_NAMES: Record<string, string> = {
  docker: "Docker",
  apk: "Alpine apk",
};
/* eslint-enable lingui/no-unlocalized-strings */

/** Display name of a server ecosystem id; an unknown id is shown as sent. */
export function ecosystemLabel(server: string): string {
  const named = DISPLAY_NAMES[server];
  if (named) return named;
  const tile = SERVER_TO_TILE[server];
  return tile ? ECOSYSTEM_NAMES[tile] : server;
}
