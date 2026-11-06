// The ONE module that imports simple-icons (ICN-08, ECO-10; lint: kurra/icon-registry).
// Source: Simple Icons, CC0. One filled path per glyph in a 24-unit viewBox, currentColor.
// simple-icons may drop a brand in a later major: the pinned version and the V12 test detect it;
// then vendor the path here.
import {
  siAlpinelinux,
  siApachemaven,
  siDebian,
  siDocker,
  siGo,
  siHelm,
  siHomebrew,
  siNpm,
  siNuget,
  siPhp,
  siPypi,
  siRedhat,
  siRubygems,
  siRust,
  siTerraform,
} from "simple-icons";

export type EcosystemId =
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

export type EcosystemEntry = {
  /** Product name as the tile shows it (ECO-04). */
  name: string;
  path: string;
  /** Which mark stands for it, when it is not the ecosystem's own. */
  note?: string;
};

export const ECOSYSTEMS: Record<EcosystemId, EcosystemEntry> = {
  npm: { name: "npm", path: siNpm.path },
  pypi: { name: "PyPI", path: siPypi.path },
  maven: { name: "Maven", path: siApachemaven.path, note: "Apache Maven mark" },
  go: { name: "Go", path: siGo.path },
  cargo: {
    name: "Cargo",
    path: siRust.path,
    note: "Rust mark identifies Cargo",
  },
  nuget: { name: "NuGet", path: siNuget.path },
  oci: {
    name: "OCI (Docker)",
    path: siDocker.path,
    note: "Docker mark identifies OCI",
  },
  helm: { name: "Helm", path: siHelm.path },
  terraform: { name: "Terraform", path: siTerraform.path },
  apt: { name: "apt", path: siDebian.path, note: "Debian mark identifies apt" },
  composer: {
    name: "Composer",
    path: siPhp.path,
    note: "PHP mark identifies Composer",
  },
  rpm: {
    name: "RPM",
    path: siRedhat.path,
    note: "Red Hat mark identifies RPM",
  },
  apk: {
    name: "Alpine (apk)",
    path: siAlpinelinux.path,
    note: "Alpine Linux mark identifies apk",
  },
  rubygems: { name: "RubyGems", path: siRubygems.path },
  homebrew: { name: "Homebrew", path: siHomebrew.path },
};

export const ECOSYSTEM_IDS = Object.keys(ECOSYSTEMS) as EcosystemId[];

export function isEcosystemId(value: string): value is EcosystemId {
  return Object.prototype.hasOwnProperty.call(ECOSYSTEMS, value);
}
