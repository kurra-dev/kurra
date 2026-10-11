import { createContext, useContext } from "react";

import type { RadioUnavailable } from "./radio.types";

export type RadioInfo = {
  value: string;
  caution: boolean;
  labelLength: number | null;
};

export type RadioGroupContextValue = {
  labelId: string;
  setHasLabel: (has: boolean) => void;
  unavailable: RadioUnavailable | undefined;
  register: (id: string, info: RadioInfo) => () => void;
};

export const RadioGroupContext = createContext<RadioGroupContextValue | null>(
  null,
);

export function useRadioGroupContext(part: string): RadioGroupContextValue {
  const ctx = useContext(RadioGroupContext);
  if (!ctx) throw new Error(`${part} must be rendered inside a RadioGroup.`);
  return ctx;
}
