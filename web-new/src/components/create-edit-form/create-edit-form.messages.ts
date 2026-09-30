// Default English copy (CC-36).
export type CreateEditMessages = {
  cancelLabel: string;
  guardPrompt: string;
  guardDescription: string;
  keepEditingLabel: string;
  discardLabel: string;
  unsavedChanges: string;
  noChangesReason: string;
  errorSummaryTitle: (count: number) => string;
  requiredLabel: string;
};

export const createEditMessages: CreateEditMessages = {
  cancelLabel: "Cancel",
  guardPrompt: "Discard changes?",
  guardDescription: "Your changes have not been saved.",
  keepEditingLabel: "Keep editing",
  discardLabel: "Discard changes",
  unsavedChanges: "Unsaved changes",
  noChangesReason: "No changes to save",
  errorSummaryTitle: (count) =>
    count === 1 ? "1 field needs attention" : `${count} fields need attention`,
  requiredLabel: "Required",
};
