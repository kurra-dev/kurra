import { defineStates } from "@/gallery/types";

import { Demo, SPECIMEN_LAYOUT } from "./settings-inheritance.demo";

// The specimen draws one live demo (`.x-sih`) and no `.state` cell, so every state is `visual: false`; the
// two `specimen*` states are diffed against the demo by e2e/components/settings-inheritance.spec.ts.
const WIDTHS = [360, 840, 1280];

export const states = defineStates([
  {
    id: "tenant-page",
    label: "tenant page: Security advisories, Policies, Usage and entitlements",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo />,
  },
  {
    id: "specimen",
    label: "specimen: Package policy and Cache",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: {
      pixels: 0,
      reason: "set by the specimen comparison in the e2e spec",
    },
    render: () => <Demo layout={SPECIMEN_LAYOUT} />,
  },
  {
    id: "specimen-compare",
    label: "specimen: compare with Organization",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: {
      pixels: 0,
      reason: "set by the specimen comparison in the e2e spec",
    },
    render: () => <Demo layout={SPECIMEN_LAYOUT} defaultCompare />,
  },
  {
    id: "compare",
    label: "tenant page with the comparison table",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo defaultCompare />,
  },
  {
    id: "organization-page",
    label: "Organization page: tenants that override",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo organization />,
  },
  {
    id: "no-permission",
    label: "no settings:write permission",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo unavailable={{ reason: "Requires settings:write" }} />,
  },
  {
    id: "save-error",
    label: "save fails and keeps the edits",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo failSave />,
  },
]);
