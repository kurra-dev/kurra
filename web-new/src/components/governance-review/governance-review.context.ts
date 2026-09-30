import {
  createContext,
  useContext,
  type ReactNode,
  type RefObject,
} from "react";

import type { GovernanceReviewMessages } from "./governance-review.messages";
import type {
  GovernanceDecision,
  GovernanceItem,
  GovernanceStatus,
  GovernanceVariant,
} from "./governance-review.types";

export type Alert =
  | { id: string; kind: "conflict"; decidedBy: string }
  | { id: string; kind: "error"; message: ReactNode };

export type Internal = {
  variant: GovernanceVariant;
  messages: GovernanceReviewMessages;
  visible: readonly GovernanceItem[];
  item: GovernanceItem | null;
  staged: GovernanceDecision | null;
  reason: string;
  showTooShort: boolean;
  pending: GovernanceDecision | null;
  alert: Alert | null;
  unavailable: { reason: ReactNode } | undefined;
  statusProps: GovernanceStatus;
  queueFilter: ReactNode;
  lastReviewed: ReactNode;
  detailOpen: boolean;
  headingRef: RefObject<HTMLHeadingElement | null>;
  queueHeadingRef: RefObject<HTMLHeadingElement | null>;
  reasonRef: RefObject<HTMLTextAreaElement | null>;
  selectItem: (id: string) => void;
  openItem: (id: string) => void;
  closeDetail: () => void;
  setReason: (reason: string) => void;
  blurReason: () => void;
  stage: (decision: GovernanceDecision) => void;
  submit: (decision: GovernanceDecision) => void;
  submitStaged: () => void;
  renderEvidence: (item: never) => ReactNode;
  renderDiff: (item: never) => ReactNode | null;
  hasOnOpenItem: boolean;
};

export const GovernanceContext = createContext<Internal | null>(null);

export function useInternal(part: string): Internal {
  const value = useContext(GovernanceContext);
  if (!value) throw new Error(`${part} must be used within GovernanceReview`);
  return value;
}

/** The current item and the decision staged with A or B (contract section 4). */
export function useGovernanceReview(): {
  item: GovernanceItem | null;
  staged: GovernanceDecision | null;
} {
  const { item, staged } = useInternal("useGovernanceReview");
  return { item, staged };
}
