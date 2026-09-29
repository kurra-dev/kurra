// Default English copy (CC-36).
export type CardMessages = {
  lockedText: string;
  lockedReason: (feature: string) => string;
  selectedText: string;
  loadingLabel: string;
};

export const cardMessages: CardMessages = {
  lockedText: "Enterprise",
  lockedReason: (feature) => `${feature} requires Enterprise`,
  selectedText: "Selected",
  loadingLabel: "Loading",
};
