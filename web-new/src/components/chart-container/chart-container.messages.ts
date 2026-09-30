// Default English copy (CC-36).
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

export const chartMessages: ChartMessages = {
  viewAsTable: "View as table",
  tableSummary: "Data table",
  emptyLabel: "No data in this period",
  emptyDescription: "Choose a longer range to see more.",
  plotSummary: ({ title, caption, series }) =>
    `${title}. ${caption}. ${series
      .map(
        (s) =>
          `${s.label}: minimum ${s.min}, maximum ${s.max}, latest ${s.latest}.`,
      )
      .join(" ")} A data table follows.`,
  sparklineLabel: ({ min, max, latest }) =>
    `Trend, minimum ${min}, maximum ${max}, latest ${latest}`,
  pointReadout: ({ category, values }) =>
    `${category}: ${values.map((v) => `${v.label} ${v.value}`).join(", ")}`,
  partialNote: "Latest day is incomplete",
  seriesToggleLabel: (label) => `Show ${label}`,
  retryLabel: "Retry",
  categoryHeader: "Category",
  verdictKey: (label, verdict) =>
    `${label}, ${
      verdict === "allowed"
        ? "solid"
        : verdict === "quarantined"
          ? "outlined tint"
          : "solid at the end"
    }`,
  noValue: "No value",
  barHeader: "Bar",
};
