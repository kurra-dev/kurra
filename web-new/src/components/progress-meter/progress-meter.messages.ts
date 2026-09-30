// Default English copy (CC-36).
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

export const progressMessages: ProgressMessages = {
  valueText: (used, limit, unit) =>
    `${used} of ${limit}${unit ? ` ${unit}` : ""}`,
  jobValueText: (done, total, unit) =>
    `${done} of ${total}${unit ? ` ${unit}` : ""}`,
  noLimit: "No limit",
  approaching: "Approaching limit",
  reached: "Limit reached",
  retryLabel: "Retry",
  quotaAnnouncement: (label, percent) =>
    `${label} at ${percent} percent of quota`,
  quotaReachedAnnouncement: (label) => `${label} limit reached`,
  jobStarted: (label) => `${label} started`,
  jobDone: (label) => `${label} done`,
  jobFailed: (label) => `${label} failed`,
  percentLabel: (percent) => `${percent}%`,
  spokenValue: (valueText, percent) => `${valueText}, ${percent} percent`,
  spokenFailed: (valueText) => (valueText ? `${valueText}, failed` : "Failed"),
  inProgress: "In progress",
};
