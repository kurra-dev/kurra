import { defineStates } from "@/gallery/types";

import { LikelihoodImpact } from "./index";

const reading = (tier: "critical_threat" | "routine", probability: number) => ({
  cve: "CVE-2026-1234",
  probability,
  percentile: 0.9,
  tier,
  score_date: "2026-10-22",
});

// No specimen cell exists for this component, so every state is `visual: false`.
export const states = defineStates([
  {
    id: "pairs",
    label: "severity beside likelihood, and unscored",
    visual: false,
    widths: [360, 840],
    render: () => (
      <div className="flex flex-col gap-4">
        <LikelihoodImpact
          severity="critical"
          reading={reading("critical_threat", 0.85)}
        />
        <LikelihoodImpact severity="high" reading={reading("routine", 0.05)} />
        <LikelihoodImpact severity="high" reading={undefined} />
      </div>
    ),
  },
]);
