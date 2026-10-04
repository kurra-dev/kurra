import { numberFormat } from "@/lib/i18n";

// Default English copy (CC-36).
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

const number = numberFormat();
const plural = (n: number, one: string, many: string) =>
  `${number.format(n)} ${n === 1 ? one : many}`;

export const gridMessages: GridMessages = {
  chooserLabel: "Columns",
  resetColumnsLabel: "Reset to default",
  resizeLabel: (header) => `Resize ${header}`,
  selectRowLabel: (label) => `Select ${label}`,
  selectAllLabel: "Select all rows on this page",
  matrixCellLabel: (row, column) => `${row}, ${column}`,
  statusStrip: (rows, hiddenColumns) =>
    [
      rows > 0 ? `${plural(rows, "row", "rows")} selected` : null,
      hiddenColumns > 0
        ? `${plural(hiddenColumns, "column", "columns")} hidden`
        : null,
    ]
      .filter(Boolean)
      .join(", "),
  resizeReadout: (width) => `${number.format(width)} px`,
  readOnlyLabel: "Read only",
  alwaysShownLabel: (header) => `${header}, always shown`,
  moveUpLabel: (header) => `Move ${header} up`,
  moveDownLabel: (header) => `Move ${header} down`,
  emptyLabel: "No rows to show",
  emptyDescription: "Rows appear here when there is data.",
  retryLabel: "Retry",
  rangeMenuLabel: "Range actions",
  editRowLabel: (label) => `Edit ${label}`,
  actionsHeader: "Actions",
  editorTitle: (label) => `Edit ${label}`,
  saveLabel: "Save",
  cancelLabel: "Cancel",
  loadingLabel: "Loading",
};
