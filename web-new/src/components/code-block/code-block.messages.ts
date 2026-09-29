import type { CodeBlockMessages } from "./code-block.types";

export const codeBlockMessages: CodeBlockMessages = {
  copyLabel: (label) => `Copy ${label}`,
  regionLabel: (label) => `${label}, code`,
  wrapLabel: "Wrap lines",
  wrapShort: "Wrap",
  moreActionsLabel: "More actions",
  retryLabel: "Retry",
};

/** Keeps the loading header at the height of its text line. */
export const NBSP = " ";
