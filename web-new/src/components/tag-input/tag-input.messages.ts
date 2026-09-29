// Default English copy (CC-36).
export type TagInputMessages = {
  statusText: (count: number) => string;
  limitNotice: (max: number) => string;
  duplicate: (entry: string) => string;
  rejectedEntries: (entries: readonly string[]) => string;
  addedAnnouncement: (entry: string, count: number) => string;
  removedAnnouncement: (entry: string, count: number) => string;
  removeLabel: (entry: string) => string;
};

/** "1 entry", "2 entries" (G-45). */
export const entryCount = (count: number) =>
  `${count} ${count === 1 ? "entry" : "entries"}`;

export const tagInputMessages: TagInputMessages = {
  statusText: (count) =>
    `${count === 0 ? "No entries yet" : entryCount(count)}. Enter, comma or paste adds.`,
  limitNotice: (max) => `${max} entries is the limit.`,
  duplicate: (entry) => `${entry} is already in the list.`,
  rejectedEntries: (entries) => `Not added: ${entries.join(", ")}`,
  addedAnnouncement: (entry, count) => `Added ${entry}. ${entryCount(count)}.`,
  removedAnnouncement: (entry, count) =>
    `Removed ${entry}. ${entryCount(count)}.`,
  removeLabel: (entry) => `Remove ${entry}`,
};
