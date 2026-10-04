import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type StatDeltaUnit = "percent" | "points" | "count";

export type StatTileMessages = {
  errorMessage: string;
  retryLabel: string;
  /** Visible unit after a change measured in percentage points. */
  pointsSuffix: string;
  deltaLabel: (d: {
    direction: "up" | "down";
    value: string;
    unit: StatDeltaUnit;
    period: string;
  }) => string;
  deltaFlat: (d: {
    value: string;
    unit: StatDeltaUnit;
    period: string;
  }) => string;
  updated: (relative: string) => string;
  justNow: string;
  ago: (n: number, unit: "m" | "h" | "d") => string;
  exactValue: (formatted: string) => string;
};

// The comparison period arrives from the screen as text such as "vs previous 7 days".
const spokenPeriod = (period: string) => period.replace(/^vs\b/, "versus");

const AGO_UNIT = { m: "minute", h: "hour", d: "day" } as const;

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useStatTileMessages(): StatTileMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      errorMessage: t({
        id: "stat-tile.error",
        message: "Couldn’t load this value",
        comment: "Shown in a statistic tile when its number failed to load.",
      }),
      retryLabel: t({
        id: "stat-tile.retry",
        message: "Try again",
        comment: "Button in a statistic tile that repeats a failed load.",
      }),
      pointsSuffix: t({
        id: "stat-tile.points-suffix",
        message: "points",
        comment:
          "Unit shown after a change in a percentage, for example +0.6 points.",
      }),
      deltaLabel: ({ direction, value, unit, period }) => {
        const p = spokenPeriod(period);
        if (direction === "up") {
          if (unit === "percent") {
            return t({
              id: "stat-tile.delta-up-percent",
              message: `Up ${{ value }} percent ${{ period: p }}`,
              comment:
                "Screen reader text for a rise in a statistic. The period is a comparison such as versus previous 7 days.",
            });
          }
          if (unit === "points") {
            return t({
              id: "stat-tile.delta-up-points",
              message: `Up ${{ value }} points ${{ period: p }}`,
              comment:
                "Screen reader text for a rise in a percentage, in percentage points. The period is a comparison such as versus previous 7 days.",
            });
          }
          return t({
            id: "stat-tile.delta-up-count",
            message: `Up ${{ value }} ${{ period: p }}`,
            comment:
              "Screen reader text for a rise in a count. The period is a comparison such as versus previous 7 days.",
          });
        }
        if (unit === "percent") {
          return t({
            id: "stat-tile.delta-down-percent",
            message: `Down ${{ value }} percent ${{ period: p }}`,
            comment:
              "Screen reader text for a fall in a statistic. The period is a comparison such as versus previous 7 days.",
          });
        }
        if (unit === "points") {
          return t({
            id: "stat-tile.delta-down-points",
            message: `Down ${{ value }} points ${{ period: p }}`,
            comment:
              "Screen reader text for a fall in a percentage, in percentage points. The period is a comparison such as versus previous 7 days.",
          });
        }
        return t({
          id: "stat-tile.delta-down-count",
          message: `Down ${{ value }} ${{ period: p }}`,
          comment:
            "Screen reader text for a fall in a count. The period is a comparison such as versus previous 7 days.",
        });
      },
      deltaFlat: ({ value, unit, period }) => {
        const p = spokenPeriod(period);
        if (unit === "percent") {
          return t({
            id: "stat-tile.delta-flat-percent",
            message: `No change, ${{ value }} percent ${{ period: p }}`,
            comment:
              "Screen reader text when a statistic didn't change. The period is a comparison such as versus previous 7 days.",
          });
        }
        if (unit === "points") {
          return t({
            id: "stat-tile.delta-flat-points",
            message: `No change, ${{ value }} points ${{ period: p }}`,
            comment:
              "Screen reader text when a percentage didn't change, in percentage points. The period is a comparison such as versus previous 7 days.",
          });
        }
        return t({
          id: "stat-tile.delta-flat-count",
          message: `No change, ${{ value }} ${{ period: p }}`,
          comment:
            "Screen reader text when a count didn't change. The period is a comparison such as versus previous 7 days.",
        });
      },
      updated: (relative) =>
        t({
          id: "stat-tile.updated",
          message: `Updated ${{ relative }}`,
          comment:
            "How long ago a statistic was refreshed, for example Updated 4 minutes ago.",
        }),
      justNow: t({
        id: "stat-tile.just-now",
        message: "just now",
        comment:
          "Completes Updated when a statistic was refreshed less than a minute ago. Lowercase because it follows Updated.",
      }),
      ago: (n, unit) => format.relativeTime(-n, AGO_UNIT[unit]),
      exactValue: (formatted) => formatted,
    }),
    [t, format],
  );
}
