export type InlineEditMessages = {
  editLabel: (label: string) => string;
  groupLabel: (label: string) => string;
  saveLabel: string;
  cancelLabel: string;
  savedAnnouncement: (value: string) => string;
  unchangedReason: string;
  otherEditPendingAnnouncement: string;
};

export const inlineEditMessages: InlineEditMessages = {
  editLabel: (label) => `Edit ${label}`,
  groupLabel: (label) => `Edit ${label}`,
  saveLabel: "Save",
  cancelLabel: "Cancel",
  savedAnnouncement: (value) => `Saved ${value}`,
  unchangedReason: "No changes to save",
  otherEditPendingAnnouncement:
    "Save or cancel the field you are editing first",
};
