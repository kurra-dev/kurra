import type { ComponentProps, ReactNode } from "react";

import type { ConfirmDialogMessages } from "./confirm-dialog.messages";

export type ConfirmImpact = {
  readonly tenantCount: number;
  readonly cachedItemCount: number;
  /** ISO 8601 UTC; null when no credential is involved or it was never used. An unparsable value counts as used. */
  readonly credentialLastUsedAt: string | null;
};

export type ConfirmTarget =
  | { readonly kind: "single"; readonly name: string }
  | { readonly kind: "many"; readonly count: number; readonly verb: string };

export type ConfirmMode = "one-click" | "typed";

export type ConfirmDialogProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  title: ReactNode;
  effect: ReactNode;
  scope: ReactNode;
  confirmLabel: string;
  target: ConfirmTarget;
  impact: ConfirmImpact;
  typed?: "auto" | "always";
  /** Default true: a typed match shows a "Name matches" line. False keeps the help text and only enables the button. */
  showMatchStatus?: boolean;
  consequences?: readonly ReactNode[];
  clientImpact?: ReactNode;
  /** Optional input(s) under the effect, e.g. a reason `Field`. The caller owns their state. */
  fields?: ReactNode;
  error?: ReactNode;
  onConfirm: () => void | Promise<void>;
  onError?: (error: unknown) => void;
  onCloseAutoFocus?: (event: Event) => void;
  now?: () => number;
  messages?: Partial<ConfirmDialogMessages>;
  children?: ReactNode;
} & Omit<ComponentProps<"div">, "title" | "children" | "role">;

export type ConfirmDialogTriggerProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export type ConfirmNameProps = ComponentProps<"span">;
