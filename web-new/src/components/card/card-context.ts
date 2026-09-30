import { createContext, use } from "react";

import type { Unavailable } from "@/lib/types";

export type CardGroupContextValue = {
  variant: "link" | "choice";
  value: string | null;
  tabValue: string | null;
  select: (value: string) => void;
  register: (value: string, disabled: boolean) => () => void;
  unavailable: Unavailable | undefined;
  disabled: boolean;
};

export const CardGroupContext = createContext<CardGroupContextValue | null>(
  null,
);
export const useCardGroup = () => use(CardGroupContext);

/** True inside a Card: nesting is a dev warning (CRD-02). */
export const CardNestingContext = createContext(false);
