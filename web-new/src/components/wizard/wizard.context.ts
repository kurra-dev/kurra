import { createContext, useContext } from "react";

import type { WizardMessages } from "./wizard.messages";
import type { WizardContext, WizardRenderLink } from "./wizard.types";

export type Internal = WizardContext & {
  messages: WizardMessages;
  summary: boolean;
  pending: boolean;
  finishLabel: string;
  renderLink: WizardRenderLink | undefined;
  go: (id: string) => void;
  back: () => void;
  skip: () => void;
  advance: () => void;
  cont: () => Promise<void> | void;
  cancel: () => void;
};

export const Ctx = createContext<Internal | null>(null);

export function useInternal(part: string): Internal {
  const ctx = useContext(Ctx);
  if (!ctx) throw new Error(`${part} must be used inside <Wizard>.`);
  return ctx;
}

/** Public: the current step id, its index and each step's resolved state. Throws outside `Wizard` (CC-10). */
export function useWizard(): WizardContext {
  const { current, index, total, steps, state } = useInternal("useWizard");
  return { current, index, total, steps, state };
}
