import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { defineStates } from "@/gallery/types";

import { KevBadge } from "./index";

const entry = (cve: string) => ({ cve });

// No specimen cell exists for this component, so every state is `visual: false`: it stays in the gallery and is
// checked by axe and Vitest.
export const states = defineStates([
  {
    id: "one-and-several",
    label: "one entry, and several",
    visual: false,
    widths: [360, 840],
    render: () => (
      <div className="flex flex-wrap items-center gap-2">
        <KevBadge entries={[entry("CVE-2020-11023")]} />
        <KevBadge
          entries={[
            entry("CVE-2020-11023"),
            entry("CVE-2021-44228"),
            entry("CVE-2022-22965"),
          ]}
        />
      </div>
    ),
  },
  {
    id: "beside-exploit-likelihood",
    label: "beside an exploit-likelihood pill, as in the signals cell",
    visual: false,
    widths: [360, 840],
    render: () => (
      <div className="flex flex-wrap items-center gap-1">
        <KevBadge entries={[entry("CVE-2020-11023")]} />
        <ExploitLikelihood
          reading={{
            cve: "CVE-2020-11023",
            probability: 0.92,
            percentile: 0.99,
            tier: "very_high",
            score_date: "2026-10-22",
          }}
        />
      </div>
    ),
  },
  {
    id: "none",
    label: "no entry renders nothing",
    visual: false,
    widths: [360],
    render: () => (
      <div data-testid="kev-none">
        <KevBadge entries={undefined} />
      </div>
    ),
  },
]);
