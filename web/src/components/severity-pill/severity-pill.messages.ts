import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type SeverityLevel =
  "info" | "low" | "moderate" | "high" | "critical" | "unknown";

export type SeverityPillMessages = {
  labels: Record<SeverityLevel, string>;
};

/** Default copy in the active locale. The word is always shown with the colour (G-12). */
export function useSeverityMessages(): SeverityPillMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      labels: {
        info: t({
          id: "severity-pill.info",
          message: "Info",
          comment:
            "Severity of an advisory, the lowest level. Short for information.",
        }),
        low: t({
          id: "severity-pill.low",
          message: "Low",
          comment: "Severity of an advisory, the second lowest level.",
        }),
        moderate: t({
          id: "severity-pill.moderate",
          message: "Moderate",
          comment:
            "Severity of an advisory, the middle level. Advisory sources call it moderate.",
        }),
        high: t({
          id: "severity-pill.high",
          message: "High",
          comment: "Severity of an advisory, the second highest level.",
        }),
        critical: t({
          id: "severity-pill.critical",
          message: "Critical",
          comment: "Severity of an advisory, the highest level.",
        }),
        unknown: t({
          id: "severity-pill.unknown",
          message: "Unknown",
          comment:
            "Shown when an advisory has no severity or one Kurra does not recognize.",
        }),
      },
    }),
    [t],
  );
}
