// Default English copy (CC-36).
export type DiffViewMessages = {
  splitLabel: string;
  unifiedLabel: string;
  viewLabel: string;
  showUnchanged: (count: number) => string;
  addedPrefix: string;
  removedPrefix: string;
  diffstat: (added: number, removed: number) => string;
  noDifferences: (oldLabel: string, newLabel: string) => string;
  inheritedLabel: string;
  overrideLabel: string;
  retryLabel: string;
  oldFallback: string;
  newFallback: string;
  loadingLabel: string;
  changeUpdated: (from: string, to: string) => string;
  changeAdded: (to: string) => string;
  changeRemoved: (from: string) => string;
};

export const diffViewMessages: DiffViewMessages = {
  splitLabel: "Split",
  unifiedLabel: "Unified",
  viewLabel: "Diff view",
  showUnchanged: (count) =>
    `Show ${count} unchanged ${count === 1 ? "line" : "lines"}`,
  addedPrefix: "Added",
  removedPrefix: "Removed",
  diffstat: (added, removed) => `+${added} -${removed}`,
  noDifferences: (oldLabel, newLabel) =>
    `No differences between ${oldLabel} and ${newLabel}`,
  inheritedLabel: "Inherited from Organization",
  overrideLabel: "Tenant override",
  retryLabel: "Retry",
  oldFallback: "the old version",
  newFallback: "the new version",
  loadingLabel: "Loading diff",
  changeUpdated: (from, to) => `${from} to ${to}`,
  changeAdded: (to) => `added, ${to}`,
  changeRemoved: (from) => `removed, ${from}`,
};
