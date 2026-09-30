// Default English copy (CC-36).
export type CheckboxMessages = {
  selectRowLabel: (name: string) => string;
  selectAllLabel: string;
};

export const checkboxMessages: CheckboxMessages = {
  selectRowLabel: (name) => `Select ${name}`,
  selectAllLabel: "Select all rows on this page",
};
