// Default English copy (CC-36).
export type ChipMessages = {
  inheritedLabel: string;
  scopedSeparator: string;
  overflowLabel: (count: number) => string;
  /** Accessible name of the popover that lists every chip. */
  overflowPopoverLabel: string;
  loadingLabel: string;
};

export const chipMessages: ChipMessages = {
  inheritedLabel: "Inherited from Organization",
  scopedSeparator: ": ",
  overflowLabel: (count) => `Show ${count} more`,
  overflowPopoverLabel: "All scopes",
  loadingLabel: "Loading",
};
