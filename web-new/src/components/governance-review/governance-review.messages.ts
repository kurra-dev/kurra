import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import {
  MIN_REASON_LENGTH,
  type GovernanceDecision,
} from "./governance-review.types";

export type GovernanceReviewMessages = {
  queueLabel: string;
  queueHeading: string;
  emptyTitle: string;
  emptyDescription: string;
  ageInQuarantine: (age: string) => string;
  evidenceLabel: string;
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

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useGovernanceReviewMessages(): GovernanceReviewMessages {
  const { t } = useLingui();
  return useMemo(() => {
    const left = (remaining: number) =>
      t({
        id: "governance-review.remaining",
        message: plural(remaining, {
          one: "# quarantined version left.",
          other: "# quarantined versions left.",
        }),
        comment:
          "Says how many quarantined versions are still in the list after a decision. Follows a sentence about the decision just made.",
      });
    return {
      queueLabel: t({
        id: "governance-review.queue-label",
        message: "Quarantined versions",
        comment:
          "Accessible name of the list or table of package versions that are quarantined.",
      }),
      queueHeading: t({
        id: "governance-review.queue-heading",
        message: "Quarantined",
        comment:
          "Heading above the list of quarantined package versions, next to a count. Quarantined is a decision kurra makes about a version.",
      }),
      emptyTitle: t({
        id: "governance-review.empty-title",
        message: "No quarantined versions",
        comment: "Title shown when no package version is quarantined.",
      }),
      emptyDescription: t({
        id: "governance-review.empty-description",
        message: "Versions that are quarantined appear here.",
        comment: "Explains the empty list of quarantined package versions.",
      }),
      ageInQuarantine: (age) =>
        t({
          id: "governance-review.age-in-quarantine",
          message: `${{ age }} in quarantine`,
          comment:
            "How long a version has been quarantined. The age is a duration such as 3 days.",
        }),
      evidenceLabel: t({
        id: "governance-review.evidence",
        message: "Evidence",
        comment:
          "Heading of the facts shown about a quarantined version, such as the advisory that caused it.",
      }),
      noApprovedVersion: t({
        id: "governance-review.no-earlier-version",
        message: "No earlier version to compare with",
        comment:
          "Shown in place of a comparison when the package has no earlier version to compare the quarantined version with.",
      }),
      reasonLabel: t({
        id: "governance-review.reason-label",
        message: "Reason",
        comment:
          "Label of the field where the person explains a decision they set. The reason is recorded with the decision.",
      }),
      reasonRequired: `${t({
        id: "governance-review.reason-required",
        message: "Required.",
        comment:
          "First sentence of the helper text under the reason field. The field must be filled in.",
      })} ${t({
        id: "governance-review.reason-min-length",
        message: plural(MIN_REASON_LENGTH, {
          one: "Use at least # character.",
          other: "Use at least # characters.",
        }),
        comment:
          "Second sentence of the helper text under the reason field. The number is the minimum length of the reason.",
      })}`,
      reasonPlaceholder: (decision) =>
        decision === "approve"
          ? t({
              id: "governance-review.reason-placeholder-allow",
              message: "Why you’re allowing this version",
              comment:
                "Placeholder in the reason field while the Allow decision is chosen.",
            })
          : t({
              id: "governance-review.reason-placeholder-block",
              message: "Why you’re blocking this version",
              comment:
                "Placeholder in the reason field while the Block decision is chosen.",
            }),
      reasonTooShort: (min) =>
        t({
          id: "governance-review.reason-too-short",
          message: plural(min, {
            one: "Enter a reason of at least # character.",
            other: "Enter a reason of at least # characters.",
          }),
          comment: "Error under the reason field when the reason is too short.",
        }),
      addReasonFirst: t({
        id: "governance-review.add-reason-first",
        message: "Add a reason first",
        comment:
          "Explains why the Allow and Block buttons can't be used yet: the reason field is empty.",
      }),
      approveLabel: t({
        id: "governance-review.allow",
        message: "Allow version",
        comment:
          "Button that sets a manual Allow decision on the selected package version. Allow is a verb.",
      }),
      blockLabel: t({
        id: "governance-review.block",
        message: "Block version",
        comment:
          "Button that sets a manual Block decision on the selected package version. Block is a verb.",
      }),
      approvedToast: (name, version, remaining) =>
        `${t({
          id: "governance-review.allowed-toast",
          message: `Allowed ${{ name }} ${{ version }}.`,
          comment:
            "Notification after the person allowed a package version. The name and version identify the package version.",
        })} ${left(remaining)}`,
      blockedToast: (name, version, remaining) =>
        `${t({
          id: "governance-review.blocked-toast",
          message: `Blocked ${{ name }} ${{ version }}.`,
          comment:
            "Notification after the person blocked a package version. The name and version identify the package version.",
        })} ${left(remaining)}`,
      activityLink: t({
        id: "governance-review.activity-link",
        message: "View in Activity",
        comment:
          "Link in a notification that opens the Activity page, where the decision was recorded. Activity is the name of the page.",
      }),
      undoLabel: t({
        id: "governance-review.undo",
        message: "Undo",
        comment:
          "Button in a notification that reverses the decision just made. Undo is a verb.",
      }),
      undoneAnnouncement: (name, version) =>
        t({
          id: "governance-review.undone",
          message: `Decision undone. ${{ name }} ${{ version }} is quarantined again.`,
          comment:
            "Announced to screen readers after the person reversed a decision. The name and version identify the package version.",
        }),
      conflict: (decidedBy) =>
        t({
          id: "governance-review.conflict",
          message: `${{ decidedBy }} already set a decision for this version.`,
          comment:
            "Error when someone else set a decision on the same version first. The first part is that person's name or email address.",
        }),
      decideFailed: t({
        id: "governance-review.decide-failed",
        message: "Couldn’t save the decision. Try again.",
        comment: "Error when saving a decision failed.",
      }),
      backToQueue: t({
        id: "governance-review.back",
        message: "Back to quarantined versions",
        comment:
          "Link or button on a version's page that returns to the list of quarantined versions.",
      }),
      shortcutsLabel: t({
        id: "governance-review.shortcuts",
        message: "Keyboard shortcuts",
        comment: "Name of the dialog that lists the keyboard shortcuts.",
      }),
      detailLabel: t({
        id: "governance-review.detail",
        message: "Version details",
        comment:
          "Accessible name of the region that shows the selected package version.",
      }),
      columnName: t({
        id: "governance-review.column-package",
        message: "Package",
        comment: "Table column heading for the package name.",
      }),
      columnVersion: t({
        id: "governance-review.column-version",
        message: "Version",
        comment: "Table column heading for the package version.",
      }),
      columnEcosystem: t({
        id: "governance-review.column-ecosystem",
        message: "Ecosystem",
        comment:
          "Table column heading for the package ecosystem, such as npm or PyPI.",
      }),
      columnStatus: t({
        id: "governance-review.column-decision",
        message: "Decision",
        comment:
          "Table column heading for the decision kurra made about the version.",
      }),
      columnAge: t({
        id: "governance-review.column-age",
        message: "In quarantine",
        comment:
          "Table column heading for how long the version has been quarantined.",
      }),
      statusLabel: t({
        id: "governance-review.status-quarantined",
        message: "Quarantined",
        comment:
          "Accessible name of the status icon in the decision column. Quarantined is a decision.",
      }),
      upstreamLabel: t({
        id: "governance-review.upstream",
        message: "Upstream",
        comment:
          "Label for the external registry the version came from. Upstream is a noun.",
      }),
      ecosystemLabel: t({
        id: "governance-review.ecosystem",
        message: "Ecosystem",
        comment: "Label for the package ecosystem, such as npm or PyPI.",
      }),
      tenantLabel: t({
        id: "governance-review.tenant",
        message: "Tenant",
        comment:
          "Label for the tenant that owns the registry. A tenant is a team or business unit.",
      }),
      submitHint: t({
        id: "governance-review.submit-hint",
        message: "Press Ctrl+Enter or Cmd+Enter to set the decision.",
        comment:
          "Hint beside the decision buttons about the keyboard shortcut that sets the chosen decision. Ctrl and Cmd are key names.",
      }),
    };
  }, [t]);
}
