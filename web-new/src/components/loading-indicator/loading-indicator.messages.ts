export type LoadingIndicatorMessages = {
  doneLabel: string;
  updatedLabel: (relative: string) => string;
};

export const loadingIndicatorMessages: LoadingIndicatorMessages = {
  doneLabel: "Done",
  updatedLabel: (relative) => `Updated ${relative}`,
};
