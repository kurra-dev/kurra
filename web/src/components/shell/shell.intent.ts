import { useCallback, useEffect, useRef } from "react";

import { FLYOUT_CLOSE_MS, FLYOUT_OPEN_MS } from "./shell.model";
import type { ShellSectionId } from "./shell.types";

/** Hover intent (SHL-11): open after 100 ms over the item, close 200 ms after the pointer left item and flyout. */
export function useFlyoutIntent(
  setOpenId: (id: ShellSectionId | null) => void,
) {
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const clear = useCallback(() => clearTimeout(timer.current), []);
  useEffect(() => clear, [clear]);
  return {
    enter: (id: ShellSectionId) => {
      clear();
      timer.current = setTimeout(() => setOpenId(id), FLYOUT_OPEN_MS);
    },
    hold: clear,
    leave: () => {
      clear();
      timer.current = setTimeout(() => setOpenId(null), FLYOUT_CLOSE_MS);
    },
  };
}
