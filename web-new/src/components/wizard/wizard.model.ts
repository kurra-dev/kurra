import type { WizardStepData, WizardStepState } from "./wizard.types";

export const WIZARD_SUMMARY = "summary" as const;

/** Index of the current step; the summary sits after the last step. */
export function indexOf(
  steps: readonly WizardStepData[],
  value: string,
): number {
  if (value === WIZARD_SUMMARY) return steps.length;
  return Math.max(
    0,
    steps.findIndex((s) => s.id === value),
  );
}

/** invalid gives error; else outcome; else position. */
export function resolveState(
  step: WizardStepData,
  position: number,
  index: number,
): WizardStepState {
  if (step.invalid) return "error";
  if (step.outcome) return step.outcome;
  if (position < index) return "complete";
  if (position === index) return "current";
  return "upcoming";
}

/** The `data-state` twin (CC-19): position only, error, skipped and locked stay in the name and glyph. */
export function positionState(
  position: number,
  index: number,
): "complete" | "current" | "upcoming" {
  if (position < index) return "complete";
  if (position === index) return "current";
  return "upcoming";
}

/** Only completed, skipped and locked steps are interactive (WIZ-04). */
export const isInteractive = (state: WizardStepState): boolean =>
  state === "complete" || state === "skipped" || state === "locked";

/** Floored, like the other meters, so a full bar means done. */
export const progressRatio = (reached: number, total: number): number =>
  Math.floor((reached / total) * 100) / 100;

const BAD_FINISH = /^\s*(next|done)\s*$/i;
export const isBadFinishLabel = (label: string): boolean =>
  BAD_FINISH.test(label);
