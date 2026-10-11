import type { ComponentProps, ReactNode } from "react";

import type { GovernanceReviewMessages } from "./governance-review.messages";

export const MIN_REASON_LENGTH = 10 as const;
export const UNDO_WINDOW_MS = 10000 as const;

export type GovernanceDecision = "approve" | "block";
export type GovernanceItem = {
  id: string;
  name: string;
  version: string;
  ecosystem: string;
  upstream: string;
  tenant: string;
  age: ReactNode;
  verdict: "quarantined";
};
export type GovernanceOutcome =
  | { ok: true; activityHref: string; undo: () => Promise<void> }
  | { ok: false; reason: "conflict"; decidedBy: string }
  | { ok: false; reason: "error"; message: ReactNode };
export type GovernanceStatus =
  | { status?: "ready"; error?: never }
  | { status: "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

export type GovernanceShortcut = {
  id: "next" | "previous" | "approve" | "block" | "submit" | "undo" | "help";
  keys: readonly string[];
};
export type GovernanceVariant = "split" | "drawer" | "page";

export type GovernanceReviewProps<
  TItem extends GovernanceItem = GovernanceItem,
> = Omit<ComponentProps<"div">, "onChange" | "children"> &
  GovernanceStatus & {
    variant?: GovernanceVariant;
    value?: string | null;
    defaultValue?: string | null;
    onValueChange?: (id: string | null) => void;
    items: readonly TItem[];
    onDecide: (
      item: TItem,
      decision: GovernanceDecision,
      reason: string,
    ) => Promise<GovernanceOutcome>;
    onOpenItem?: (id: string) => void;
    onShowShortcuts?: () => void;
    onConflict?: (item: TItem, decidedBy: string) => void;
    onUndone?: (item: TItem, decision: GovernanceDecision) => void;
    onError?: (error: unknown) => void;
    unavailable?: { reason: ReactNode };
    queueFilter?: ReactNode;
    lastReviewed?: ReactNode;
    renderEvidence: (item: TItem) => ReactNode;
    renderDiff: (item: TItem) => ReactNode | null;
    messages?: Partial<GovernanceReviewMessages>;
  };
