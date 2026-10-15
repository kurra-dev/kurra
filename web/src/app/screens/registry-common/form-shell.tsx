import type { ReactNode } from "react";

import {
  CreateEditDialog,
  CreateEditPage,
  chooseCreateEditContainer,
  type CreateEditBaseProps,
  type CreateEditSuccess,
} from "@/components/create-edit-form";

type Shared = Omit<CreateEditBaseProps, "fieldCount" | "scope" | "children"> & {
  fieldCount: number;
  scope: ReactNode;
  children: ReactNode;
};

export type RegistryFormShellProps = Shared & {
  title: string;
  description: string;
  /** Dialog only: whether it is showing. A page is mounted by the screen only while it is open. */
  open: boolean;
  /** Closed without saving, or (a dialog) closed after saving. A page closes itself by the screen moving on. */
  onOpenChange: (open: boolean) => void;
  /** After a successful save, once the toast is queued. */
  onSuccess: (result: CreateEditSuccess) => void | Promise<void>;
  size?: "md" | "lg";
};

/** The control count from which the contract puts a form on a page (CEF-01). */
const PAGE_MIN_FIELDS = 6;

/**
 * One create or edit form. A registry's Edit form is always a page (the screen replaces its list with it), whatever its control
 * count, so every registry is edited the same way; the contract's rule (CEF-01) is that six or more controls make a page, so
 * the count it checks is raised to that. Add follows the contract: a dialog for five or fewer controls, a page for more. The
 * title and description belong to the dialog; the screen's own header carries them on the page.
 */
export function RegistryFormShell({
  title,
  description,
  open,
  onOpenChange,
  onSuccess,
  size = "lg",
  ...form
}: RegistryFormShellProps) {
  const editing = form.mode?.kind === "edit";
  if (editing || chooseCreateEditContainer(form.fieldCount) === "page") {
    if (!open) return null;
    return (
      <CreateEditPage
        container="page"
        {...form}
        fieldCount={Math.max(form.fieldCount, PAGE_MIN_FIELDS)}
        onCancel={() => onOpenChange(false)}
        onSuccess={async (result) => {
          await onSuccess(result);
          onOpenChange(false);
        }}
      />
    );
  }
  return (
    <CreateEditDialog
      {...form}
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      description={description}
      onSuccess={onSuccess}
      size={size}
    />
  );
}
