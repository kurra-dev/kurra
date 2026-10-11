import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type GridMessages = {
  chooserLabel: string;
  resetColumnsLabel: string;
  resizeLabel: (header: string) => string;
  selectRowLabel: (label: string) => string;
  selectAllLabel: string;
  matrixCellLabel: (row: string, column: string) => string;
  statusStrip: (rows: number, hiddenColumns: number) => string;
  resizeReadout: (width: number) => string;
  readOnlyLabel: string;
  /** Chooser row for a priority 1 column: "Action, always shown". */
  alwaysShownLabel: (header: string) => string;
  moveUpLabel: (header: string) => string;
  moveDownLabel: (header: string) => string;
  emptyLabel: string;
  emptyDescription: string;
  retryLabel: string;
  rangeMenuLabel: string;
  editRowLabel: (label: string) => string;
  actionsHeader: string;
  editorTitle: (label: string) => string;
  saveLabel: string;
  cancelLabel: string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useGridMessages(): GridMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const selectedRows = (count: number) =>
      t({
        id: "data-grid.selected-rows",
        message: plural(count, { one: "# selected", other: "# selected" }),
        comment:
          "Number of selected rows, shown in the status line under a grid, for example 3 selected.",
      });
    const hiddenColumns = (count: number) =>
      t({
        id: "data-grid.hidden-columns",
        message: plural(count, {
          one: "# column hidden",
          other: "# columns hidden",
        }),
        comment:
          "Number of columns the reader has hidden, shown in the status line under a grid.",
      });
    return {
      chooserLabel: t({
        id: "data-grid.chooser-label",
        message: "Columns",
        comment:
          "Button, popover title and list name for choosing which grid columns are shown.",
      }),
      resetColumnsLabel: t({
        id: "data-grid.reset-columns-label",
        message: "Reset columns",
        comment:
          "Button in the column chooser that shows the default columns again, in the default order.",
      }),
      resizeLabel: (header) =>
        t({
          id: "data-grid.resize-label",
          message: `Resize ${{ header }}`,
          comment:
            "Accessible name of the drag handle that changes a column's width. The placeholder is the column header.",
        }),
      selectRowLabel: (label) =>
        t({
          id: "data-grid.select-row-label",
          message: `Select ${{ label }}`,
          comment:
            "Accessible name of a row checkbox. The placeholder is the row's name.",
        }),
      selectAllLabel: t({
        id: "data-grid.select-all-label",
        message: "Select all rows on this page",
        comment:
          "Accessible name of the checkbox in the grid header that selects every row on the current page.",
      }),
      matrixCellLabel: (row, column) =>
        t({
          id: "data-grid.matrix-cell-label",
          message: `${{ row }}, ${{ column }}`,
          comment:
            "Accessible name of a cell in a matrix grid: the row name, then the column name, for example a role and a permission.",
        }),
      statusStrip: (rows, hidden) =>
        format.list(
          [
            ...(rows > 0 ? [selectedRows(rows)] : []),
            ...(hidden > 0 ? [hiddenColumns(hidden)] : []),
          ],
          { type: "unit" },
        ),
      resizeReadout: (width) =>
        t({
          id: "data-grid.resize-readout",
          message: `${{ width: format.number(width) }} px`,
          comment:
            "Column width in pixels shown while dragging a resize handle, for example 240 px. px means pixels.",
        }),
      readOnlyLabel: t({
        id: "data-grid.read-only-label",
        message: "Read only",
        comment:
          "Marks a grid cell or column that can be viewed but not changed.",
      }),
      alwaysShownLabel: (header) =>
        t({
          id: "data-grid.always-shown-label",
          message: `${{ header }}, always shown`,
          comment:
            "Column chooser entry for a column that can't be hidden. The placeholder is the column header.",
        }),
      moveUpLabel: (header) =>
        t({
          id: "data-grid.move-up-label",
          message: `Moved ${{ header }} up`,
          comment:
            "Announced to screen readers after a column moves one place earlier in the column chooser list.",
        }),
      moveDownLabel: (header) =>
        t({
          id: "data-grid.move-down-label",
          message: `Moved ${{ header }} down`,
          comment:
            "Announced to screen readers after a column moves one place later in the column chooser list.",
        }),
      emptyLabel: t({
        id: "data-grid.empty-label",
        message: "No rows to show",
        comment: "Title shown when a grid has no rows.",
      }),
      emptyDescription: t({
        id: "data-grid.empty-description",
        message: "Rows appear here when data is available.",
        comment: "Explains the empty grid state.",
      }),
      retryLabel: t({
        id: "data-grid.retry-label",
        message: "Try again",
        comment: "Button that repeats a grid load that failed.",
      }),
      rangeMenuLabel: t({
        id: "data-grid.range-menu-label",
        message: "Actions for selected cells",
        comment:
          "Accessible name of the menu of actions for a range of selected grid cells.",
      }),
      editRowLabel: (label) =>
        t({
          id: "data-grid.edit-row-label",
          message: `Edit ${{ label }}`,
          comment:
            "Accessible name of the button or field that edits a row or cell. The placeholder names the row, or the row and column.",
        }),
      actionsHeader: t({
        id: "data-grid.actions-header",
        message: "Actions",
        comment:
          "Screen reader only name of the column that holds row actions.",
      }),
      editorTitle: (label) =>
        t({
          id: "data-grid.editor-title",
          message: `Edit ${{ label }}`,
          comment:
            "Title of the sheet that edits one row on a narrow screen. The placeholder is the row's name.",
        }),
      saveLabel: t({
        id: "data-grid.save-label",
        message: "Save changes",
        comment: "Button that saves the edits made in the row editor.",
      }),
      cancelLabel: t({
        id: "data-grid.cancel-label",
        message: "Cancel",
        comment: "Button that closes the row editor without saving.",
      }),
      loadingLabel: t({
        id: "data-grid.loading-label",
        message: "Loading rows",
        comment: "Screen reader text while the grid's rows load.",
      }),
    };
  }, [t, format]);
}
