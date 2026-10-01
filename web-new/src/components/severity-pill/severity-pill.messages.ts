// Default English copy (CC-36). The word is always shown with the colour and the bar glyph (G-12).
export type SeverityLevel =
  "info" | "low" | "moderate" | "high" | "critical" | "unknown";

export type SeverityPillMessages = {
  labels: Record<SeverityLevel, string>;
};

export const defaultSeverityMessages: SeverityPillMessages = {
  labels: {
    info: "Info",
    low: "Low",
    moderate: "Moderate",
    high: "High",
    critical: "Critical",
    unknown: "Unknown",
  },
};
