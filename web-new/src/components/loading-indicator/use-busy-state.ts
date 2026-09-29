import { useMemo } from "react";

import { useDelayedFlag, type DelayedFlagOptions } from "@/hooks";

export type BusyState = {
  readonly shown: boolean;
  readonly props: {
    readonly "aria-busy"?: true;
    readonly "aria-disabled"?: true;
    readonly "data-loading"?: "";
  };
  guard<E extends { preventDefault(): void }>(
    handler?: (event: E) => void,
  ): (event: E) => void;
};

const BUSY_PROPS = {
  "aria-busy": true,
  "aria-disabled": true,
  "data-loading": "",
} as const;

/** Busy semantics apply at once (LDG-02); `shown` (the spinner) follows the 300 ms and 500 ms rule (LDG-01). */
export function useBusyState(
  loading: boolean,
  options?: DelayedFlagOptions,
): BusyState {
  const shown = useDelayedFlag(loading, options);
  return useMemo<BusyState>(
    () => ({
      shown,
      props: loading ? BUSY_PROPS : {},
      guard: (handler) => (event) => {
        if (loading) {
          event.preventDefault();
          return;
        }
        handler?.(event);
      },
    }),
    [loading, shown],
  );
}
