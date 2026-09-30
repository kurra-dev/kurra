import type { ReactNode } from "react";

export type FormErrors = Readonly<Record<string, ReactNode>>;
export type CreateEditMode = { kind: "create" } | { kind: "edit" };
export type CreateEditContainer = "dialog" | "page" | "drawer";

/** A summary appears from this many invalid fields (CEF-04). */
export const ERROR_SUMMARY_MIN = 3 as const;

/** CEF-01: 1 to 5 fields is a dialog, 6 or more a page (or drawer). */
export function chooseCreateEditContainer(
  fieldCount: number,
): "dialog" | "page" {
  return fieldCount <= 5 ? "dialog" : "page";
}

export const hasError = (value: ReactNode): boolean =>
  value !== undefined && value !== null && value !== false && value !== "";

export const isPromise = (value: unknown): value is Promise<unknown> =>
  typeof (value as { then?: unknown } | null)?.then === "function";

/** Serialized FormData: the dirty flag compares two of these (CC-23(1)). */
export function snapshotOf(form: HTMLFormElement): string {
  return JSON.stringify(
    Array.from(new FormData(form).entries(), ([key, value]) => [
      key,
      typeof value === "string" ? value : `${value.name}:${value.size}`,
    ]),
  );
}
