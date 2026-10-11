/** Marks the parts the root walks the children for (avoids import cycles between parts). */
export const KIND = Symbol("combobox-kind");

export type PartKind =
  "content" | "item" | "group" | "empty" | "loading" | "error" | "status";

export function kindOf(type: unknown): PartKind | undefined {
  if (typeof type !== "function" && typeof type !== "object") return undefined;
  return (type as { [KIND]?: PartKind } | null)?.[KIND];
}

export function tag<T extends object>(component: T, kind: PartKind): T {
  Object.defineProperty(component, KIND, { value: kind });
  return component;
}
