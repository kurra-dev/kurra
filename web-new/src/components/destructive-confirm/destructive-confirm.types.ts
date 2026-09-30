import type { ComponentProps, ReactNode } from "react";

import type { DestructiveConfirmMessages } from "./destructive-confirm.messages";

export type DestructiveImpact = {
  /** Tenants affected. */
  tenants: number;
  /** Cached packages or items removed. */
  cachedItems: number;
  credentialUsedInLast24h: boolean;
  /** Every bulk destructive action needs a typed phrase. */
  bulk?: boolean;
};

type Effect = { id: string; text: ReactNode };
/** 1 to 4 lines (DCF-02); 5 or more is a type error. */
export type EffectList =
  | readonly [Effect]
  | readonly [Effect, Effect]
  | readonly [Effect, Effect, Effect]
  | readonly [Effect, Effect, Effect, Effect];

export type AuditEntryDraft = {
  action: string;
  objectType: string;
  objectName: string;
  tenant: string;
  counts: Readonly<Record<string, number>>;
  /** ISO 8601 UTC with Z; the server adds the actor. */
  occurredAt: string;
};

export type DestructiveContext = {
  audit: AuditEntryDraft;
  mode: "click" | "typed";
};

export type DestructiveOutcome =
  { ok: true; activityHref: string } | { ok: false; error: ReactNode };

export type DestructiveConfirmProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  verb: string;
  objectType: string;
  objectName: string;
  scope: ReactNode;
  description: ReactNode;
  effects: EffectList;
  safeAlternative?: { label: ReactNode; onSelect: () => void };
  impact: DestructiveImpact;
  forceTyped?: boolean;
  confirmPhrase?: string;
  audit: {
    action: string;
    tenant: string;
    counts: Readonly<Record<string, number>>;
  };
  onConfirm: (ctx: DestructiveContext) => Promise<DestructiveOutcome>;
  doneMessage: ReactNode;
  returnFocus?: () => HTMLElement | null;
  unavailable?: { reason: ReactNode };
  onError?: (error: unknown) => void;
  /** Not in the contract: opens the Activity entry (the toast action is a button, so the host owns navigation). */
  onViewActivity?: (href: string) => void;
  messages?: Partial<DestructiveConfirmMessages>;
  /** The trigger part. */
  children?: ReactNode;
};

export type DestructiveConfirmTriggerProps = Omit<
  ComponentProps<"button">,
  "type"
> &
  (
    | {
        asChild?: false;
        /** Button leading glyph (not in the contract; the specimen trigger carries a trash glyph). */
        leading?: ReactNode;
      }
    | { asChild: true; leading?: never }
  );
