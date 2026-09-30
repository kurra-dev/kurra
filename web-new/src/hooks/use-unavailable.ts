import type { ReactNode } from "react";

import type { Unavailable } from "@/lib/types";

export type UnavailableState = {
  blocked: boolean;
  /** The reason as text; a non-string reason has no tooltip (TIP-01). */
  reason: string | undefined;
  /** Attributes CC-27 puts on the control; spread onto the element. */
  attrs: {
    "aria-disabled"?: true;
    "data-disabled"?: "";
    "data-unavailable"?: "";
  };
  /** Call first in an activation handler: prevents the default and returns true while blocked. */
  block: (event: { preventDefault: () => void }) => boolean;
};

/** CC-27: the shared `unavailable` behavior. `disabled` alone marks `data-disabled` only. */
export function useUnavailable(
  unavailable: Unavailable | undefined,
  disabled = false,
): UnavailableState {
  const blocked = unavailable !== undefined;
  const reason: ReactNode = unavailable?.reason;
  return {
    blocked,
    reason: typeof reason === "string" ? reason : undefined,
    attrs: {
      ...(blocked ? { "aria-disabled": true as const } : {}),
      ...(blocked || disabled ? { "data-disabled": "" as const } : {}),
      ...(blocked ? { "data-unavailable": "" as const } : {}),
    },
    block: (event) => {
      if (blocked) event.preventDefault();
      return blocked;
    },
  };
}
