// Default English copy (CC-36).
export type SkeletonMessages = {
  loadedAnnouncement: (label: string, rowCount?: number) => string;
};

export const skeletonMessages: SkeletonMessages = {
  loadedAnnouncement: (label, rowCount) =>
    rowCount === undefined
      ? `${label} loaded`
      : `${label} loaded, ${rowCount} ${rowCount === 1 ? "row" : "rows"}`,
};
