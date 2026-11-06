import { ECOSYSTEM_NAMES, type Ecosystem } from "@/components/ecosystem-tile";

import { splitCatalogEcosystem } from "../../lib/ecosystem-id";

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
  homebrew: "homebrew",
};

// Product names, written as the glossary spells them. They aren't translated.
/* eslint-disable lingui/no-unlocalized-strings -- product names */
const DISPLAY_NAMES: Record<string, string> = {
  docker: "Docker",
  apk: "Alpine apk",
};
/* eslint-enable lingui/no-unlocalized-strings */

/**
 * The ecosystem an id belongs to when it is a hosted package's catalog id (npm-published): the id of a known ecosystem
 * with the suffix. Anything else is returned as is, so an id nobody knows is still shown as sent.
 */
export function baseEcosystem(server: string): string {
  const { ecosystem, hosted } = splitCatalogEcosystem(server);
  return hosted && Object.hasOwn(SERVER_TO_TILE, ecosystem)
    ? ecosystem
    : server;
}

/** Display name of a server ecosystem id; an unknown id is shown as sent. */
export function ecosystemLabel(server: string): string {
  const base = baseEcosystem(server);
  const named = DISPLAY_NAMES[base];
  if (named) return named;
  const tile = SERVER_TO_TILE[base];
  return tile ? ECOSYSTEM_NAMES[tile] : server;
}
