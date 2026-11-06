/* eslint-disable lingui/no-unlocalized-strings -- ecosystem display names are product names, kept as written in every language */
// Display names and Simple Icons provenance per ecosystem (ECO-04, ECO-10). Path data lives in `icon`.
export type Ecosystem =
  | "npm"
  | "pypi"
  | "maven"
  | "go"
  | "cargo"
  | "nuget"
  | "oci"
  | "helm"
  | "terraform"
  | "apt"
  | "composer"
  | "rpm"
  | "apk"
  | "rubygems"
  | "homebrew";

export const ECOSYSTEM_NAMES: Readonly<Record<Ecosystem, string>> = {
  npm: "npm",
  pypi: "PyPI",
  maven: "Maven",
  go: "Go",
  cargo: "Cargo",
  nuget: "NuGet",
  oci: "Docker",
  helm: "Helm",
  terraform: "Terraform",
  apt: "apt",
  composer: "Composer",
  rpm: "RPM",
  apk: "Alpine (apk)",
  rubygems: "RubyGems",
  homebrew: "Homebrew",
};

export const ECOSYSTEM_IDS = Object.keys(ECOSYSTEM_NAMES) as Ecosystem[];

export type GlyphSource = { source: "Simple Icons (CC0)"; slug: string };

export const GLYPH_SOURCES: Readonly<Record<Ecosystem, GlyphSource>> = {
  npm: { source: "Simple Icons (CC0)", slug: "npm" },
  pypi: { source: "Simple Icons (CC0)", slug: "pypi" },
  maven: { source: "Simple Icons (CC0)", slug: "apachemaven" },
  go: { source: "Simple Icons (CC0)", slug: "go" },
  cargo: { source: "Simple Icons (CC0)", slug: "rust" },
  nuget: { source: "Simple Icons (CC0)", slug: "nuget" },
  oci: { source: "Simple Icons (CC0)", slug: "docker" },
  helm: { source: "Simple Icons (CC0)", slug: "helm" },
  terraform: { source: "Simple Icons (CC0)", slug: "terraform" },
  apt: { source: "Simple Icons (CC0)", slug: "debian" },
  composer: { source: "Simple Icons (CC0)", slug: "php" },
  rpm: { source: "Simple Icons (CC0)", slug: "redhat" },
  apk: { source: "Simple Icons (CC0)", slug: "alpinelinux" },
  rubygems: { source: "Simple Icons (CC0)", slug: "rubygems" },
  homebrew: { source: "Simple Icons (CC0)", slug: "homebrew" },
};
