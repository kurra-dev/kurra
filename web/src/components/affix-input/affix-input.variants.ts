import { cva } from "class-variance-authority";

// Box classes added to the text-input box; the segment is the same for both sides.
export const affixInputVariants = cva("group/affix overflow-hidden");

const segmentBase =
  "flex cursor-default select-none items-center bg-bg-subtle px-pad text-fg-muted border-border-default " +
  "group-has-[input:disabled]/affix:bg-transparent group-has-[input:disabled]/affix:text-fg-disabled";

// A long affix (a domain, an origin and path) wraps rather than squeezing the input; a short one stays on one line.
export const segmentClass = (
  side: "leading" | "trailing",
  mono: boolean,
  long = false,
) =>
  `${segmentBase} ${long ? "min-w-0 break-all" : "shrink-0 whitespace-nowrap"} ${side === "leading" ? "border-e" : "border-s"} ${mono ? "text-mono" : "text-body"}`;

export const inputBaseClass =
  "h-[calc(var(--control-h)-2px)] min-w-24 self-center";
