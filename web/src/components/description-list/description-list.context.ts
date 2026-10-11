import { createContext, useContext } from "react";

import type { DescriptionListMessages } from "./description-list.messages";

export type DescriptionListContextValue = {
  variant: "inline" | "stacked" | "grid";
  loading: boolean;
  messages: DescriptionListMessages;
};

export const DescriptionListContext =
  createContext<DescriptionListContextValue | null>(null);

export const useDescriptionList = () => useContext(DescriptionListContext);
