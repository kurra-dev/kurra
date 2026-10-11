import { createContext, useContext, type ReactNode } from "react";

export type Level = { key: string; title: string; content: ReactNode };
export type LevelsApi = {
  depth: number;
  push: (level: Level) => void;
  pop: () => void;
};
export const LevelsCtx = createContext<LevelsApi | null>(null);

/** A submenu item on the sheet drills in instead of opening a second surface (R-01). */
export function useAnchoredSheetLevels(): LevelsApi {
  const api = useContext(LevelsCtx);
  if (!api) {
    throw new Error(
      "useAnchoredSheetLevels must be used within AnchoredOverlayLevels",
    );
  }
  return api;
}
