// Default English copy (CC-36).
export type FormLayoutMessages = {
  errorSummaryTitle: (count: number) => string;
  guardTitle: string;
  guardDescription: string;
  keepEditing: string;
  discard: string;
};

export const formLayoutMessages: FormLayoutMessages = {
  errorSummaryTitle: (count) =>
    count === 1 ? "1 field needs attention" : `${count} fields need attention`,
  guardTitle: "Discard changes?",
  guardDescription: "Your changes have not been saved.",
  keepEditing: "Keep editing",
  discard: "Discard changes",
};
