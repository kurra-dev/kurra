import type { ComponentProps, ReactElement, ReactNode } from "react";

import type { AccessibleName } from "@/lib/types";

import type { TabsMessages } from "./tabs.messages";

export type TabsVariant = "page" | "panel";

export type TabItem = {
  id: string;
  label: string;
  href: string;
  count?: number | "loading" | null;
  /** Governance only (TAB-08). */
  attention?: boolean;
  /** The person can never use it: omitted everywhere (TAB-09). */
  hidden?: boolean;
  unavailable?: { reason: ReactNode };
  locked?: { reason?: ReactNode };
};

export type TabsLinkRenderProps = Omit<ComponentProps<"a">, "href"> & {
  href: string;
};
export type TabsRenderLink = (props: TabsLinkRenderProps) => ReactElement;

type TabsCommon = { messages?: Partial<TabsMessages> };

export type TabsPageProps = Omit<
  ComponentProps<"nav">,
  "aria-label" | "aria-labelledby" | "children"
> &
  TabsCommon &
  AccessibleName & {
    variant?: "page";
    items: readonly TabItem[];
    current?: string | null;
    renderLink?: TabsRenderLink;
  };

export type TabsPanelProps = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange" | "dir"
> &
  TabsCommon & {
    variant: "panel";
    dir?: "ltr" | "rtl";
    value: string;
    onValueChange: (value: string) => void;
    activationMode?: "automatic";
  };

export type TabsProps = TabsPageProps | TabsPanelProps;

export type TabsListProps = ComponentProps<"div"> & AccessibleName;

export type TabsTriggerProps = Omit<
  ComponentProps<"button">,
  "value" | "disabled"
> & {
  value: string;
  count?: number | "loading" | null;
  attention?: boolean;
  unavailable?: { reason: ReactNode };
  locked?: { reason?: ReactNode };
  asChild?: boolean;
};

export type TabsContentProps = Omit<ComponentProps<"div">, "value"> & {
  value: string;
  forceMount?: never;
};

export type TabsLinkProps = ComponentProps<"a"> &
  Pick<TabItem, "count" | "attention" | "unavailable" | "locked"> & {
    asChild?: boolean;
    current?: boolean;
  };
