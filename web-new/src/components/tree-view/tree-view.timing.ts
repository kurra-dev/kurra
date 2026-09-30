import { createContext } from "react";

import { LOADING_DELAY_MS, LOADING_MIN_MS } from "@/hooks";

/** Loading timing (G-62). A test seam: states and tests provide a shorter delay; not exported publicly. */
export const TreeTimingContext = createContext({
  delay: LOADING_DELAY_MS,
  min: LOADING_MIN_MS,
});
