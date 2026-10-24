import { defineStates } from "@/gallery/types";

import { EpssMeter } from "./index";

const reading = (
  tier: "very_high" | "high" | "moderate" | "low" | "very_low",
  probability: number,
  percentile: number,
) => ({
  cve: "CVE-2026-1234",
  probability,
  percentile,
  tier,
  score_date: "2026-10-22",
});

// No specimen cell exists for this component, so every state is `visual: false`.
export const states = defineStates([
  {
    id: "scale",
    label: "very high, high and low",
    visual: false,
    widths: [360, 840],
    render: () => (
      <div className="flex max-w-sm flex-col gap-4">
        <EpssMeter reading={reading("very_high", 0.95, 0.98)} />
        <EpssMeter reading={reading("high", 0.7, 0.9)} />
        <EpssMeter reading={reading("very_low", 0.0004, 0.002)} />
      </div>
    ),
  },
]);
