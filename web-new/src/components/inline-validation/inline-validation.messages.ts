import { useMemo } from "react";

export type InlineValidationMessages = Record<never, never>;

/** The component has no default copy: every string is the caller's, and the caller translates it. */
export function useInlineValidationMessages(): InlineValidationMessages {
  return useMemo(() => ({}), []);
}
