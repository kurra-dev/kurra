import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type NumberInputMessages = {
  notANumber: string;
  outOfRange: (range: { min?: number; max?: number }) => string;
  decreaseLabel: (name: string) => string;
  increaseLabel: (name: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useNumberInputMessages(): NumberInputMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      notANumber: t({
        id: "number-input.not-a-number",
        message: "Enter a number using digits only.",
        comment:
          "Validation message when the text in a number field isn't a number.",
      }),
      // The bounds are shown as typed (no grouping): the field only accepts plain digits.
      outOfRange: ({ min, max }) =>
        min !== undefined && max !== undefined
          ? t({
              id: "number-input.out-of-range",
              message: `Enter a number from ${{ min }} to ${{ max }}.`,
              comment:
                "Validation message when a number is outside the allowed range. Both bounds are included.",
            })
          : min !== undefined
            ? t({
                id: "number-input.below-minimum",
                message: `Enter a number that is ${{ min }} or more.`,
                comment:
                  "Validation message when a number is below the allowed minimum, which is included.",
              })
            : t({
                id: "number-input.above-maximum",
                message: `Enter a number that is ${{ max }} or less.`,
                comment:
                  "Validation message when a number is above the allowed maximum, which is included.",
              }),
      decreaseLabel: (name) =>
        t({
          id: "number-input.decrease-label",
          message: `Decrease ${{ name }}`,
          comment:
            "Accessible name of the button that lowers a number, for example Decrease Token lifetime. The name is the field label.",
        }),
      increaseLabel: (name) =>
        t({
          id: "number-input.increase-label",
          message: `Increase ${{ name }}`,
          comment:
            "Accessible name of the button that raises a number, for example Increase Token lifetime. The name is the field label.",
        }),
    }),
    [t],
  );
}
