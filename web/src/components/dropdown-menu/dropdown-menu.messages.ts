import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type DropdownMenuMessages = {
  rowActionsLabel: (rowName: string) => string;
  drillBackLabel: string;
  noResults: string;
  /** Announced through the live region as the search narrows the list. */
  resultCount: (count: number) => string;
  /** Sheet title when neither the content nor the trigger has a name. */
  menuLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDropdownMenuMessages(): DropdownMenuMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      rowActionsLabel: (rowName) =>
        t({
          id: "dropdown-menu.row-actions-label",
          message: `Actions for ${{ rowName }}`,
          comment:
            "Accessible name of the menu button at the end of a table row. The placeholder is the name of the row, for example Actions for lodash.",
        }),
      drillBackLabel: t({
        id: "dropdown-menu.drill-back-label",
        message: "Back",
        comment:
          "Button inside a menu that returns from a submenu to the previous menu level.",
      }),
      noResults: t({
        id: "dropdown-menu.no-results",
        message: "No results",
        comment:
          "Shown in a menu when what the reader typed in the menu search matches no item.",
      }),
      resultCount: (count) =>
        t({
          id: "dropdown-menu.result-count",
          message: plural(count, { one: "# result", other: "# results" }),
          comment:
            "Announced to screen readers as the menu search narrows the list, for example 3 results.",
        }),
      menuLabel: t({
        id: "dropdown-menu.menu-label",
        message: "Menu",
        comment:
          "Accessible name and title of a menu shown as a full-width sheet, used when the menu and its button have no name of their own.",
      }),
    }),
    [t],
  );
}
