import { cva } from "class-variance-authority";

// Box classes added to the text-input box; the segment is the same for both sides.
export const affixInputVariants = cva("group/affix overflow-hidden");

const segmentBase =
  "flex shrink-0 cursor-default select-none items-center whitespace-nowrap bg-bg-subtle px-pad text-fg-muted border-border-default " +
  "group-has-[input:disabled]/affix:bg-transparent group-has-[input:disabled]/affix:text-fg-disabled";

export const segmentClass = (side: "leading" | "trailing", mono: boolean) =>
  `${segmentBase} ${side === "leading" ? "border-e" : "border-s"} ${mono ? "text-mono" : "text-body"}`;

export const inputBaseClass =
  "h-[calc(var(--control-h)-2px)] min-w-24 self-center";
