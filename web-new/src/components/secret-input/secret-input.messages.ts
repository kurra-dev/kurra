export type SecretInputMessages = {
  showLabel: string;
  hideLabel: string;
  visibleLabel: string;
  clearLabel: string;
  capsLockHint: string;
  onceOnlyNotice: string;
  /** Never includes the value (SEC-06). */
  copiedAnnouncement: string;
  /** Names the Copy control: "Copy token". */
  copyNoun: string;
  setLabel: string;
  /** The Replace button's accessible name. */
  replaceLabel: string;
  /** The Replace button's visible text. */
  replaceShort: string;
  cancelLabel: string;
  updatedLabel: (relative: string) => string;
  justNow: string;
};

export const secretInputMessages: SecretInputMessages = {
  showLabel: "Show credential",
  hideLabel: "Hide credential",
  visibleLabel: "Visible",
  clearLabel: "Clear credential",
  capsLockHint: "Caps Lock is on",
  onceOnlyNotice: "Copy this token now. You won't see this value again.",
  copiedAnnouncement: "Token copied",
  copyNoun: "token",
  setLabel: "Set",
  replaceLabel: "Replace credential",
  replaceShort: "Replace",
  cancelLabel: "Cancel",
  updatedLabel: (relative) => `Updated ${relative}`,
  justNow: "just now",
};
