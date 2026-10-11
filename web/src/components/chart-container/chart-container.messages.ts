import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type ChartMessages = {
  viewAsTable: string;
  tableSummary: string;
  emptyLabel: string;
  emptyDescription: string;
  plotSummary: (s: {
    title: string;
    caption: string;
    series: readonly {
      label: string;
      min: string;
      max: string;
      latest: string;
    }[];
  }) => string;
  sparklineLabel: (s: { min: string; max: string; latest: string }) => string;
  pointReadout: (s: {
    category: string;
    values: readonly { label: string; value: string }[];
  }) => string;
  partialNote: string;
  seriesToggleLabel: (label: string) => string;
  retryLabel: string;
  categoryHeader: string;
  verdictKey: (
    label: string,
    verdict: "allowed" | "quarantined" | "blocked",
  ) => string;
  noValue: string;
  barHeader: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useChartMessages(): ChartMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      viewAsTable: t({
        id: "chart-container.view-as-table",
        message: "View as table",
        comment:
          "Button that shows the numbers behind a chart as a table. View is a verb.",
      }),
      tableSummary: t({
        id: "chart-container.table-summary",
        message: "Data table",
        comment: "Accessible name of the table that holds a chart's numbers.",
      }),
      emptyLabel: t({
        id: "chart-container.empty",
        message: "No data in this period",
        comment: "Title shown in place of a chart that has no data to plot.",
      }),
      emptyDescription: t({
        id: "chart-container.empty-description",
        message: "Choose a longer range to see more.",
        comment:
          "Hint under the no data title. The range is the time period the chart covers.",
      }),
      plotSummary: ({ title, caption, series }) => {
        const summaries = series.map((s) =>
          t({
            id: "chart-container.series-summary",
            message: `${{ label: s.label }}: minimum ${{ min: s.min }}, maximum ${{ max: s.max }}, latest ${{ latest: s.latest }}.`,
            comment:
              "Screen reader summary of one line or bar series in a chart, with its lowest, highest and most recent values.",
          }),
        );
        const seriesText = summaries.join(" ");
        return t({
          id: "chart-container.plot-summary",
          message: `${{ title }}. ${{ caption }}. ${{ seriesText }} A data table is available.`,
          comment:
            "Screen reader description of a whole chart. The series part is one sentence per series, already written.",
        });
      },
      sparklineLabel: ({ min, max, latest }) =>
        t({
          id: "chart-container.sparkline",
          message: `Trend, minimum ${{ min }}, maximum ${{ max }}, latest ${{ latest }}`,
          comment:
            "Accessible name of a tiny trend line with no axes. It gives the lowest, highest and most recent values.",
        }),
      pointReadout: ({ category, values }) => {
        const pairs = values.map((v) =>
          t({
            id: "chart-container.point-value",
            // eslint-disable-next-line lingui/no-single-variables-to-translate -- a name and its value, so translators can reorder them
            message: `${{ label: v.label }} ${{ value: v.value }}`,
            comment:
              "One series and its value at the chart point the reader is on, for example Requests 179,000.",
          }),
        );
        const list = format.list(pairs, { type: "unit", style: "short" });
        return t({
          id: "chart-container.point-readout",
          message: `${{ category }}: ${{ list }}`,
          comment:
            "Announced when the reader moves to a point in a chart. The category is a day or a name, and the list part gives each series with its value.",
        });
      },
      partialNote: t({
        id: "chart-container.partial-note",
        message: "The latest day is incomplete.",
        comment:
          "Caption note when the chart's last day has not finished, so its numbers are still growing.",
      }),
      seriesToggleLabel: (label) =>
        t({
          id: "chart-container.series-toggle",
          message: `Show ${{ label }}`,
          comment:
            "Legend button that shows or hides one series in a chart. The label is the series name, for example Show Cache hits. Show is a verb.",
        }),
      retryLabel: t({
        id: "chart-container.retry",
        message: "Try again",
        comment: "Button that repeats a chart load that failed.",
      }),
      categoryHeader: t({
        id: "chart-container.category-header",
        message: "Category",
        comment:
          "Column heading in the data table for the x axis values, for example days or ecosystems.",
      }),
      verdictKey: (label, verdict) => {
        if (verdict === "allowed") {
          return t({
            id: "chart-container.verdict-allowed",
            message: `${{ label }}, solid`,
            comment:
              "Legend entry for the Allowed decision in a stacked bar chart. It names the fill style so color isn't the only cue.",
          });
        }
        if (verdict === "quarantined") {
          return t({
            id: "chart-container.verdict-quarantined",
            message: `${{ label }}, outlined tint`,
            comment:
              "Legend entry for the Quarantined decision in a stacked bar chart. It names the fill style so color isn't the only cue.",
          });
        }
        return t({
          id: "chart-container.verdict-blocked",
          message: `${{ label }}, solid at the end`,
          comment:
            "Legend entry for the Blocked decision in a stacked bar chart. It names the fill style so color isn't the only cue.",
        });
      },
      noValue: t({
        id: "chart-container.no-value",
        message: "No value",
        comment: "Shown in a chart or its table where a series has no number.",
      }),
      barHeader: t({
        id: "chart-container.bar-header",
        message: "Bar",
        comment:
          "Column heading in the data table of a stacked bar chart for the column that holds the bar itself.",
      }),
    }),
    [t, format],
  );
}
