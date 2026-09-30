export type DestructiveConfirmMessages = {
  title: (verb: string, objectType: string, objectName: string) => string;
  confirmLabel: (verb: string, objectType: string) => string;
  cancelLabel: string;
  typedLabel: (phrase: string) => string;
  typedHint: (phrase: string) => string;
  nameMatches: string;
  viewInActivity: string;
  /** Not in the contract: the alert when `onConfirm` rejects. */
  genericError: string;
};

export const destructiveConfirmMessages: DestructiveConfirmMessages = {
  title: (verb, objectType, objectName) =>
    `${verb} ${objectType} ${objectName}?`,
  confirmLabel: (verb, objectType) => `${verb} ${objectType}`,
  cancelLabel: "Cancel",
  typedLabel: (phrase) => `Type ${phrase} to confirm`,
  typedHint: (phrase) => `Type ${phrase} to enable`,
  nameMatches: "Name matches",
  viewInActivity: "View in Activity",
  genericError: "Couldn't complete this action. Try again.",
};
