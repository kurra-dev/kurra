import { useState } from "react";

import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import type { Ecosystem } from "@/components/ecosystem-tile";
import { defineStates } from "@/gallery/types";

import { Card, CardGroup, CardSkeleton } from "./index";

// mask: the specimen draws the tile glyph and the check with its stand-in sprite; production uses lucide
// for the check. Ecosystem glyphs are exact. Only lucide interiors are blanked.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const tile = (ecosystem: Ecosystem) => (
  <EcosystemTile ecosystem={ecosystem} size="lg" variant="glyph" />
);

// Scaffolding: the specimen's non-ecosystem 32px tile (a key) for the locked card.
const keyTile = (
  <span className="inline-grid size-8 flex-none place-items-center rounded-control bg-bg-subtle text-fg-muted">
    <Icon name="key" size={20} />
  </span>
);

const PICKER: [Ecosystem, string, string][] = [
  ["npm", "npm", "npmjs.org, fixed upstream"],
  ["pypi", "PyPI", "pypi.org, fixed upstream"],
  ["maven", "Maven", "Multiple upstreams"],
  ["go", "Go", "Module proxy"],
  ["cargo", "Cargo", "crates.io index and files"],
  ["nuget", "NuGet", "V3 feed"],
];

const ALL: Ecosystem[] = [
  "npm",
  "pypi",
  "maven",
  "go",
  "cargo",
  "nuget",
  "oci",
  "helm",
  "terraform",
  "apt",
  "composer",
  "rpm",
  "apk",
  "rubygems",
];

function Picker({ all = false }: { all?: boolean }) {
  const [eco, setEco] = useState<string | null>("npm");
  return (
    <CardGroup
      variant="choice"
      aria-label="Ecosystem"
      name="ecosystem"
      value={eco}
      onValueChange={setEco}
    >
      {(all
        ? ALL.map((id): [Ecosystem, string, string] => [id, id, "Registry"])
        : PICKER
      ).map(([id, title, description]) => (
        <Card
          key={id}
          variant="choice"
          value={id}
          leading={tile(id)}
          title={title}
          description={description}
        />
      ))}
    </CardGroup>
  );
}

export const states = defineStates([
  {
    id: "picker",
    label:
      "Ecosystem picker (choice cards; columns follow container width: 1, 2, 3, 4)",
    visual: false,
    widths: WIDTHS,
    render: () => <Picker />,
  },
  {
    id: "picker-13",
    label: "Ecosystem picker, all 14 ecosystems",
    visual: false,
    widths: WIDTHS,
    render: () => <Picker all />,
  },
  {
    id: "links",
    label: "Link cards in a list group",
    visual: false,
    render: () => (
      <CardGroup aria-label="Next steps">
        <Card href="#one" title="Add an upstream" description="Registry" />
        <Card href="#two" title="Create a token" description="Access" />
      </CardGroup>
    ),
  },
  {
    id: "rest",
    label: "rest",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Card
        href="#c-card"
        leading={tile("oci")}
        title="OCI (Docker)"
        description="Docker Hub and registries"
      />
    ),
  },
  {
    id: "hover",
    label: "hover",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () => (
      <Card
        data-visual-target
        href="#c-card"
        leading={tile("helm")}
        title="Helm"
        description="Chart repositories"
      />
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus-visible",
    render: () => (
      <Card
        data-visual-target
        href="#c-card"
        leading={tile("terraform")}
        title="Terraform"
        description="Providers and modules"
      />
    ),
  },
  {
    id: "active",
    label: "active",
    widths: WIDTHS,
    mask: MASK,
    interaction: "active",
    render: () => (
      <Card
        data-visual-target
        href="#c-card"
        leading={tile("apt")}
        title="apt"
        description="Debian repositories"
      />
    ),
  },
  {
    id: "selected",
    label: "selected (glyph and border)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <CardGroup
        variant="choice"
        aria-label="Ecosystem"
        defaultValue="npm"
        // Scaffolding: the specimen cell is one full-width card, not a grid track.
        className="[&_[data-slot=card-group-inner]]:grid-cols-[minmax(0,1fr)]!"
      >
        <Card
          variant="choice"
          value="npm"
          leading={tile("npm")}
          title="npm"
          description="npmjs.org, fixed upstream"
        />
      </CardGroup>
    ),
  },
  {
    id: "disabled",
    label: "disabled (permission)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Card
        href="#c-card"
        leading={tile("rpm")}
        title="RPM"
        description="Requires upstreams:write"
        unavailable={{ reason: "Requires upstreams:write" }}
      />
    ),
  },
  {
    id: "locked",
    label: "locked (enterprise)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Card
        href="#c-card"
        leading={keyTile}
        title="SAML mapping"
        locked={{ feature: "SAML mapping" }}
      />
    ),
  },
  {
    id: "loading",
    knownSpecDefect: {
      pixels: 1087,
      pixelsByTheme: { light: 783, dark: 1087 },
      reason:
        "The specimen paints a shimmer gradient over every skeleton bar (.x-data1-sk::after, linear-gradient with --skeleton-shine at opacity .6), against SKL-04 (static fill, no shimmer, G-33) and the skeleton specimen. The real static Skeleton is rendered.",
      specSelector: ".x-data1-sk::after",
    },
    label: "loading",
    widths: WIDTHS,
    render: () => <CardSkeleton />,
  },
  {
    id: "loading-live",
    label: "loading, live",
    visual: false,
    render: () => <Card loading title="npm" />,
  },
]);
