import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type NumericStepperMessages = {
  decreaseLabel: (label: string) => string;
  increaseLabel: (label: string) => string;
  atMinimum: (min: number) => string;
  atMaximum: (max: number) => string;
  invalidNumber: (min: number, max: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useNumericStepperMessages(): NumericStepperMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      decreaseLabel: (label) =>
        t({
          id: "numeric-stepper.decrease-label",
          message: `Decrease ${{ label }}`,
          comment:
            "Accessible name of the button that lowers the value, for example Decrease Versions to keep. The label is the field label.",
        }),
      increaseLabel: (label) =>
        t({
          id: "numeric-stepper.increase-label",
          message: `Increase ${{ label }}`,
          comment:
            "Accessible name of the button that raises the value, for example Increase Versions to keep. The label is the field label.",
        }),
      // Bounds are whole numbers of at most 99 apart, so they are shown without grouping.
      atMinimum: (min) =>
        t({
          id: "numeric-stepper.at-minimum",
          message: `The minimum is ${{ min }}.`,
          comment:
            "Hint shown when the value is at its lowest allowed number, which is the number given.",
        }),
      atMaximum: (max) =>
        t({
          id: "numeric-stepper.at-maximum",
          message: `The maximum is ${{ max }}.`,
          comment:
            "Hint shown when the value is at its highest allowed number, which is the number given.",
        }),
      invalidNumber: (min, max) =>
        t({
          id: "numeric-stepper.invalid-number",
          message: `Enter a whole number from ${{ min }} to ${{ max }}.`,
          comment:
            "Validation message when the typed text isn't a whole number within the allowed range. Both bounds are included.",
        }),
    }),
    [t],
  );
}
