import type { ComponentProps, ReactNode } from "react";

import type { PanelMessages } from "./panel.messages";

export type PanelStatus =
  | { status?: "ready"; error?: never }
  | { status: "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

type PanelCollapse =
  | {
      collapsible?: false;
      open?: never;
      defaultOpen?: never;
      onOpenChange?: never;
    }
  | {
      collapsible: true;
      open?: boolean;
      defaultOpen?: boolean;
      onOpenChange?: (open: boolean) => void;
    };

export type PanelProps = Omit<ComponentProps<"section">, "role" | "color"> &
  PanelStatus &
  PanelCollapse &
  (
    | { variant?: "padded" | "flush"; locked?: never }
    | {
        variant: "locked";
        locked: { feature: ReactNode; action: ReactNode };
        collapsible?: false;
      }
  ) & {
    density?: "comfortable" | "compact";
    /** Rendered in the body instead of its children, when ready. */
    empty?: ReactNode;
    messages?: Partial<PanelMessages>;
  };

export type PanelHeaderProps = ComponentProps<"div">;
export type PanelTitleProps = Omit<ComponentProps<"h2">, "children"> & {
  level?: 2 | 3;
  /** Item count, drawn as a count badge after the title (PNL-06). */
  count?: number;
  asChild?: boolean;
  children: ReactNode;
};
export type PanelDescriptionProps = ComponentProps<"p"> & { asChild?: boolean };
export type PanelActionsProps = ComponentProps<"div">;
export type PanelBodyProps = ComponentProps<"div">;
export type PanelFooterProps = ComponentProps<"div">;
