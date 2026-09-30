// Default English copy (CC-36).
export type TabsMessages = {
  more: string;
  moreLabel: (hiddenCount: number) => string;
  tabName: (label: string, count: number) => string;
  attentionName: (label: string, count: number) => string;
  lockedName: (label: string) => string;
};

const number = new Intl.NumberFormat("en-US");

export const tabsMessages: TabsMessages = {
  more: "More",
  moreLabel: (hiddenCount) =>
    `More, ${number.format(hiddenCount)} ${hiddenCount === 1 ? "tab" : "tabs"}`,
  tabName: (label, count) => `${label}, ${number.format(count)}`,
  attentionName: (label, count) =>
    `${label}, ${number.format(count)} ${count === 1 ? "needs" : "need"} review`,
  lockedName: (label) => `${label}, locked`,
};
