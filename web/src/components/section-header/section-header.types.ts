import type { ComponentProps, ReactNode } from "react";

import type { SectionHeaderMessages } from "./section-header.messages";

export type SectionHeaderVariant = "plain" | "strip";

export type SectionHeaderAction = {
  id: string;
  label: string;
  leading?: ReactNode;
  loading?: boolean;
  unavailable?: { reason: ReactNode };
} & (
  | { href: string; onSelect?: never }
  | { onSelect: () => void | Promise<void>; href?: never }
);

type CollapsibleProps =
  | {
      collapsible?: false;
      open?: never;
      defaultOpen?: never;
      onOpenChange?: never;
      controls?: never;
    }
  | {
      collapsible: true;
      open?: boolean;
      defaultOpen?: boolean;
      onOpenChange?: (open: boolean) => void;
      /** Id of the region this header controls (SCH-07). */
      controls: string;
    };

export type SectionHeaderProps = ComponentProps<"div"> &
  CollapsibleProps & {
    variant?: SectionHeaderVariant;
    messages?: Partial<SectionHeaderMessages>;
  };

export type SectionHeaderTitleProps = ComponentProps<"h2"> & {
  level?: 2 | 3;
  asChild?: boolean;
};

export type SectionHeaderCountProps = Omit<
  ComponentProps<"span">,
  "children"
> & {
  /** Exact total; `null` is the loading skeleton. */
  value: number | null;
};

export type SectionHeaderHelpProps = Omit<
  ComponentProps<"button">,
  "children" | "aria-label" | "aria-labelledby"
> & { tooltip: string } & (
    | { "aria-label": string; "aria-labelledby"?: never }
    | { "aria-labelledby": string; "aria-label"?: never }
  );

export type SectionHeaderActionsProps = Omit<
  ComponentProps<"div">,
  "children"
> & {
  actions?:
    | readonly []
    | readonly [SectionHeaderAction]
    | readonly [SectionHeaderAction, SectionHeaderAction];
  overflow?: readonly SectionHeaderAction[];
};

export type SectionHeaderDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
