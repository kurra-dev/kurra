import { createContext, useContext, type RefObject } from "react";

import { warnOnce } from "@/hooks";

import type { FormErrors } from "./create-edit-form.logic";

export type CreateEditFormContext = {
  dirty: boolean;
  errors: FormErrors;
  submitting: boolean;
  /** Focus the first focusable inside the Field registered under `name` (G-98). */
  focusField: (name: string) => void;
};

export type FieldEntry = { id: string; el: RefObject<HTMLElement | null> };

export type CreateEditInternals = {
  register: (name: string, entry: FieldEntry) => () => void;
};

export const CreateEditCtx = createContext<CreateEditFormContext | null>(null);
export const CreateEditInternalsCtx = createContext<CreateEditInternals | null>(
  null,
);

const EMPTY: CreateEditFormContext = {
  dirty: false,
  errors: {},
  submitting: false,
  focusField: () => undefined,
};

export function useCreateEditForm(): CreateEditFormContext {
  const ctx = useContext(CreateEditCtx);
  if (!ctx) {
    warnOnce(
      "create-edit-outside",
      "useCreateEditForm needs a CreateEditDialog or CreateEditPage above it.",
    );
    return EMPTY;
  }
  return ctx;
}
