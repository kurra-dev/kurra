// Default English copy (CC-36).
export type ChipMessages = {
  inheritedLabel: string;
  scopedSeparator: string;
  overflowLabel: (count: number) => string;
  loadingLabel: string;
};

export const chipMessages: ChipMessages = {
  inheritedLabel: "Inherited from Organization",
  scopedSeparator: ": ",
  overflowLabel: (count) => `Show ${count} more`,
  loadingLabel: "Loading",
};
