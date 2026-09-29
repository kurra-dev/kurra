import type { LogViewerMessages } from "./log-viewer.types";

const numbers = new Intl.NumberFormat();
const plural = new Intl.PluralRules();
const noun = (count: number, one: string, other: string) =>
  `${numbers.format(count)} ${plural.select(count) === "one" ? one : other}`;

export const logViewerMessages: LogViewerMessages = {
  levelLabel: {
    neutral: "DBG",
    info: "INF",
    success: "OK",
    warning: "WRN",
    error: "ERR",
  },
  searchLabel: "Search output",
  matchCount: (current, total) =>
    `${numbers.format(current)} of ${numbers.format(total)}`,
  followLabel: "Follow",
  wrapLabel: "Wrap lines",
  timestampsLabel: "Include timestamps when copying",
  downloadLabel: "Download raw",
  copyLabel: "Copy selected lines",
  moreActionsLabel: "More actions",
  newLines: (count) => noun(count, "new line", "new lines"),
  lineCount: (count) => noun(count, "line", "lines"),
  followingStatus: "Following",
  pausedStatus: "Paused",
  emptyLabel: "No output yet",
  summaryAnnouncement: (count) => noun(count, "new line", "new lines"),
  redacted: "[redacted]",
  retryLabel: "Retry",
  loadingLabel: "Loading output",
};
