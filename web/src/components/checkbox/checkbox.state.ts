export type CheckedState = boolean | "indeterminate";

/** Derives the parent state from a child count (CHK-07). */
export function getGroupCheckedState(
  checkedCount: number,
  total: number,
): CheckedState {
  if (checkedCount <= 0) return false;
  return checkedCount >= total ? true : "indeterminate";
}
