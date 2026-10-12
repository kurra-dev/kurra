import type { ComponentProps, ReactNode } from "react";

import type {
  BreadcrumbItemData,
  BreadcrumbsRenderLink,
} from "@/components/breadcrumbs";

import type { PageHeaderMessages } from "./page-header.messages";

export type PageHeaderVariant = "list" | "object";

type ActionTarget =
  | { href: string; onSelect?: never }
  | { onSelect: () => void | Promise<void>; href?: never };

export type PageHeaderAction = ActionTarget & {
  id: string;
  label: string;
  leading?: ReactNode;
  loading?: boolean;
  unavailable?: { reason: ReactNode };
};
export type PageHeaderOverflowItem = PageHeaderAction & { danger?: boolean };

type StatusProps =
  | { status?: "ready"; error?: never }
  | { status: "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

export type PageHeaderProps = Omit<ComponentProps<"header">, "title"> &
  StatusProps & {
    variant?: PageHeaderVariant;
    routeKey: string;
    condensed?: boolean;
    messages?: Partial<PageHeaderMessages>;
  };

export type PageHeaderBreadcrumbsProps = {
  items: readonly BreadcrumbItemData[];
  renderLink?: BreadcrumbsRenderLink;
} & Omit<ComponentProps<"nav">, "children">;
export type PageHeaderLeadingProps = ComponentProps<"div">;
export type PageHeaderTitleProps = ComponentProps<"h1"> & {
  level?: 1;
  mono?: boolean;
  asChild?: boolean;
};
export type PageHeaderBadgesProps = ComponentProps<"div"> & {
  verdict?: ReactNode;
  chips?: readonly ReactNode[];
};
export type PageHeaderDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type PageHeaderActionsProps = Omit<ComponentProps<"div">, "children"> & {
  primary?: PageHeaderAction;
  secondary?:
    | readonly []
    | readonly [PageHeaderAction]
    | readonly [PageHeaderAction, PageHeaderAction];
  overflow?: readonly PageHeaderOverflowItem[];
};
export type PageHeaderTabsProps = ComponentProps<"div">;
