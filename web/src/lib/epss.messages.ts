// Copy for exploit-likelihood readings, in the active locale. About how likely, never about how bad or what kurra
// did: no "danger", no "exploited in the wild" claim, no "blocked". Call the hook once per component.
import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import {
  percentileReading,
  probabilityReading,
  type EpssReading,
  type EpssTier,
  type PatchPriority,
} from "./epss";

export type TierCopy = {
  label: string;
  /** The probability range the tier covers, such as "50-89%"; always shown with the label. */
  range: string;
  /** What the tier says about the chance of exploitation. */
  meaning: string;
  /** What to do about it. */
  action: string;
};

export function useEpssMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const whole = (n: number) => format.number(n / 100, { style: "percent" });

    /** "85%", "over 99%" or "less than 1%". */
    const percent = (p: number, tier: EpssTier): string => {
      const r = probabilityReading(p, tier);
      if (r.kind === "over99")
        return t({
          id: "epss.percent.over-99",
          message: `over ${{ percent: whole(99) }}`,
          comment:
            "An exploit probability of 99.5% or more, shown without rounding it up to 100%. The placeholder is 99%.",
        });
      if (r.kind === "under1")
        return t({
          id: "epss.percent.under-1",
          message: `less than ${{ percent: whole(1) }}`,
          comment:
            "An exploit probability under 1%, in place of 0%. The placeholder is 1%.",
        });
      return whole(r.value);
    };

    const tierCopy = (tier: EpssTier): TierCopy => {
      switch (tier) {
        case "very_high":
          return {
            label: t({
              id: "epss.tier.very-high",
              message: "Very high",
              comment:
                "Name of the highest exploit-likelihood tier: a 90% or higher estimated chance of exploitation in the next 30 days. About likelihood only, not severity.",
            }),
            range: t({
              id: "epss.tier.very-high.range",
              message: "90% or more",
              comment:
                "The probability range of the highest exploit-likelihood tier, shown next to its name.",
            }),
            meaning: t({
              id: "epss.tier.very-high.meaning",
              message:
                "Very high likelihood of exploitation (90% or more in the next 30 days).",
              comment: "What the highest exploit-likelihood tier means.",
            }),
            action: t({
              id: "epss.tier.very-high.action",
              message: "Fix first.",
              comment:
                "Suggested action for the highest exploit-likelihood tier.",
            }),
          };
        case "high":
          return {
            label: t({
              id: "epss.tier.high",
              message: "High",
              comment:
                "Name of the second exploit-likelihood tier: an estimated chance of exploitation between 50% and 89% in the next 30 days. About likelihood only, not severity.",
            }),
            range: t({
              id: "epss.tier.high.range",
              message: "50-89%",
              comment:
                "The probability range of the second exploit-likelihood tier, shown next to its name.",
            }),
            meaning: t({
              id: "epss.tier.high.meaning",
              message: "High likelihood (50-89% in the next 30 days).",
              comment: "What the second exploit-likelihood tier means.",
            }),
            action: t({
              id: "epss.tier.high.action",
              message: "Fix soon.",
              comment:
                "Suggested action for the second exploit-likelihood tier.",
            }),
          };
        case "moderate":
          return {
            label: t({
              id: "epss.tier.moderate",
              message: "Moderate",
              comment:
                "Name of the third exploit-likelihood tier: an estimated chance of exploitation between 20% and 49% in the next 30 days. About likelihood only, not severity.",
            }),
            range: t({
              id: "epss.tier.moderate.range",
              message: "20-49%",
              comment:
                "The probability range of the third exploit-likelihood tier, shown next to its name.",
            }),
            meaning: t({
              id: "epss.tier.moderate.meaning",
              message: "Moderate likelihood (20-49%).",
              comment: "What the third exploit-likelihood tier means.",
            }),
            action: t({
              id: "epss.tier.moderate.action",
              message: "Plan the fix.",
              comment:
                "Suggested action for the third exploit-likelihood tier.",
            }),
          };
        case "low":
          return {
            label: t({
              id: "epss.tier.low",
              message: "Low",
              comment:
                "Name of the fourth exploit-likelihood tier: an estimated chance of exploitation between 5% and 19% in the next 30 days. About likelihood only, not severity.",
            }),
            range: t({
              id: "epss.tier.low.range",
              message: "5-19%",
              comment:
                "The probability range of the fourth exploit-likelihood tier, shown next to its name.",
            }),
            meaning: t({
              id: "epss.tier.low.meaning",
              message: "Low likelihood (5-19%).",
              comment: "What the fourth exploit-likelihood tier means.",
            }),
            action: t({
              id: "epss.tier.low.action",
              message: "Handle in normal maintenance.",
              comment:
                "Suggested action for the fourth exploit-likelihood tier.",
            }),
          };
        case "very_low":
          return {
            label: t({
              id: "epss.tier.very-low",
              message: "Very low",
              comment:
                "Name of the lowest exploit-likelihood tier: under a 5% estimated chance of exploitation in the next 30 days. About likelihood only, not severity.",
            }),
            range: t({
              id: "epss.tier.very-low.range",
              message: "under 5%",
              comment:
                "The probability range of the lowest exploit-likelihood tier, shown next to its name.",
            }),
            meaning: t({
              id: "epss.tier.very-low.meaning",
              message: "Very low likelihood (under 5%).",
              comment: "What the lowest exploit-likelihood tier means.",
            }),
            action: t({
              id: "epss.tier.very-low.action",
              message: "Low priority.",
              comment:
                "Suggested action for the lowest exploit-likelihood tier.",
            }),
          };
      }
    };

    /** "High, 50-89%": the tier name never stands without its range. */
    const tierWithRange = (tier: EpssTier): string => {
      const c = tierCopy(tier);
      return t({
        id: "epss.tier.with-range",
        message: `${{ label: c.label }}, ${{ range: c.range }}`,
        comment:
          "An exploit-likelihood tier name followed by its probability range, such as High, 50-89%. The first placeholder is the tier name, the second the range.",
      });
    };

    const narrative = (e: EpssReading): string => {
      const chance = t({
        id: "epss.narrative.chance",
        message: `The estimated chance of ${{ cve: e.cve }} being exploited in the next 30 days is ${{ percent: percent(e.probability, e.tier) }}.`,
        comment:
          "First sentence of an exploit-likelihood reading. The first placeholder is a CVE id, the second a percentage such as 85%, over 99% or less than 1%.",
      });
      const r = percentileReading(e.percentile);
      const rank =
        r.kind === "least-likely"
          ? t({
              id: "epss.narrative.least-likely",
              message:
                "That is among the least likely 1% of tracked vulnerabilities.",
              comment:
                "Second sentence of an exploit-likelihood reading, for a vulnerability scored in the bottom percentile.",
            })
          : r.kind === "at-least"
            ? t({
                id: "epss.narrative.at-least",
                message: `That is at least as likely as ${{ percent: whole(r.value) }} of tracked vulnerabilities.`,
                comment:
                  "Second sentence of an exploit-likelihood reading, for the first percentile. The placeholder is a percentage.",
              })
            : t({
                id: "epss.narrative.more-than",
                message: `That is more likely than ${{ percent: whole(r.value) }} of tracked vulnerabilities.`,
                comment:
                  "Second sentence of an exploit-likelihood reading. The placeholder is the share of tracked vulnerabilities with a lower or equal score, for example 98%.",
              });
      return `${chance} ${rank}`;
    };

    /** The pill's tooltip: this CVE's own reading, then whose score it is and for which day. */
    const readingTooltip = (e: EpssReading): string => {
      const day = format.dateTime(new Date(`${e.score_date}T00:00:00Z`), {
        dateStyle: "medium",
        timeZone: "UTC",
      });
      const source = t({
        id: "epss.reading-source",
        message: `EPSS score from FIRST.org, ${{ date: day }}.`,
        comment:
          "Last sentence of an exploit-likelihood tooltip: who published the score and for which day. EPSS and FIRST.org are names; don't translate them. The placeholder is a date.",
      });
      return `${narrative(e)} ${source}`;
    };

    const priority = (key: PatchPriority): string => {
      switch (key) {
        case "patch_first":
          return t({
            id: "epss.priority.patch-first",
            message: "Patch first",
            comment:
              "Advice for an advisory that is both severe and likely to be exploited.",
          });
        case "likely_limited":
          return t({
            id: "epss.priority.likely-limited",
            message: "Likely to be attacked, limited impact",
            comment:
              "Advice for an advisory that is likely to be exploited but has a low severity.",
          });
        case "severe_unlikely":
          return t({
            id: "epss.priority.severe-unlikely",
            message: "Severe but unlikely; schedule it",
            comment:
              "Advice for an advisory that has a high severity but is unlikely to be exploited.",
          });
        case "low":
          return t({
            id: "epss.priority.low",
            message: "Low priority",
            comment:
              "Advice for an advisory that is both low in severity and unlikely to be exploited.",
          });
      }
    };

    return {
      percent,
      tierCopy,
      tierWithRange,
      readingTooltip,
      narrative,
      priority,
      columnHeader: t({
        id: "epss.column",
        message: "Exploit likelihood",
        comment:
          "Column header: how likely an advisory's vulnerability is to be exploited, as an EPSS score.",
      }),
      howBad: t({
        id: "epss.how-bad",
        message: "How bad",
        comment:
          "Label above an advisory's severity. Paired with How likely, which labels the exploit likelihood.",
      }),
      howLikely: t({
        id: "epss.how-likely",
        message: "How likely",
        comment:
          "Label above an advisory's exploit likelihood. Paired with How bad, which labels the severity.",
      }),
      noScore: t({
        id: "epss.no-score",
        message: "No EPSS score",
        comment:
          "Shown where an advisory has no exploit-likelihood score. EPSS is the name of FIRST's scoring system; keep it.",
      }),
      noScoreTip: t({
        id: "epss.no-score-tip",
        message: "This advisory has no CVE id, or the CVE is not scored yet.",
        comment: "Explains why an advisory has no EPSS score.",
      }),
      legendProbability: (e: EpssReading) =>
        t({
          id: "epss.legend-probability",
          message: `Probability ${{ percent: percent(e.probability, e.tier) }}`,
          comment:
            "Legend under the exploit-likelihood bar: the chance of exploitation in the next 30 days. The placeholder is a percentage such as 85% or over 99%.",
        }),
      legendPercentile: (e: EpssReading) => {
        const r = percentileReading(e.percentile);
        const rank =
          r.kind === "least-likely" ? percent(0, "very_low") : whole(r.value);
        return t({
          id: "epss.legend-percentile",
          message: `Percentile ${{ percent: rank }}`,
          comment:
            "Legend under the exploit-likelihood bar: the share of tracked vulnerabilities with an equal or lower score. The placeholder is a percentage such as 98% or less than 1%.",
        });
      },
      elevatedCount: (count: number) =>
        t({
          id: "epss.elevated-count",
          message: plural(count, {
            one: "# advisory with a high exploit-likelihood score",
            other: "# advisories with a high exploit-likelihood score",
          }),
          comment:
            "Summary in the package's trust rows: how many matched advisories are in the two highest exploit-likelihood tiers. The score is per CVE, not per package version.",
        }),
    };
  }, [t, format]);
}
