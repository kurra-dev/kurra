import type { GovernanceDecision } from "./governance-review.types";

export type GovernanceReviewMessages = {
  queueLabel: string;
  queueHeading: string;
  emptyTitle: string;
  emptyDescription: string;
  emptyLastReviewed: (when: string) => string;
  ageInQuarantine: (age: string) => string;
  evidenceLabel: string;
  diffHeader: (previous: string) => string;
  noApprovedVersion: string;
  reasonLabel: string;
  reasonRequired: string;
  reasonPlaceholder: (decision: GovernanceDecision) => string;
  reasonTooShort: (min: number) => string;
  addReasonFirst: string;
  approveLabel: string;
  blockLabel: string;
  approvedToast: (name: string, version: string, remaining: number) => string;
  blockedToast: (name: string, version: string, remaining: number) => string;
  activityLink: string;
  undoLabel: string;
  undoneAnnouncement: (name: string, version: string) => string;
  conflict: (decidedBy: string) => string;
  decideFailed: string;
  backToQueue: string;
  shortcutsLabel: string;
  detailLabel: string;
  columnName: string;
  columnVersion: string;
  columnEcosystem: string;
  columnStatus: string;
  columnAge: string;
  statusLabel: string;
  upstreamLabel: string;
  ecosystemLabel: string;
  tenantLabel: string;
  submitHint: string;
};

export const governanceReviewMessages: GovernanceReviewMessages = {
  queueLabel: "Governance queue",
  queueHeading: "Quarantined",
  emptyTitle: "No versions waiting for review",
  emptyDescription: "Every Quarantined version has a decision.",
  emptyLastReviewed: (when) => `Last review ${when}`,
  ageInQuarantine: (age) => `${age} in quarantine`,
  evidenceLabel: "Evidence",
  diffHeader: (previous) => `Diff against ${previous} (approved)`,
  noApprovedVersion: "No previously approved version",
  reasonLabel: "Reason",
  reasonRequired: "Required",
  reasonPlaceholder: (decision) =>
    decision === "approve"
      ? "Why is this safe to allow"
      : "Why is this blocked",
  reasonTooShort: (min) => `Reason needs at least ${min} characters`,
  addReasonFirst: "Add a reason first",
  approveLabel: "Approve",
  blockLabel: "Block",
  approvedToast: (name, version, remaining) =>
    `Approved ${name} ${version}. ${remaining} remaining`,
  blockedToast: (name, version, remaining) =>
    `Blocked ${name} ${version}. ${remaining} remaining`,
  activityLink: "View in Activity",
  undoLabel: "Undo",
  undoneAnnouncement: (name, version) =>
    `Decision undone. ${name} ${version} is back in the queue`,
  conflict: (decidedBy) => `Already decided by ${decidedBy}`,
  decideFailed: "The decision was not saved. Try again",
  backToQueue: "Governance",
  shortcutsLabel: "Keyboard shortcuts",
  detailLabel: "Version detail",
  columnName: "Package",
  columnVersion: "Version",
  columnEcosystem: "Ecosystem",
  columnStatus: "Verdict",
  columnAge: "In quarantine",
  statusLabel: "Quarantined",
  upstreamLabel: "Upstream",
  ecosystemLabel: "Ecosystem",
  tenantLabel: "Tenant",
  submitHint: "Ctrl or Cmd+Enter to submit",
};
