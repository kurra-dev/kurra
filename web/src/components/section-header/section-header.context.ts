import { createContext, useContext, type ReactElement } from "react";

import {
  useSectionHeaderMessages,
  type SectionHeaderMessages,
} from "./section-header.messages";
import type {
  SectionHeaderCountProps,
  SectionHeaderVariant,
} from "./section-header.types";

export type SectionHeaderContextValue = {
  variant: SectionHeaderVariant;
  collapsible: boolean;
  open: boolean;
  controls: string | undefined;
  toggle: () => void;
  /** The count part, rendered inside the heading so its name reads "Packages, 5". */
  count: ReactElement<SectionHeaderCountProps> | null;
  messages: SectionHeaderMessages;
};

type StoredValue = Omit<SectionHeaderContextValue, "messages"> & {
  messages: SectionHeaderMessages | null;
};

const fallback: StoredValue = {
  variant: "plain",
  collapsible: false,
  open: true,
  controls: undefined,
  toggle: () => undefined,
  count: null,
  messages: null,
};

export const SectionHeaderContext = createContext<StoredValue>(fallback);

export function useSectionHeader(): SectionHeaderContextValue {
  const value = useContext(SectionHeaderContext);
  const defaults = useSectionHeaderMessages();
  return { ...value, messages: value.messages ?? defaults };
}
