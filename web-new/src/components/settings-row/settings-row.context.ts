import { createContext, useContext, type ReactNode } from "react";

export type SettingsRowContext = {
  controlId: string;
  labelId: string;
  descriptionId: string;
  messageId: string;
  label: string;
  invalid: boolean;
  apply: "immediate" | "save";
  controlRef: (node: HTMLElement | null) => void;
};

export const RowContext = createContext<SettingsRowContext | null>(null);

export function useRowContext(part: string): SettingsRowContext {
  const ctx = useContext(RowContext);
  if (!ctx) throw new Error(`${part} must be used inside SettingsRow.`);
  return ctx;
}

export const GroupContext = createContext<{
  apply: "immediate" | "save";
} | null>(null);

export type Extras = {
  readOnly: boolean;
  unavailable: { reason: ReactNode } | undefined;
};
export const ControlExtras = createContext<Extras>({
  readOnly: false,
  unavailable: undefined,
});
