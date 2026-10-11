import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type CheckboxMessages = {
  selectRowLabel: (name: string) => string;
  selectAllLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCheckboxMessages(): CheckboxMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      selectRowLabel: (name) =>
        t({
          id: "checkbox.select-row-label",
          message: `Select ${{ name }}`,
          comment:
            "Accessible name of the checkbox that selects one table row. Select is a verb. The name identifies the row, for example a package name.",
        }),
      selectAllLabel: t({
        id: "checkbox.select-all-label",
        message: "Select all rows on this page",
        comment:
          "Accessible name of the table header checkbox that selects every row on the current page of results.",
      }),
    }),
    [t],
  );
}
