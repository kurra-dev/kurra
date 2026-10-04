import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

/** The two lists of manual decisions the page shows. */
export type GovernanceLens = "quarantine" | "block";

/** Not copy: the key the page header uses to find this page's breadcrumb trail. */
export const GOVERNANCE_ROUTE_KEY = "compliance/governance";

/** Copy for Governance, the page where people set and clear manual decisions. */
export function useGovernanceMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "governance.page-title",
        message: "Governance",
        comment:
          "Title of the page where people set and clear manual decisions.",
      }),
      documentTitle: t({
        id: "governance.document-title",
        message: "Governance | kurra",
        comment: "Browser tab title. kurra is the product name.",
      }),
      description: (tenant: string) =>
        t({
          id: "governance.description",
          message: `Quarantines and blocks that people set in ${{ tenant }}. A manual decision beats any automatic decision and stays until a person clears it.`,
          comment:
            "Description under the page title. The tenant placeholder is the name of the current tenant. A manual decision is a decision a person set on a package or one version.",
        }),

      // States
      noPermissionTitle: t({
        id: "governance.no-permission-title",
        message: "You need access to view governance",
        comment:
          "Title shown when the person's role lacks the permission to read manual decisions.",
      }),
      noPermissionDescription: t({
        id: "governance.no-permission-description",
        message:
          "Viewing manual decisions needs the `governance:read` permission.",
        comment:
          "Keep governance:read unchanged. It is a permission key shown as code.",
      }),
      noPermissionAction: t({
        id: "governance.no-permission-action",
        message: "Request access",
        comment: "Button shown next to the explanation that access is missing.",
      }),
      noPermissionReason: t({
        id: "governance.no-permission-reason",
        message:
          "Ask an administrator to give you a role that includes it, such as Auditor.",
        comment:
          "Explains how to get the missing permission. Auditor is the name of a role.",
      }),
      lockedFeature: t({
        id: "governance.locked-feature",
        message: "Governance",
        comment: "Name of the feature that the current plan doesn't include.",
      }),
      lockedLicense: t({
        id: "governance.locked-license",
        message: "Requires Enterprise",
        comment:
          "Short label saying the feature needs the Enterprise plan. Enterprise is a plan name.",
      }),
      lockedTitle: t({
        id: "governance.locked-title",
        message: "Governance isn’t in your plan",
        comment: "Title shown when the organization's plan lacks governance.",
      }),
      lockedDescription: t({
        id: "governance.locked-description",
        message:
          "Governance lets people set and clear manual decisions on packages. It’s part of the Enterprise plan.",
        comment:
          "Explains what the feature does and which plan includes it. Enterprise is a plan name.",
      }),
      lockedAction: t({
        id: "governance.locked-action",
        message: "Contact sales",
        comment: "Link that opens an email to the sales team.",
      }),
      lockedHref: `mailto:sales@kurra.dev?subject=${encodeURIComponent(
        t({
          id: "governance.locked-email-subject",
          message: "Enterprise plan: governance",
          comment:
            "Subject line of the email that the Contact sales link opens. Enterprise is a plan name.",
        }),
      )}`,
      loadError: (reason: string) =>
        t({
          id: "governance.load-error",
          message: `Couldn’t load manual decisions. ${{ reason }}`,
          comment:
            "Error shown when the list fails to load. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      entitlementError: (reason: string) =>
        t({
          id: "governance.entitlement-error",
          message: `Couldn’t check your plan. ${{ reason }}`,
          comment:
            "Error shown when kurra can't tell whether the plan includes governance. The reason placeholder is a full sentence that explains why and what to do.",
        }),

      // Lens and table
      lensLabel: t({
        id: "governance.lens-label",
        message: "Decision",
        comment:
          "Accessible name of the switch between the quarantined and blocked lists.",
      }),
      lensQuarantine: t({
        id: "governance.lens-quarantine",
        message: "Quarantined",
        comment:
          "Option that lists packages a person quarantined. Shown with a count.",
      }),
      lensBlock: t({
        id: "governance.lens-block",
        message: "Blocked",
        comment:
          "Option that lists packages a person blocked. Shown with a count.",
      }),
      tableLabel: (lens: GovernanceLens) =>
        lens === "quarantine"
          ? t({
              id: "governance.table-quarantine",
              message: "Quarantined packages",
              comment: "Accessible name of the table of quarantined packages.",
            })
          : t({
              id: "governance.table-block",
              message: "Blocked packages",
              comment: "Accessible name of the table of blocked packages.",
            }),
      resultsHeading: t({
        id: "governance.results-heading",
        message: "Manual decisions",
        comment:
          "Heading for the results, read only by screen readers. A manual decision is one a person set.",
      }),
      colPackage: t({
        id: "governance.col-package",
        message: "Package",
        comment: "Table column header: the package name.",
      }),
      colEcosystem: t({
        id: "governance.col-ecosystem",
        message: "Ecosystem",
        comment: "Table column header: the package ecosystem, such as npm.",
      }),
      colVersion: t({
        id: "governance.col-version",
        message: "Version",
        comment: "Table column header: the package version.",
      }),
      colDecision: t({
        id: "governance.col-decision",
        message: "Decision",
        comment:
          "Table column header: the decision, Quarantined or Blocked. Noun.",
      }),
      colSetBy: t({
        id: "governance.col-set-by",
        message: "Set by",
        comment:
          "Table column header: the person who set the decision. Set is a verb here.",
      }),
      colSetAt: t({
        id: "governance.col-set-at",
        message: "Date set",
        comment: "Table column header: when the decision was set.",
      }),
      colActions: t({
        id: "governance.col-actions",
        message: "Actions",
        comment: "Table column header for the row actions.",
      }),
      allVersions: t({
        id: "governance.all-versions",
        message: "All versions",
        comment:
          "Shown in the version column when the decision covers every version of the package.",
      }),
      noReason: t({
        id: "governance.no-reason",
        message: "No reason recorded",
        comment: "Shown when a decision has no reason note.",
      }),
      notRecorded: t({
        id: "governance.not-recorded",
        message: "Not recorded",
        comment:
          "Shown as the person who set a decision when no person is recorded, for example when that account no longer exists.",
      }),
      rowLabel: (name: string, version?: string) =>
        version
          ? `${name} ${version}`
          : t({
              id: "governance.row-label-all",
              message: `${{ name }}, all versions`,
              comment:
                "Accessible name of a table row for a decision that covers every version of a package.",
            }),

      // Empty
      emptyQuarantineTitle: t({
        id: "governance.empty-quarantine-title",
        message: "No quarantined packages",
        comment: "Title when no package is quarantined by a person.",
      }),
      emptyQuarantineDescription: t({
        id: "governance.empty-quarantine-description",
        message:
          "A package appears here when a person quarantines it. Quarantine a package or one version from its package page.",
        comment: "Explains how a package gets into the quarantined list.",
      }),
      emptyBlockTitle: t({
        id: "governance.empty-block-title",
        message: "No blocked packages",
        comment: "Title when no package is blocked by a person.",
      }),
      emptyBlockDescription: t({
        id: "governance.empty-block-description",
        message:
          "A package appears here when a person blocks it. Block a package or one version from its package page.",
        comment: "Explains how a package gets into the blocked list.",
      }),
      emptyAction: t({
        id: "governance.empty-action",
        message: "Find a package",
        comment: "Link to the package browser, shown in an empty list.",
      }),
      noMatchTitle: t({
        id: "governance.no-match-title",
        message: "No matches",
        comment: "Title when the search and filters match no decision.",
      }),

      // Filters
      filtersLabel: t({
        id: "governance.filters-label",
        message: "Filter manual decisions",
        comment:
          "Accessible name of the toolbar with the search box and filters. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "governance.search-label",
        message: "Search manual decisions",
        comment: "Accessible name of the search box.",
      }),
      searchPlaceholder: t({
        id: "governance.search-placeholder",
        message: "Search name, version, or reason",
        comment: "Placeholder in the search box.",
      }),
      filterEcosystem: t({
        id: "governance.filter-ecosystem",
        message: "Ecosystem",
        comment: "Name of the filter by package ecosystem. Filter is a noun.",
      }),
      filterSetBy: t({
        id: "governance.filter-set-by",
        message: "Set by",
        comment:
          "Name of the filter by the person who set the decision. Set is a verb here.",
      }),
      notRecordedOption: t({
        id: "governance.not-recorded-option",
        message: "Not recorded",
        comment:
          "Option in the Set by filter for decisions with no person recorded.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "governance.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "Chip for an applied filter. The label placeholder is the filter name and the value placeholder is the chosen value, for example Ecosystem: PyPI.",
        }),
      searchChip: (q: string) =>
        t({
          id: "governance.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Chip for the search text that is applied. The placeholder is what the person typed.",
        }),
      resultAnnouncement: (n: number, lens: GovernanceLens) =>
        lens === "quarantine"
          ? t({
              id: "governance.result-quarantine",
              message: plural(n, {
                one: "# quarantined package shown",
                other: "# quarantined packages shown",
              }),
              comment:
                "Announced to screen readers after the list changes, for example 3 quarantined packages shown.",
            })
          : t({
              id: "governance.result-block",
              message: plural(n, {
                one: "# blocked package shown",
                other: "# blocked packages shown",
              }),
              comment:
                "Announced to screen readers after the list changes, for example 3 blocked packages shown.",
            }),

      // Row actions
      clear: t({
        id: "governance.clear",
        message: "Clear",
        comment:
          "Row button that removes a manual decision so the automatic rules apply again. Verb.",
      }),
      clearName: (target: string) =>
        t({
          id: "governance.clear-name",
          message: `Clear decision on ${{ target }}`,
          comment:
            "Accessible name of the Clear button in a row. The target placeholder is the package name, followed by the version when the decision covers one version. Must start with the visible label, Clear.",
        }),
      block: t({
        id: "governance.block",
        message: "Block",
        comment:
          "Row button that changes a quarantine into a block. Verb. Clients can't install a blocked package.",
      }),
      blockName: (target: string) =>
        t({
          id: "governance.block-name",
          message: `Block ${{ target }}`,
          comment:
            "Accessible name of the Block button in a row. The target placeholder is the package name, followed by the version when the decision covers one version. Must start with the visible label, Block.",
        }),
      openPackage: t({
        id: "governance.open-package",
        message: "Open package",
        comment: "Link to the package's page.",
      }),
      undo: t({
        id: "governance.undo",
        message: "Undo",
        comment:
          "Button in a notification that reverses the change that was just made.",
      }),

      // Single confirmations
      clearTitle: t({
        id: "governance.clear-title",
        message: "Clear manual decision?",
        comment: "Title of the dialog that confirms clearing one decision.",
      }),
      clearConfirm: t({
        id: "governance.clear-confirm",
        message: "Clear decision",
        comment: "Button that clears one manual decision.",
      }),
      blockTitle: t({
        id: "governance.block-title",
        message: "Block package?",
        comment: "Title of the dialog that confirms blocking one package.",
      }),
      blockConfirm: t({
        id: "governance.block-confirm",
        message: "Block package",
        comment: "Button that blocks one package.",
      }),
      tenantScope: (tenant: string) =>
        t({
          id: "governance.tenant-scope",
          message: `${{ tenant }} only`,
          comment:
            "Chip in a confirmation dialog saying the change applies to one tenant only. The placeholder is the tenant name.",
        }),
      cleared: (name: string) =>
        t({
          id: "governance.cleared",
          message: `Cleared the decision on ${{ name }}`,
          comment:
            "Notification after a manual decision was cleared. The placeholder is the package name.",
        }),
      blocked: (name: string) =>
        t({
          id: "governance.blocked",
          message: `Blocked ${{ name }}`,
          comment:
            "Notification after a package was blocked. The placeholder is the package name.",
        }),
      undone: (name: string) =>
        t({
          id: "governance.undone",
          message: `Undid the change to ${{ name }}`,
          comment:
            "Notification after Undo put the earlier decision back. The placeholder is the package name.",
        }),
      clearFailed: (name: string, reason: string) =>
        t({
          id: "governance.clear-failed",
          message: `Couldn’t clear the decision on ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the confirmation dialog. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      blockFailed: (name: string, reason: string) =>
        t({
          id: "governance.block-failed",
          message: `Couldn’t block ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the confirmation dialog. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      undoFailed: (reason: string) =>
        t({
          id: "governance.undo-failed",
          message: `Couldn’t undo the change. ${{ reason }}`,
          comment:
            "Error notification when Undo fails. The reason placeholder is a full sentence that explains why and what to do.",
        }),

      // Bulk
      bulkNoun: {
        one: t({
          id: "governance.bulk-noun-one",
          message: "package",
          comment:
            "Singular noun for the rows in bulk actions, for example Clear 1 package. A row can cover one version.",
        }),
        other: t({
          id: "governance.bulk-noun-other",
          message: "packages",
          comment:
            "Plural noun for the rows in bulk actions, for example Clear 3 packages. A row can cover one version.",
        }),
      },
      bulkClear: t({
        id: "governance.bulk-clear",
        message: "Clear",
        comment:
          "Bulk action verb. Followed by a count and noun, for example Clear 3 packages.",
      }),
      bulkCleared: t({
        id: "governance.bulk-cleared",
        message: "Cleared",
        comment:
          "Past tense of the bulk Clear action, followed by a count and noun, for example Cleared 3 packages.",
      }),
      bulkClearEffect: t({
        id: "governance.bulk-clear-effect",
        message:
          "These packages go back to the automatic rules. Clients can install each one unless those rules stop it. You can undo this.",
        comment: "Consequence shown before clearing several manual decisions.",
      }),
      bulkBlock: t({
        id: "governance.bulk-block",
        message: "Block",
        comment:
          "Bulk action verb. Followed by a count and noun, for example Block 3 packages.",
      }),
      bulkBlocked: t({
        id: "governance.bulk-blocked",
        message: "Blocked",
        comment:
          "Past tense of the bulk Block action, followed by a count and noun, for example Blocked 3 packages.",
      }),
      bulkBlockEffect: t({
        id: "governance.bulk-block-effect",
        message:
          "These packages are blocked. Clients can’t install them until a person clears the decisions. You can undo this.",
        comment: "Consequence shown before blocking several packages.",
      }),
      bulkSkipped: (skipped: number) =>
        t({
          id: "governance.bulk-skipped",
          message: plural(skipped, {
            one: "# skipped because no person is recorded as setting it",
            other: "# skipped because no person is recorded as setting them",
          }),
          comment:
            "Part of the notification after a bulk Clear that left some rows alone. Follows a sentence such as Cleared 2 packages.",
        }),
      bulkFailed: (reason: string) =>
        t({
          id: "governance.bulk-failed",
          message: `Some decisions weren’t changed. ${{ reason }}`,
          comment:
            "Error after a bulk action that failed for some rows. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      bulkBatchFailed: (reason: string) =>
        t({
          id: "governance.bulk-batch-failed",
          message: `No decisions were changed. ${{ reason }}`,
          comment:
            "Error after a bulk action that was rejected as a whole, so nothing changed. The reason placeholder is a full sentence that explains why and what to do.",
        }),
      reasonLabel: t({
        id: "governance.reason-label",
        message: "Reason",
        comment:
          "Label of the optional note explaining why a decision is cleared. Noun.",
      }),
      reasonPlaceholder: t({
        id: "governance.reason-placeholder",
        message: "For example, the advisory doesn’t apply to this project.",
        comment: "Example text in the reason field.",
      }),
      reasonHelp: t({
        id: "governance.reason-help",
        message: "Recorded in the audit log with your name and the time.",
        comment: "Help text under the optional reason field.",
      }),
      filtersSummary: (lens: GovernanceLens, n: number) => {
        const decision =
          lens === "quarantine"
            ? t({
                id: "governance.summary-quarantine",
                message: "Quarantined",
                comment:
                  "Which list a bulk action applies to, shown in the bulk confirmation.",
              })
            : t({
                id: "governance.summary-block",
                message: "Blocked",
                comment:
                  "Which list a bulk action applies to, shown in the bulk confirmation.",
              });
        const filters = t({
          id: "governance.summary-filters",
          message: plural(n, {
            one: "# filter applied",
            other: "# filters applied",
          }),
          comment: "Number of filters applied. Filter is a noun.",
        });
        return t({
          id: "governance.summary",
          message: `${{ decision }}, ${{ filters }}`,
          comment:
            "Scope line in the bulk confirmation, for example Quarantined, 2 filters applied.",
        });
      },

      // Detail
      detailPackage: t({
        id: "governance.detail-package",
        message: "Package",
        comment: "Detail label: the package name.",
      }),
      detailEcosystem: t({
        id: "governance.detail-ecosystem",
        message: "Ecosystem",
        comment: "Detail label: the package ecosystem.",
      }),
      detailScope: t({
        id: "governance.detail-scope",
        message: "Applies to",
        comment:
          "Detail label: whether the decision covers every version or one version.",
      }),
      detailScopeAll: t({
        id: "governance.detail-scope-all",
        message: "Every version",
        comment: "Detail value: the decision covers every version.",
      }),
      detailScopeOne: (version: string) =>
        t({
          id: "governance.detail-scope-one",
          message: `Version ${{ version }}`,
          comment:
            "Detail value: the decision covers one version. The placeholder is the version number.",
        }),
      detailEffect: t({
        id: "governance.detail-effect",
        message: "Effect",
        comment:
          "Detail label: what the decision does to clients that ask for the package.",
      }),
      effectQuarantine: t({
        id: "governance.effect-quarantine",
        message: "Quarantined by an administrator: clients can’t install it.",
        comment:
          "Detail value for a quarantine a person set. Says the cause and what clients experience.",
      }),
      effectBlock: t({
        id: "governance.effect-block",
        message: "Blocked by an administrator: clients can’t install it.",
        comment:
          "Detail value for a block a person set. Says the cause and what clients experience.",
      }),
      effectBlockNoSetter: t({
        id: "governance.effect-block-no-setter",
        message:
          "Blocked, with no person recorded: clients can’t install it. Clear isn’t offered here.",
        comment:
          "Detail value for a block with no person recorded as setting it, for example when that account no longer exists.",
      }),
      detailReason: t({
        id: "governance.detail-reason",
        message: "Reason",
        comment:
          "Detail label: the note a person gave when setting the decision.",
      }),
      detailSetBy: t({
        id: "governance.detail-set-by",
        message: "Set by",
        comment: "Detail label: the person who set the decision.",
      }),
      detailSetAt: t({
        id: "governance.detail-set-at",
        message: "Date set",
        comment: "Detail label: when the decision was set.",
      }),
      detailPage: t({
        id: "governance.detail-page",
        message: "Package page",
        comment: "Detail label for the link to the package's page.",
      }),
      copyName: t({
        id: "governance.copy-name",
        message: "Copy package name",
        comment: "Accessible name of the button that copies the package name.",
      }),
    }),
    [t],
  );
}

export type GovernanceMessages = ReturnType<typeof useGovernanceMessages>;
