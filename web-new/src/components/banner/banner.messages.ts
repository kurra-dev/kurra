// Default copy (CC-36).
export type BannerMessages = {
  infoLabel: string;
  warningLabel: string;
  criticalLabel: string;
  dismissLabel: (name: string) => string;
  moreLabel: (count: number) => string;
};

export const bannerMessages: BannerMessages = {
  infoLabel: "Information",
  warningLabel: "Warning",
  criticalLabel: "Action required",
  dismissLabel: (name) => `Dismiss ${name}`,
  moreLabel: (count) => `+${count} more`,
};
