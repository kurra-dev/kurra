/**
 * Masks that live in a component's own spec file rather than its states file, so `npm run visual:debt` can list them
 * beside the state masks and known spec defects. Add a row when a bespoke comparison hides a region.
 */
export type SpecFileMask = {
  component: string;
  state: string;
  mask: string;
  reason: string;
};

export const SPEC_FILE_MASKS: SpecFileMask[] = [
  {
    component: "diff-view",
    state: "toolbar",
    mask: ".x-diff-view-seg (specimen) and the segmented-control group (ours)",
    reason:
      "The specimen toggle is a bespoke 126 px subtle-track pill; the contract composes the real segmented-control (137 px, bordered, brand tint). Raw diff inside the box 4121 to 4358 px.",
  },
];
