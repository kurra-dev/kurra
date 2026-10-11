import { createContext } from "react";

import type { StickyStore } from "./sticky-store";

export const StickyContext = createContext<StickyStore | null>(null);
