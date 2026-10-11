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

/**
 * One create or edit form in the container the contract picks for its control count (CEF-01): a dialog for five or fewer, a page
 * (the screen replaces its list with it) for six or more. The title and description belong to the dialog; the screen's own
 * header carries them on the page.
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
  if (chooseCreateEditContainer(form.fieldCount) === "page") {
    if (!open) return null;
    return (
      <CreateEditPage
        container="page"
        {...form}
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
