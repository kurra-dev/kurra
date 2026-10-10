import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

/** The two lists of governance overrides the page shows. */
export type OverrideView = "exceptions" | "manual";

/** Copy for the Blocked packages views that list overrides, the view switch and the Block a package form. */
export function useOverrideMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      // View switch
      viewsLabel: t({
        id: "blocked-packages.views-label",
        message: "View",
        comment:
          "Accessible name of the switch between the lists on the blocked packages page.",
      }),
      viewBlocked: t({
        id: "blocked-packages.view-blocked",
        message: "Blocked",
        comment:
          "Option that lists package versions that are refused right now.",
      }),
      viewExceptions: t({
        id: "blocked-packages.view-exceptions",
        message: "Exceptions",
        comment:
          "Option that lists the exceptions that let blocked packages through.",
      }),
      viewManual: t({
        id: "blocked-packages.view-manual",
        message: "Manual blocks",
        comment: "Option that lists the packages a person blocked by hand.",
      }),
      viewHistory: t({
        id: "blocked-packages.view-history",
        message: "History",
        comment:
          "Option that lists blocks that no longer apply: resolved ones and ones an exception lets through.",
      }),
      emptyHistoryTitle: t({
        id: "blocked-packages.empty-history-title",
        message: "No history yet",
        comment: "Title of the empty History list.",
      }),
      emptyHistoryDescription: t({
        id: "blocked-packages.empty-history-description",
        message:
          "A block appears here once its reason no longer applies or an exception lets the package through.",
        comment: "Description of the empty History list.",
      }),

      // Locked and errors
      lockedFeature: t({
        id: "blocked-packages.locked-feature",
        message: "Exceptions and manual blocks",
        comment: "Name of the feature that the current plan doesn't include.",
      }),
      lockedLicense: t({
        id: "blocked-packages.locked-license",
        message: "Requires Enterprise",
        comment:
          "Short label saying the feature needs the Enterprise plan. Enterprise is a plan name.",
      }),
      lockedTitle: t({
        id: "blocked-packages.locked-title",
        message: "Exceptions and manual blocks aren't in your plan",
        comment:
          "Title shown when the organization's plan lacks exceptions and manual blocks.",
      }),
      lockedDescription: t({
        id: "blocked-packages.locked-description",
        message:
          "Exceptions let a blocked package through, and manual blocks let people refuse a package by hand. They're part of the Enterprise plan.",
        comment:
          "Explains what the feature does and which plan includes it. Enterprise is a plan name.",
      }),
      lockedAction: t({
        id: "blocked-packages.locked-action",
        message: "Contact sales",
        comment: "Link that opens an email to the sales team.",
      }),
      lockedHref: `mailto:sales@kurra.dev?subject=${encodeURIComponent(
        t({
          id: "blocked-packages.locked-email-subject",
          message: "Enterprise plan: exceptions and manual blocks",
          comment:
            "Subject line of the email that the Contact sales link opens. Enterprise is a plan name.",
        }),
      )}`,
      lockedReason: t({
        id: "blocked-packages.locked-reason",
        message: "Manual blocks require the Enterprise plan.",
        comment:
          "Tooltip on the unavailable Block a package button. Enterprise is a plan name.",
      }),
      loadError: (reason: string) =>
        t({
          id: "blocked-packages.overrides-load-error",
          message: `Couldn't load the list. ${{ reason }}`,
          comment:
            "Error shown when the list of exceptions or manual blocks fails to load. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      entitlementError: (reason: string) =>
        t({
          id: "blocked-packages.entitlement-error",
          message: `Couldn't check your plan. ${{ reason }}`,
          comment:
            "Error shown when kurra can't tell whether the plan includes exceptions and manual blocks. The reason placeholder is a full sentence that explains why and what to do.",
        }),

      // Tables
      tableLabel: (view: OverrideView) =>
        view === "exceptions"
          ? t({
              id: "blocked-packages.table-exceptions",
              message: "Exceptions",
              comment: "Accessible name of the table of exceptions.",
            })
          : t({
              id: "blocked-packages.table-manual",
              message: "Manual blocks",
              comment: "Accessible name of the table of manual blocks.",
            }),
      resultsHeadingOverrides: t({
        id: "blocked-packages.overrides-results-heading",
        message: "Exceptions and manual blocks",
        comment: "Heading for the results, read only by screen readers.",
      }),
      colVersion: t({
        id: "blocked-packages.col-version",
        message: "Version",
        comment: "Table column header: the package version.",
      }),
      colScope: t({
        id: "blocked-packages.col-scope",
        message: "Checks covered",
        comment:
          "Table column header: which automated checks an exception lets through.",
      }),
      colAdvisories: t({
        id: "blocked-packages.col-advisories",
        message: "Accepted advisories",
        comment: "Table column header: the advisory ids an exception accepts.",
      }),
      colExpires: t({
        id: "blocked-packages.col-expires",
        message: "Expires",
        comment: "Table column header: when an exception stops applying.",
      }),
      colReason: t({
        id: "blocked-packages.col-reason",
        message: "Reason",
        comment: "Table column header: the note a person gave.",
      }),
      colSetBy: t({
        id: "blocked-packages.col-set-by",
        message: "Set by",
        comment:
          "Table column header: the person who set the exception or block. Set is a verb here.",
      }),
      colSetAt: t({
        id: "blocked-packages.col-set-at",
        message: "Date set",
        comment: "Table column header: when the exception or block was set.",
      }),
      allVersions: t({
        id: "blocked-packages.all-versions",
        message: "All versions",
        comment:
          "Shown in the version column when the exception or block covers every version of the package.",
      }),
      noReason: t({
        id: "blocked-packages.no-reason-recorded",
        message: "No reason recorded",
        comment: "Shown when an exception or block has no reason note.",
      }),
      notRecorded: t({
        id: "blocked-packages.not-recorded",
        message: "Not recorded",
        comment:
          "Shown as the person who set an exception or block when no person is recorded, for example when that account no longer exists.",
      }),
      anyAdvisory: t({
        id: "blocked-packages.any-advisory-cell",
        message: "Any advisory",
        comment:
          "Shown when an advisory exception accepts every advisory, including later ones.",
      }),
      noAdvisories: t({
        id: "blocked-packages.no-advisories-cell",
        message: "None",
        comment:
          "Shown in the accepted advisories column when the exception is not about advisories.",
      }),
      neverExpires: t({
        id: "blocked-packages.never-expires-cell",
        message: "Never",
        comment:
          "Shown in the expires column when an exception does not expire.",
      }),
      overrideRowLabel: (name: string, version?: string) =>
        version
          ? `${name} ${version}`
          : t({
              id: "blocked-packages.override-row-label-all",
              message: `${{ name }}, all versions`,
              comment:
                "Accessible name of a table row for an exception or block that covers every version of a package.",
            }),

      // Empty states
      emptyExceptionsTitle: t({
        id: "blocked-packages.empty-exceptions-title",
        message: "No exceptions",
        comment: "Title when no exception lets a blocked package through.",
      }),
      emptyExceptionsDescription: t({
        id: "blocked-packages.empty-exceptions-description",
        message:
          "When a block is a false positive, add an exception from the Blocked list. It appears here.",
        comment: "Explains how an exception gets into the Exceptions list.",
      }),
      emptyManualTitle: t({
        id: "blocked-packages.empty-manual-title",
        message: "No manual blocks",
        comment: "Title when no package is blocked by a person.",
      }),
      emptyManualDescription: t({
        id: "blocked-packages.empty-manual-description",
        message:
          "A package appears here when a person blocks it. Use Block a package, or block one from its package page.",
        comment: "Explains how a package gets into the Manual blocks list.",
      }),
      emptyAction: t({
        id: "blocked-packages.empty-action",
        message: "Find a package",
        comment: "Link to the package browser, shown in an empty list.",
      }),

      // Filters
      noMatchTitle: t({
        id: "blocked-packages.overrides-no-match-title",
        message: "No matches",
        comment:
          "Title when the search and filters match no exception or block.",
      }),
      searchLabel: t({
        id: "blocked-packages.overrides-search-label",
        message: "Search exceptions and manual blocks",
        comment: "Accessible name of the search box.",
      }),
      searchPlaceholder: t({
        id: "blocked-packages.overrides-search-placeholder",
        message: "Search name, version, or reason",
        comment: "Placeholder in the search box.",
      }),
      filterSetBy: t({
        id: "blocked-packages.filter-set-by",
        message: "Set by",
        comment:
          "Name of the filter by the person who set the exception or block. Set is a verb here.",
      }),
      notRecordedOption: t({
        id: "blocked-packages.not-recorded-option",
        message: "Not recorded",
        comment:
          "Option in the Set by filter for exceptions and blocks with no person recorded.",
      }),
      overridesAnnouncement: (n: number, view: OverrideView) =>
        view === "exceptions"
          ? t({
              id: "blocked-packages.overrides-result-exceptions",
              message: plural(n, {
                one: "# exception shown",
                other: "# exceptions shown",
              }),
              comment:
                "Announced to screen readers after the list changes, for example 3 exceptions shown.",
            })
          : t({
              id: "blocked-packages.overrides-result-manual",
              message: plural(n, {
                one: "# manual block shown",
                other: "# manual blocks shown",
              }),
              comment:
                "Announced to screen readers after the list changes, for example 3 manual blocks shown.",
            }),

      // Row actions
      viewPackage: t({
        id: "blocked-packages.view-package-action",
        message: "View package",
        comment: "Row menu item that opens the package in the package browser.",
      }),
      clear: t({
        id: "blocked-packages.clear",
        message: "Clear",
        comment:
          "Row menu item that removes a manual block so the automatic rules apply again. Verb.",
      }),
      undo: t({
        id: "blocked-packages.undo",
        message: "Undo",
        comment:
          "Button in a notification that reverses the change that was just made.",
      }),

      // Clear confirmation
      clearTitle: t({
        id: "blocked-packages.clear-title",
        message: "Clear manual block?",
        comment: "Title of the dialog that confirms clearing one manual block.",
      }),
      clearConfirm: t({
        id: "blocked-packages.clear-confirm",
        message: "Clear block",
        comment: "Button that clears one manual block.",
      }),
      clearReasonLabel: t({
        id: "blocked-packages.clear-reason-label",
        message: "Reason",
        comment:
          "Label of the optional note explaining why a block is cleared. Noun.",
      }),
      clearReasonPlaceholder: t({
        id: "blocked-packages.clear-reason-placeholder",
        message: "For example, the advisory doesn't apply to this project.",
        comment: "Example text in the reason field.",
      }),
      clearReasonHelp: t({
        id: "blocked-packages.clear-reason-help",
        message: "Recorded in the audit log with your name and the time.",
        comment: "Help text under the optional reason field.",
      }),
      cleared: (name: string) =>
        t({
          id: "blocked-packages.cleared",
          message: `Cleared the block on ${{ name }}`,
          comment:
            "Notification after a manual block was cleared. The placeholder is the package name.",
        }),
      undone: (name: string) =>
        t({
          id: "blocked-packages.undone",
          message: `Undid the change to ${{ name }}`,
          comment:
            "Notification after Undo put the earlier block back. The placeholder is the package name.",
        }),
      clearFailed: (name: string, reason: string) =>
        t({
          id: "blocked-packages.clear-failed",
          message: `Couldn't clear the block on ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the confirmation dialog. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      undoFailed: (reason: string) =>
        t({
          id: "blocked-packages.undo-failed",
          message: `Couldn't undo the change. ${{ reason }}`,
          comment:
            "Error notification when Undo fails. The reason placeholder is a full sentence that explains why and what to do.",
        }),

      // Bulk
      bulkNoun: {
        one: t({
          id: "blocked-packages.bulk-noun-one",
          message: "block",
          comment:
            "Singular noun for the rows in bulk actions, for example Clear 1 block. A row can cover one version.",
        }),
        other: t({
          id: "blocked-packages.bulk-noun-other",
          message: "blocks",
          comment:
            "Plural noun for the rows in bulk actions, for example Clear 3 blocks. A row can cover one version.",
        }),
      },
      bulkClear: t({
        id: "blocked-packages.bulk-clear",
        message: "Clear",
        comment:
          "Bulk action verb. Followed by a count and noun, for example Clear 3 blocks.",
      }),
      bulkCleared: t({
        id: "blocked-packages.bulk-cleared",
        message: "Cleared",
        comment:
          "Past tense of the bulk Clear action, followed by a count and noun, for example Cleared 3 blocks.",
      }),
      bulkClearEffect: t({
        id: "blocked-packages.bulk-clear-effect",
        message:
          "These packages go back to the automatic rules. Clients can install each one unless those rules stop it. You can undo this.",
        comment: "Consequence shown before clearing several manual blocks.",
      }),
      bulkSkipped: (skipped: number) =>
        t({
          id: "blocked-packages.bulk-skipped",
          message: plural(skipped, {
            one: "# skipped because no person is recorded as setting it",
            other: "# skipped because no person is recorded as setting them",
          }),
          comment:
            "Part of the notification after a bulk Clear that left some rows alone. Follows a sentence such as Cleared 2 blocks.",
        }),
      bulkFailed: (reason: string) =>
        t({
          id: "blocked-packages.bulk-failed",
          message: `Some blocks weren't changed. ${{ reason }}`,
          comment:
            "Error after a bulk action that failed for some rows. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      bulkBatchFailed: (reason: string) =>
        t({
          id: "blocked-packages.bulk-batch-failed",
          message: `No blocks were changed. ${{ reason }}`,
          comment:
            "Error after a bulk action that was rejected as a whole, so nothing changed. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      filtersSummary: (n: number) => {
        const filters = t({
          id: "blocked-packages.summary-filters",
          message: plural(n, {
            one: "# filter applied",
            other: "# filters applied",
          }),
          comment: "Number of filters applied. Filter is a noun.",
        });
        return t({
          id: "blocked-packages.summary",
          message: `Manual blocks, ${{ filters }}`,
          comment:
            "Scope line in the bulk confirmation, for example Manual blocks, 2 filters applied.",
        });
      },

      // Block a package form
      blockPackageAction: t({
        id: "blocked-packages.block-package-action",
        message: "Block a package",
        comment:
          "Button above the list that opens the form to block a package by hand. Verb.",
      }),
      blockPackageTitle: t({
        id: "blocked-packages.block-package-title",
        message: "Block a package",
        comment: "Title of the form that blocks a package by hand.",
      }),
      blockPackageDescription: t({
        id: "blocked-packages.block-package-description",
        message:
          "Clients can't install a blocked package until a person clears the block. The block is recorded in the audit log.",
        comment: "Description under the title of the block a package form.",
      }),
      blockPackageSubmit: t({
        id: "blocked-packages.block-package-submit",
        message: "Block package",
        comment: "Submit button of the block a package form. Verb.",
      }),
      blockEcosystemLabel: t({
        id: "blocked-packages.block-ecosystem-label",
        message: "Ecosystem",
        comment: "Form label: the package ecosystem, such as npm.",
      }),
      blockNameLabel: t({
        id: "blocked-packages.block-name-label",
        message: "Package name",
        comment: "Form label: the name of the package to block.",
      }),
      blockNameRequired: t({
        id: "blocked-packages.block-name-required",
        message: "Enter the package name.",
        comment: "Form error when the package name is empty.",
      }),
      blockEcosystemRequired: t({
        id: "blocked-packages.block-ecosystem-required",
        message: "Choose an ecosystem.",
        comment: "Form error when no ecosystem is chosen.",
      }),
      blockVersionLabel: t({
        id: "blocked-packages.block-version-label",
        message: "Version",
        comment: "Form label: the version to block. Optional.",
      }),
      blockVersionHelp: t({
        id: "blocked-packages.block-version-help",
        message: "Leave empty to block every version.",
        comment: "Helper text under the optional version field.",
      }),
      blockReasonHelp: t({
        id: "blocked-packages.block-reason-help",
        message: "Say why it is blocked. It is kept in the audit log.",
        comment: "Helper text under the reason field of the block form.",
      }),
    }),
    [t],
  );
}

export type OverrideMessages = ReturnType<typeof useOverrideMessages>;
