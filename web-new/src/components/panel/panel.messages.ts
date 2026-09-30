// Default English copy (CC-36).
export type PanelMessages = {
  collapseLabel: string;
  expandLabel: string;
  lockedLabel: string;
  /** Follows the feature name in the locked body. */
  lockedNotice: string;
  loadingLabel: string;
  retryLabel: string;
};

export const panelMessages: PanelMessages = {
  collapseLabel: "Collapse",
  expandLabel: "Expand",
  lockedLabel: "Enterprise",
  lockedNotice: "is an Enterprise feature. Your license does not include it.",
  loadingLabel: "Loading",
  retryLabel: "Retry",
};
