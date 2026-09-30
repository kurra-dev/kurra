// The effect list is drawn by `confirm-dialog` as a disc list; the pattern turns it into 20px warning lines (spec 5).
export const effectListClass =
  "[&_ul]:grid [&_ul]:list-none [&_ul]:gap-2 [&_ul]:pl-0 [&_ul]:text-body [&_ul]:text-fg-default";
export const effectLineClass = "flex items-start gap-2";
export const effectGlyphClass =
  "flex h-5 shrink-0 items-center text-verdict-block";
export const sizeClass = {
  click: "max-w-dialog-sm",
  typed: "max-w-dialog-md",
} as const;
