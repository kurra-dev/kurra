// Default English copy (CC-36). The four labels are exactly these words.
export type Verdict = "allowed" | "quarantined" | "blocked" | "scanning";

export type VerdictPillMessages = {
  labels: Record<Verdict, string>;
  reasonSeparator: string;
  emptyLabel: string;
  loadingLabel: string;
};

export const defaultVerdictMessages: VerdictPillMessages = {
  labels: {
    allowed: "Allowed",
    quarantined: "Quarantined",
    blocked: "Blocked",
    scanning: "Scanning",
  },
  reasonSeparator: ": ",
  emptyLabel: "No verdict",
  loadingLabel: "Loading",
};
