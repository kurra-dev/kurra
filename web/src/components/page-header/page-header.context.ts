import { createContext, useContext, type RefObject } from "react";

import type { PageHeaderMessages } from "./page-header.messages";
import type { PageHeaderVariant } from "./page-header.types";

export type PageHeaderContextValue = {
  status: "ready" | "loading" | "error";
  variant: PageHeaderVariant;
  messages: PageHeaderMessages;
  titleRef: RefObject<HTMLHeadingElement | null>;
};

export const PageHeaderContext = createContext<PageHeaderContextValue | null>(
  null,
);

export function usePageHeader(part: string): PageHeaderContextValue {
  const ctx = useContext(PageHeaderContext);
  if (!ctx) throw new Error(`${part} must be rendered inside PageHeader.`);
  return ctx;
}
