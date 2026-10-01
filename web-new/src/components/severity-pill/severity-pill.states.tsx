import { defineStates } from "@/gallery/types";

import { SeverityPill } from "./index";

// No specimen cell exists for this component (an owner-approved extension of the spec), so every state is
// `visual: false`: it stays in the gallery and is checked by axe and Vitest.
const WIDTHS = [360, 840];

export const states = defineStates([
  {
    id: "scale",
    label: "the scale",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <div className="flex flex-wrap items-center gap-2">
        <SeverityPill severity="info" />
        <SeverityPill severity="low" />
        <SeverityPill severity="moderate" />
        <SeverityPill severity="high" />
        <SeverityPill severity="critical" />
      </div>
    ),
  },
  {
    id: "aliases-and-unknown",
    label: "aliases and unknown",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <div className="flex flex-wrap items-center gap-2">
        <SeverityPill severity="medium" label="Medium" />
        <SeverityPill severity="NONE" label="None" />
        <SeverityPill severity="HIGH" />
        <SeverityPill severity="catastrophic" />
        <SeverityPill severity={undefined} />
      </div>
    ),
  },
]);
