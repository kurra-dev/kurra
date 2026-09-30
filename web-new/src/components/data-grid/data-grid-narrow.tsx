import { useState, type FormEvent, type ReactNode } from "react";

import { Button } from "@/components/button";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { Field, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Table, type TableColumn, type TableProps } from "@/components/table";
import { TextInput } from "@/components/text-input";

import type { AnyColumn, AnyRow } from "./data-grid-model";
import type { GridMessages } from "./data-grid.messages";
import type { GridCellRef, GridSort } from "./data-grid.types";

export type NarrowFormProps = {
  columns: readonly AnyColumn[];
  rows: readonly AnyRow[];
  getRowLabel: (row: AnyRow) => string;
  renderContent: (row: AnyRow, column: AnyColumn) => ReactNode;
  messages: GridMessages;
  status: "ready" | "loading" | "error";
  error?: { message: ReactNode; onRetry?: () => void };
  ariaLabel?: string;
  ariaLabelledBy?: string;
  density: "comfortable" | "compact";
  sort: GridSort | null;
  onSortChange: (sort: GridSort | null) => void;
  selectionMode: "none" | "multiple";
  selected: readonly string[];
  onSelectedChange: (ids: readonly string[]) => void;
  /** Editable variant: cell editing moves to a row drawer (GRD-07). */
  editor?: {
    onCommit: (cell: GridCellRef, value: string) => void | Promise<void>;
    onCancel?: () => void;
  };
};

function toTableColumns(
  columns: readonly AnyColumn[],
  renderContent: NarrowFormProps["renderContent"],
): TableColumn<AnyRow>[] {
  return columns.map((c, index) => {
    const base = {
      id: c.id,
      header: c.header,
      cell: (row: AnyRow) => renderContent(row, c),
      sortable: c.sortable,
      identity: index === 0,
    };
    if (c.kind === "status")
      return {
        ...base,
        kind: "status" as const,
        priority: 1 as const,
        sortable: undefined,
        statusLabel: (row: AnyRow) => String(c.getValue?.(row) ?? c.header),
      };
    if (c.kind === "numeric")
      return { ...base, kind: "numeric" as const, priority: c.priority };
    return {
      ...base,
      kind: "text" as const,
      priority: c.priority,
      mono: c.mono,
    };
  }) as TableColumn<AnyRow>[];
}

/** GRD-07: below 720 the grid is not rendered; the same columns become a table with two-line rows. */
export function NarrowForm(props: NarrowFormProps) {
  const {
    columns,
    rows,
    getRowLabel,
    renderContent,
    messages: m,
    status,
    error,
    ariaLabel,
    ariaLabelledBy,
    density,
    sort,
    onSortChange,
    selectionMode,
    selected,
    onSelectedChange,
    editor,
  } = props;
  const [editing, setEditing] = useState<string | null>(null);
  const editRow = rows.find((r) => r.id === editing) ?? null;
  const editable = columns.filter(
    (c) => c.getValue && (c.sensitivity ?? "none") === "none",
  );
  const tableColumns = toTableColumns(columns, renderContent);
  if (editor)
    tableColumns.push({
      id: "data-grid-edit",
      header: m.actionsHeader,
      kind: "actions",
      priority: 1,
      cell: (row: AnyRow) => (
        <IconButton
          variant="ghost"
          aria-label={m.editRowLabel(getRowLabel(row))}
          onClick={() => setEditing(row.id)}
        >
          <Icon name="edit" size={16} />
        </IconButton>
      ),
    } as TableColumn<AnyRow>);
  const nameProps = ariaLabelledBy
    ? { "aria-labelledby": ariaLabelledBy }
    : { "aria-label": ariaLabel ?? "" };
  const statusProps =
    status === "error"
      ? {
          status: "error" as const,
          error: error ?? { message: "" },
        }
      : { status };

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!editRow) return;
    const data = new FormData(event.currentTarget);
    for (const c of editable) {
      const next = String(data.get(c.id) ?? "");
      if (next !== String(c.getValue?.(editRow) ?? ""))
        await editor?.onCommit({ rowId: editRow.id, columnId: c.id }, next);
    }
    setEditing(null);
  };
  const close = () => {
    editor?.onCancel?.();
    setEditing(null);
  };

  const tableProps = {
    ...nameProps,
    ...statusProps,
    density,
    columns: tableColumns,
    rows,
    getRowLabel,
    virtualize: false,
    sort,
    onSortChange,
    ...(selectionMode === "multiple"
      ? { selectionMode: "multiple", selected, onSelectedChange }
      : {}),
    empty: {
      variant: "no-data",
      title: m.emptyLabel,
      description: m.emptyDescription,
    },
    onRowActivate: editor ? (row: AnyRow) => setEditing(row.id) : undefined,
    className: "rounded-panel",
  } as unknown as TableProps<AnyRow>;

  return (
    <div data-slot="data-grid-narrow">
      <Table {...tableProps} />
      {editor ? (
        <Drawer
          open={editRow !== null}
          onOpenChange={(open) => {
            if (!open) close();
          }}
        >
          <DrawerContent>
            <DrawerHeader>
              <DrawerTitle>
                {editRow ? m.editorTitle(getRowLabel(editRow)) : ""}
              </DrawerTitle>
              <DrawerDescription>{ariaLabel ?? ""}</DrawerDescription>
            </DrawerHeader>
            <DrawerBody>
              <form id="data-grid-row-editor" onSubmit={submit}>
                {editRow
                  ? editable.map((c) => (
                      <Field key={c.id}>
                        <FieldLabel>{c.header}</FieldLabel>
                        <TextInput
                          name={c.id}
                          defaultValue={String(c.getValue?.(editRow) ?? "")}
                        />
                      </Field>
                    ))
                  : null}
              </form>
            </DrawerBody>
            <DrawerFooter>
              <Button variant="secondary" onClick={close}>
                {m.cancelLabel}
              </Button>
              <Button
                variant="primary"
                type="submit"
                form="data-grid-row-editor"
              >
                {m.saveLabel}
              </Button>
            </DrawerFooter>
          </DrawerContent>
        </Drawer>
      ) : null}
    </div>
  );
}
