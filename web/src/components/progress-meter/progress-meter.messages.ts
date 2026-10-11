import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type ProgressMessages = {
  valueText: (used: string, limit: string, unit?: string) => string;
  jobValueText: (done: string, total: string, unit?: string) => string;
  noLimit: string;
  approaching: string;
  reached: string;
  retryLabel: string;
  quotaAnnouncement: (label: string, percent: number) => string;
  quotaReachedAnnouncement: (label: string) => string;
  jobStarted: (label: string) => string;
  jobDone: (label: string) => string;
  jobFailed: (label: string) => string;
  percentLabel: (percent: number) => string;
  spokenValue: (valueText: string, percent: number) => string;
  spokenFailed: (valueText?: string) => string;
  inProgress: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useProgressMessages(): ProgressMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const percentText = (percent: number) =>
      format.number(percent / 100, {
        style: "percent",
        maximumFractionDigits: 0,
      });
    return {
      valueText: (used, limit, unit) =>
        unit
          ? t({
              id: "progress-meter.value-text-unit",
              message: `${{ used }} of ${{ limit }} ${{ unit }}`,
              comment:
                "How much of a limit is used, with a unit, for example 42 of 50 GB. The placeholders are already formatted.",
            })
          : t({
              id: "progress-meter.value-text",
              message: `${{ used }} of ${{ limit }}`,
              comment:
                "How much of a limit is used, for example 840 of 1,000. The placeholders are already formatted.",
            }),
      jobValueText: (done, total, unit) =>
        unit
          ? t({
              id: "progress-meter.job-value-text-unit",
              message: `${{ done }} of ${{ total }} ${{ unit }}`,
              comment:
                "How far a job has got, with a unit, for example 5 of 10 files. The placeholders are already formatted.",
            })
          : t({
              id: "progress-meter.job-value-text",
              message: `${{ done }} of ${{ total }}`,
              comment:
                "How far a job has got, for example 5 of 10. The placeholders are already formatted.",
            }),
      noLimit: t({
        id: "progress-meter.no-limit",
        message: "No limit",
        comment: "Shown beside a usage count when the plan sets no cap on it.",
      }),
      approaching: t({
        id: "progress-meter.approaching",
        message: "Approaching limit",
        comment: "Status shown when usage is close to the limit the plan sets.",
      }),
      reached: t({
        id: "progress-meter.reached",
        message: "Limit reached",
        comment: "Status shown when usage has reached the limit the plan sets.",
      }),
      retryLabel: t({
        id: "progress-meter.retry-label",
        message: "Try again",
        comment: "Button that starts a job again after it failed.",
      }),
      quotaAnnouncement: (label, percent) =>
        t({
          id: "progress-meter.limit-percent-announcement",
          message: `${{ label }} at ${{ percent: format.number(percent) }} percent of the limit`,
          comment:
            "Announced to screen readers when usage crosses a warning level. The first placeholder is what is counted, for example Requests. The second is a whole number, for example 83.",
        }),
      quotaReachedAnnouncement: (label) =>
        t({
          id: "progress-meter.limit-reached-announcement",
          message: `Limit reached for ${{ label }}`,
          comment:
            "Announced to screen readers when usage reaches the limit. The placeholder is what is counted, for example Requests.",
        }),
      jobStarted: (label) =>
        t({
          id: "progress-meter.job-started",
          message: `${{ label }} started`,
          comment:
            "Announced to screen readers when a job starts. The placeholder is the job's name, for example SBOM export.",
        }),
      jobDone: (label) =>
        t({
          id: "progress-meter.job-done",
          message: `${{ label }} complete`,
          comment:
            "Announced to screen readers when a job finishes. The placeholder is the job's name, for example SBOM export.",
        }),
      jobFailed: (label) =>
        t({
          id: "progress-meter.job-failed",
          message: `${{ label }} failed`,
          comment:
            "Announced to screen readers when a job fails. The placeholder is the job's name, for example SBOM export.",
        }),
      percentLabel: (percent) => percentText(percent),
      spokenValue: (valueText, percent) =>
        t({
          id: "progress-meter.spoken-value",
          message: `${{ valueText }}, ${{ percent: format.number(percent) }} percent`,
          comment:
            "Value read by screen readers for a progress bar. The first placeholder is the visible value, for example 42 of 50 GB. The second is a whole number, for example 84.",
        }),
      spokenFailed: (valueText) =>
        valueText
          ? t({
              id: "progress-meter.spoken-failed-value",
              message: `${{ valueText }}, failed`,
              comment:
                "Value read by screen readers for a job that failed part way. The placeholder is the visible value, for example 5 of 10 files.",
            })
          : t({
              id: "progress-meter.spoken-failed",
              message: "Failed",
              comment:
                "Value read by screen readers for a job that failed and has no progress to report.",
            }),
      inProgress: t({
        id: "progress-meter.in-progress",
        message: "In progress",
        comment:
          "Value read by screen readers for a job whose progress is not known.",
      }),
    };
  }, [t, format]);
}
