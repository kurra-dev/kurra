import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { defineStates } from "@/gallery/types";

import { QueryInput, type QueryQualifier } from "./index";

// The spec has no query-input specimen: every state is behaviour-only (`visual: false`), proved by unit and browser cases.
const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};

const ECOSYSTEMS = ["npm", "pypi", "maven", "go", "docker"];
const QUALIFIERS: QueryQualifier[] = [
  {
    key: "ecosystem",
    label: "Ecosystem",
    negatable: true,
    isValid: (v) => v.split(",").every((e) => ECOSYSTEMS.includes(e)),
  },
  { key: "name", label: "Name", negatable: true },
  {
    key: "size",
    label: "Size",
    isValid: (v) => /^[<>]?\d+(kb|mb|gb)?$/i.test(v),
  },
];

const Host = ({ w, children }: { w: number; children: React.ReactNode }) => (
  <KbdProvider registry={registry} platform="other">
    <div style={{ width: w }} data-host>
      {children}
    </div>
  </KbdProvider>
);

const field = (value: string, variant: "section" | "filter" = "section") => (
  <QueryInput
    aria-label="Search packages"
    variant={variant}
    qualifiers={QUALIFIERS}
    defaultValue={value}
    placeholder="Search packages, or filter with ecosystem:npm"
  />
);

const QUERY = "react ecosystem:npm ecosystem:pypi -ecosystem:docker size:>10mb";

export const states = defineStates([
  {
    id: "empty",
    label: "empty",
    visual: false,
    render: () => <Host w={640}>{field("")}</Host>,
  },
  {
    id: "chips",
    label: "chips and free text",
    visual: false,
    render: () => <Host w={640}>{field(QUERY)}</Host>,
  },
  {
    id: "chips-narrow",
    label: "chips wrap at 360",
    visual: false,
    widths: [360],
    render: () => <Host w={360}>{field(QUERY)}</Host>,
  },
  {
    id: "text-only",
    label: "free text only",
    visual: false,
    render: () => <Host w={640}>{field("left pad")}</Host>,
  },
  {
    id: "unknown",
    label: "unknown filter and bad value",
    visual: false,
    render: () => <Host w={640}>{field("foo:bar size:abc react")}</Host>,
  },
  {
    id: "filter",
    label: "filter bar variant",
    visual: false,
    render: () => <Host w={480}>{field("ecosystem:npm react", "filter")}</Host>,
  },
]);
