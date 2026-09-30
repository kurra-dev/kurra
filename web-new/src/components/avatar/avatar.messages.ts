// Default English copy (CC-36).
export type AvatarMessages = {
  removedMember: string;
  machineKind: string;
  moreLabel: (count: number, label: string) => string;
  moreText: (count: number) => string;
  loadingLabel: string;
};

export const avatarMessages: AvatarMessages = {
  removedMember: "Removed member",
  machineKind: "Machine identity",
  moreLabel: (count, label) => `Show ${count} more ${label}`,
  moreText: (count) => `+${count}`,
  loadingLabel: "Loading",
};
