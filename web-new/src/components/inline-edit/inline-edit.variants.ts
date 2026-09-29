import { cva } from "class-variance-authority";

// One field in two modes: no variant axes (INE section 5.1). Mode is `data-state`.
// Root declares the container; layout rules live on the inner row (CC-59, CC-60).
export const inlineEditVariants = cva(
  "@container/x-inline-edit w-full min-w-0",
);

/** Display and edit share the row: same min height, gap and left edge (INE-02). */
export const innerClass =
  "flex min-h-control w-full min-w-0 flex-wrap items-center gap-2";

/** The hover box of display mode. The pad appears on hover as the specimen draws it. */
export const cellClass =
  "inline-flex min-w-0 max-w-full items-center gap-1 rounded-control text-body text-fg-default hover:bg-bg-subtle hover:pl-2";

/** Input takes the row (basis 200, cap 320); under 720 in a two-line row it takes the full row (E-09). */
export const inputClass =
  "w-auto flex-[1_1_200px] max-w-[320px] " +
  "in-data-[row=two-line]:@max-cq-md/x-inline-edit:basis-full in-data-[row=two-line]:@max-cq-md/x-inline-edit:max-w-none";
