import type { FilterValue } from "./toolbar.types";

export const hasValue = (value: FilterValue): boolean =>
  Array.isArray(value) ? value.length > 0 : value !== null && value !== "";
