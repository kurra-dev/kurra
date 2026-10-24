import { defineStates } from "@/gallery/types";

import { EpssMeter } from "./index";

const reading = (
  tier: "critical_threat" | "high_watch" | "routine" | "negligible",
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
    label: "high, middling and negligible",
    visual: false,
    widths: [360, 840],
    render: () => (
      <div className="flex max-w-sm flex-col gap-4">
        <EpssMeter reading={reading("critical_threat", 0.85, 0.98)} />
        <EpssMeter reading={reading("high_watch", 0.2, 0.9)} />
        <EpssMeter reading={reading("negligible", 0.0004, 0.002)} />
      </div>
    ),
  },
]);
