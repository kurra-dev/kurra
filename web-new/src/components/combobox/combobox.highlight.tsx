import type { ReactNode } from "react";

import { matchRange } from "./combobox.match";
import { markClass } from "./combobox.variants";

/** The label with the matched substring in a `mark` (weight, not colour alone, CMB-11). */
export function highlight(label: string, query: string): ReactNode {
  const range = matchRange(label, query);
  if (!range) return label;
  const [from, to] = range;
  return (
    <>
      {label.slice(0, from)}
      <mark className={markClass}>{label.slice(from, to)}</mark>
      {label.slice(to)}
    </>
  );
}
