// Default English copy (CC-36).
export type WizardStepState =
  "complete" | "current" | "upcoming" | "error" | "skipped" | "locked";

export type WizardMessages = {
  progressLabel: string;
  stepName: (index: number, label: string, state: WizardStepState) => string;
  stepAnnouncement: (index: number, total: number, label: string) => string;
  compactLabel: (index: number, total: number, label: string) => string;
  backLabel: string;
  continueLabel: string;
  skipLabel: string;
  optionalLabel: string;
  cancelLabel: string;
  hasErrorsName: (label: string) => string;
  skippedName: string;
};

const STATE_TEXT: Record<
  Exclude<WizardStepState, "error" | "skipped">,
  string
> = {
  complete: "complete",
  current: "current",
  upcoming: "not started",
  locked: "complete, read only",
};

export const wizardMessages: WizardMessages = {
  progressLabel: "Progress",
  stepName: (index, label, state) => {
    if (state === "error")
      return `Step ${index}, ${wizardMessages.hasErrorsName(label)}`;
    if (state === "skipped")
      return `Step ${index}, ${label}, ${wizardMessages.skippedName}`;
    return `Step ${index}, ${label}, ${STATE_TEXT[state]}`;
  },
  stepAnnouncement: (index, total, label) =>
    `Step ${index} of ${total}, ${label}`,
  compactLabel: (index, total, label) => `Step ${index} of ${total}: ${label}`,
  backLabel: "Back",
  continueLabel: "Continue",
  skipLabel: "Skip",
  optionalLabel: "Optional",
  cancelLabel: "Cancel",
  hasErrorsName: (label) => `${label}, has errors`,
  skippedName: "Skipped",
};
