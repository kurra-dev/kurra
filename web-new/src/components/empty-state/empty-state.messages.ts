// Default English copy (CC-36).
export type EmptyStateMessages = {
  noResultsAnnouncement: string;
  lockedChip: (licenseNeed: string) => string;
};

export const emptyStateMessages: EmptyStateMessages = {
  noResultsAnnouncement: "0 results",
  lockedChip: (licenseNeed) => `Requires ${licenseNeed}`,
};
