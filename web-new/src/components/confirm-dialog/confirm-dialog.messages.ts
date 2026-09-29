export type ConfirmDialogMessages = {
  closeLabel: string;
  cancelLabel: string;
  typedLabel: (expected: string) => string;
  mismatchHelper: (expected: string) => string;
  matchStatus: string;
};

export const confirmDialogMessages: ConfirmDialogMessages = {
  closeLabel: "Close",
  cancelLabel: "Cancel",
  typedLabel: (expected) => `Type ${expected} to confirm`,
  mismatchHelper: (expected) => `Enter the name exactly as shown: ${expected}.`,
  matchStatus: "Name matches",
};
