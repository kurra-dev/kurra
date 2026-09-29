import { createContext, useContext, type ReactElement } from "react";

import {
  sectionHeaderMessages,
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
  /** The count part, rendered inside the heading so its name reads "Needs review, 5". */
  count: ReactElement<SectionHeaderCountProps> | null;
  messages: SectionHeaderMessages;
};

const fallback: SectionHeaderContextValue = {
  variant: "plain",
  collapsible: false,
  open: true,
  controls: undefined,
  toggle: () => undefined,
  count: null,
  messages: sectionHeaderMessages,
};

export const SectionHeaderContext =
  createContext<SectionHeaderContextValue>(fallback);

export const useSectionHeader = () => useContext(SectionHeaderContext);
