import { useMemo } from "react";
import { i18n } from "@lingui/core";
import { msg, plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import type { Labeled } from "../../lib/api-types";
import type { BlockGate, BlockStatus } from "../../lib/types-blocked";

type Descriptor = ReturnType<typeof msg>;

const GATE_LABELS: Labeled<BlockGate, Descriptor> = {
  governance: msg({
    id: "blocked-packages.gate-governance",
    message: "Manual decision",
    comment:
      "Name of the check that refused a package: a person blocked it by hand.",
  }),
  advisory: msg({
    id: "blocked-packages.gate-advisory",
    message: "Vulnerability advisory",
    comment:
      "Name of the check that refused a package: a known vulnerability advisory matches it.",
  }),
  advisory_unavailable: msg({
    id: "blocked-packages.gate-advisory-unavailable",
    message: "Advisory check unavailable",
    comment:
      "Name of the check that refused a package: the advisory lookup failed and the tenant refuses packages when it cannot check.",
  }),
  license: msg({
    id: "blocked-packages.gate-license",
    message: "License policy",
    comment:
      "Name of the check that refused a package: its license is not allowed by the license policy.",
  }),
  reputation: msg({
    id: "blocked-packages.gate-reputation",
    message: "Name reputation",
    comment:
      "Name of the check that refused a package: its name looks like a typosquat or has a poor reputation.",
  }),
  min_age: msg({
    id: "blocked-packages.gate-min-age",
    message: "Release age",
    comment:
      "Name of the check that refused a package: it was released more recently than the minimum release age allows.",
  }),
  signature: msg({
    id: "blocked-packages.gate-signature",
    message: "Upstream verification",
    comment:
      "Name of the check that refused a package: what its upstream registry publishes for it (a signature or a checksum) is missing, does not match, or could not be checked.",
  }),
  attestation: msg({
    id: "blocked-packages.gate-attestation",
    message: "Build attestation",
    comment:
      "Name of the check that refused a package: the signed statement of who built it is missing where one is required, does not verify, or names a publisher the policy does not allow.",
  }),
};

const GATE_EXPLANATIONS: Labeled<BlockGate, Descriptor> = {
  governance: msg({
    id: "blocked-packages.gate-governance-explain",
    message: "A person blocked this package version by hand.",
    comment:
      "One-line explanation of the manual decision check, in the drawer.",
  }),
  advisory: msg({
    id: "blocked-packages.gate-advisory-explain",
    message: "Known vulnerability advisories match this package version.",
    comment:
      "One-line explanation of the vulnerability advisory check, in the drawer.",
  }),
  advisory_unavailable: msg({
    id: "blocked-packages.gate-advisory-unavailable-explain",
    message:
      "The advisory check could not run, and this tenant refuses packages it cannot check.",
    comment:
      "One-line explanation of the advisory check unavailable gate, in the drawer.",
  }),
  license: msg({
    id: "blocked-packages.gate-license-explain",
    message:
      "The license of this package version is not allowed by the license policy.",
    comment: "One-line explanation of the license policy check, in the drawer.",
  }),
  reputation: msg({
    id: "blocked-packages.gate-reputation-explain",
    message:
      "The package name looks like a typosquat or has a poor reputation.",
    comment:
      "One-line explanation of the name reputation check, in the drawer.",
  }),
  min_age: msg({
    id: "blocked-packages.gate-min-age-explain",
    message:
      "This version was released more recently than the minimum release age allows.",
    comment: "One-line explanation of the release age check, in the drawer.",
  }),
  signature: msg({
    id: "blocked-packages.gate-signature-explain",
    message:
      "What this version's registry publishes for it, a signature or a checksum, is missing, does not match, or could not be checked.",
    comment:
      "One-line explanation of the upstream verification check, in the drawer.",
  }),
  attestation: msg({
    id: "blocked-packages.gate-attestation-explain",
    message:
      "The signed statement of who built this version is missing where one is required, does not verify, or names a publisher your policy does not allow.",
    comment:
      "One-line explanation of the build attestation check, in the drawer.",
  }),
};

const STATUS_LABELS: Labeled<BlockStatus, Descriptor> = {
  active: msg({
    id: "blocked-packages.status-active",
    message: "Active",
    comment:
      "Status of a blocked package version: it is still refused when someone pulls it.",
  }),
  resolved: msg({
    id: "blocked-packages.status-resolved",
    message: "Resolved",
    comment:
      "Status of a blocked package version: the reason no longer applies, so it is served again.",
  }),
  excepted: msg({
    id: "blocked-packages.status-excepted",
    message: "Excepted",
    comment:
      "Status of a blocked package version: an exception lets it through.",
  }),
};

const lookup = (table: Labeled<string, Descriptor>, key: string) => {
  const d = (table as Record<string, Descriptor | undefined>)[key];
  return d ? i18n._(d) : key;
};

/** The gate's name in the active language; a gate this app has no name for shows as it is. */
export const gateLabel = (gate: string) => lookup(GATE_LABELS, gate);
export const gateExplanation = (gate: string) =>
  lookup(GATE_EXPLANATIONS, gate);
export const statusLabel = (status: string) => lookup(STATUS_LABELS, status);

export function useBlockedMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "blocked-packages.page-title",
        message: "Blocked packages",
        comment:
          "Heading of the page that lists package versions Kurra refused.",
      }),
      documentTitle: t({
        id: "blocked-packages.document-title",
        message: "Blocked packages | Kurra",
        comment: "Browser tab title of the blocked packages page.",
      }),
      routeKey: "compliance/blocked",
      description: t({
        id: "blocked-packages.description",
        message:
          "Package versions Kurra refuses to serve, including ones never downloaded because the first pull was stopped, and the exceptions and manual blocks that change that.",
        comment:
          "Description under the heading of the blocked packages page. An exception lets a blocked package through; a manual block is one a person set.",
      }),
      refreshAction: t({
        id: "blocked-packages.refresh-action",
        message: "Refresh",
        comment:
          "Button above the blocked packages list that loads it again. Verb.",
      }),
      filtersLabel: t({
        id: "blocked-packages.filters-label",
        message: "Blocked package filters",
        comment:
          "Accessible name of the filter bar above the blocked packages table.",
      }),
      searchLabel: t({
        id: "blocked-packages.search-label",
        message: "Search blocked packages",
        comment: "Accessible name of the search field above the list.",
      }),
      searchPlaceholder: t({
        id: "blocked-packages.search-placeholder",
        message: "Search package name",
        comment:
          "Placeholder of the search field above the list of blocked packages.",
      }),
      searchChip: (q: string) =>
        t({
          id: "blocked-packages.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what was typed.",
        }),
      filterStatus: t({
        id: "blocked-packages.filter-status",
        message: "Status",
        comment: "Filter label: whether a block still applies.",
      }),
      filterGate: t({
        id: "blocked-packages.filter-gate",
        message: "Gate",
        comment: "Filter label: the check that refused the package.",
      }),
      filterEcosystem: t({
        id: "blocked-packages.filter-ecosystem",
        message: "Ecosystem",
        comment: "Filter label: the package ecosystem, such as npm or PyPI.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "blocked-packages.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "An applied filter. The first placeholder is the filter name, the second its value.",
        }),
      resultsHeading: t({
        id: "blocked-packages.results-heading",
        message: "Blocked package versions",
        comment:
          "Heading, visible only to screen readers, above the table of blocked packages.",
      }),
      tableLabel: t({
        id: "blocked-packages.table-label",
        message: "Blocked package versions",
        comment: "Accessible name of the table of blocked packages.",
      }),
      colPackage: t({
        id: "blocked-packages.col-package",
        message: "Package",
        comment: "Table column: the package name and version.",
      }),
      colGate: t({
        id: "blocked-packages.col-gate",
        message: "Gate",
        comment: "Table column: the check that refused the package.",
      }),
      colStatus: t({
        id: "blocked-packages.col-status",
        message: "Status",
        comment: "Table column: whether the block still applies.",
      }),
      colLastBlocked: t({
        id: "blocked-packages.col-last-blocked",
        message: "Last blocked",
        comment: "Table column: when a pull of the package was last refused.",
      }),
      colBlockedPulls: t({
        id: "blocked-packages.col-blocked-pulls",
        message: "Blocked pulls",
        comment: "Table column: how many pulls were refused.",
      }),
      pullsNote: t({
        id: "blocked-packages.pulls-note",
        message: "Downloads of this version that were refused.",
        comment:
          "Note under the number of blocked pulls in the drawer: refused downloads of the version.",
      }),
      rowLabel: (name: string, gate: string) =>
        t({
          id: "blocked-packages.row-label",
          message: `${{ name }}, blocked by ${{ gate }}`,
          comment:
            "Accessible name of a row: the package, then the check that blocked it.",
        }),
      errorTitle: t({
        id: "blocked-packages.error-title",
        message: "Couldn't load blocked packages",
        comment: "Title of the message shown when the list fails to load.",
      }),
      emptyTitle: t({
        id: "blocked-packages.empty-title",
        message: "Nothing has been blocked",
        comment: "Title of the empty state when no package was refused.",
      }),
      emptyDescription: t({
        id: "blocked-packages.empty-description",
        message:
          "When a gate refuses a package version, it is listed here, even if it was never downloaded.",
        comment:
          "Description of the empty state of the blocked packages table.",
      }),
      noMatchTitle: t({
        id: "blocked-packages.no-match-title",
        message: "No blocked packages match your filters",
        comment: "Title shown when filters leave no blocked packages.",
      }),
      rangeLabel: t({
        id: "blocked-packages.range-label",
        message: "Blocked package pages",
        comment: "Accessible name of the paging controls under the table.",
      }),
      resultAnnouncement: (count: number, more: boolean) =>
        more
          ? t({
            id: "blocked-packages.result-announcement-more",
            message: plural(count, {
              one: "# blocked package, more available",
              other: "# blocked packages, more available",
            }),
            comment:
              "Announced to screen readers after the list loads, when more can be loaded.",
          })
          : t({
            id: "blocked-packages.result-announcement",
            message: plural(count, {
              one: "# blocked package",
              other: "# blocked packages",
            }),
            comment: "Announced to screen readers after the list loads.",
          }),
      noPermissionTitle: t({
        id: "blocked-packages.no-permission-title",
        message: "You need access to view blocked packages",
        comment: "Title shown when the person may not see blocked packages.",
      }),
      noPermissionDescription: t({
        id: "blocked-packages.no-permission-description",
        message:
          "Blocked packages are visible to people who can read compliance data. Ask an admin of this tenant for access.",
        comment:
          "Description shown when the person may not see blocked packages.",
      }),

      // Drawer
      drawerDescription: t({
        id: "blocked-packages.drawer-description",
        message: "Why Kurra refused this package version and how often.",
        comment: "Description under the title of the blocked package drawer.",
      }),
      scope: (tenant: string) =>
        t({
          id: "blocked-packages.scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip naming the tenant that the blocked package belongs to. The placeholder is the tenant name.",
        }),
      drawerLoading: t({
        id: "blocked-packages.drawer-loading",
        message: "Loading blocked package",
        comment: "Accessible name of the loading placeholder in the drawer.",
      }),
      drawerErrorTitle: t({
        id: "blocked-packages.drawer-error-title",
        message: "Couldn't load this blocked package",
        comment: "Title of the message shown when the drawer fails to load.",
      }),
      drawerGone: t({
        id: "blocked-packages.drawer-gone",
        message: "This entry no longer exists.",
        comment: "Shown in the drawer when the entry was not found.",
      }),
      retryAction: t({
        id: "blocked-packages.retry-action",
        message: "Try again",
        comment: "Button in an error message that loads the data again. Verb.",
      }),
      factEcosystem: t({
        id: "blocked-packages.fact-ecosystem",
        message: "Ecosystem",
        comment: "Drawer label: the package ecosystem.",
      }),
      hostedMark: t({
        id: "blocked-packages.hosted-mark",
        message: "Hosted",
        comment:
          "Marks a package published to one of your hosted registries, as opposed to one a mirror cached. Shown after the package name in a row and after the ecosystem in the drawer.",
      }),
      factVersion: t({
        id: "blocked-packages.fact-version",
        message: "Version",
        comment: "Drawer label: the package version.",
      }),
      factFile: t({
        id: "blocked-packages.fact-file",
        message: "File",
        comment: "Drawer label: the name of the package file that was pulled.",
      }),
      factGate: t({
        id: "blocked-packages.fact-gate",
        message: "Gate",
        comment: "Drawer label: the check that refused the package.",
      }),
      factStatus: t({
        id: "blocked-packages.fact-status",
        message: "Status",
        comment: "Drawer label: whether the block still applies.",
      }),
      factFirstBlocked: t({
        id: "blocked-packages.fact-first-blocked",
        message: "First blocked",
        comment: "Drawer label: when a pull was first refused.",
      }),
      factLastBlocked: t({
        id: "blocked-packages.fact-last-blocked",
        message: "Last blocked",
        comment: "Drawer label: when a pull was last refused.",
      }),
      factBlockedPulls: t({
        id: "blocked-packages.fact-blocked-pulls",
        message: "Blocked pulls",
        comment: "Drawer label: how many pulls were refused.",
      }),
      factResolvedAt: t({
        id: "blocked-packages.fact-resolved-at",
        message: "Resolved",
        comment: "Drawer label: when the block stopped applying.",
      }),
      factBlockedBy: t({
        id: "blocked-packages.fact-blocked-by",
        message: "Blocked by",
        comment:
          "Drawer label: the person who blocked the package by hand, or that a policy blocked it automatically.",
      }),
      factUnblockedBy: t({
        id: "blocked-packages.fact-unblocked-by",
        message: "Unblocked by",
        comment:
          "Drawer label: the person whose action ended the block or let the package through, or that it happened automatically.",
      }),
      actorPolicy: t({
        id: "blocked-packages.actor-policy",
        message: "Policy, automatically",
        comment:
          "Drawer value for Blocked by: no person blocked it; the check named under Gate did.",
      }),
      actorAutomatic: t({
        id: "blocked-packages.actor-automatic",
        message: "Automatically",
        comment:
          "Drawer value for Unblocked by: no person did it; Kurra did, for the reason shown under it.",
      }),
      actorNotRecorded: t({
        id: "blocked-packages.actor-not-recorded",
        message: "Not recorded",
        comment:
          "Drawer value for Blocked by or Unblocked by: Kurra has no record of who it was, for example a block from before this was recorded.",
      }),
      causeBlockRemoved: t({
        id: "blocked-packages.cause-block-removed",
        message: "Cleared the manual block.",
        comment: "Note under Unblocked by: what the person did.",
      }),
      causeException: t({
        id: "blocked-packages.cause-exception",
        message: "Added an exception.",
        comment: "Note under Unblocked by: what the person did.",
      }),
      causeRecheck: t({
        id: "blocked-packages.cause-recheck",
        message: "Ran a re-check.",
        comment:
          "Note under Unblocked by: the person asked Kurra to check the package again, and the check let it through.",
      }),
      causeAutoRecheckResolved: t({
        id: "blocked-packages.cause-auto-recheck-resolved",
        message: "A scheduled re-check found it is no longer refused.",
        comment:
          "Note under Unblocked by (Automatically): the regular background check found the reason for the block no longer applies.",
      }),
      causeAutoRecheckExcepted: t({
        id: "blocked-packages.cause-auto-recheck-excepted",
        message: "A scheduled re-check found an exception covers it.",
        comment:
          "Note under Unblocked by (Automatically): the regular background check found an exception that lets the package through.",
      }),
      causeReleaseAge: t({
        id: "blocked-packages.cause-release-age",
        message: "It passed the minimum release age.",
        comment:
          "Note under Unblocked by (Automatically): the version became old enough for the release-age policy.",
      }),
      factAvailableAt: t({
        id: "blocked-packages.fact-available-at",
        message: "Clears the release-age policy",
        comment:
          "Drawer label: the date and time when this version becomes old enough to pass the minimum release age.",
      }),
      availableNote: t({
        id: "blocked-packages.available-note",
        message: "Resolves automatically once it clears.",
        comment:
          "Note under the release-age date in the drawer: the block ends by itself, nothing to do.",
      }),
      viewPackageAction: t({
        id: "blocked-packages.view-package-action",
        message: "View package",
        comment:
          "Drawer link that opens the package's page in the package browser.",
      }),
      reasonsHeading: t({
        id: "blocked-packages.reasons-heading",
        message: "Reasons",
        comment:
          "Drawer heading above the list of reasons the package was refused.",
      }),
      noReasons: t({
        id: "blocked-packages.no-reasons",
        message: "No reason was recorded.",
        comment: "Shown in the drawer when an entry has no reasons.",
      }),
      referencesHeading: t({
        id: "blocked-packages.references-heading",
        message: "References",
        comment:
          "Drawer heading above the list of advisory ids that relate to the block.",
      }),

      // Re-check
      recheckAction: t({
        id: "blocked-packages.recheck-action",
        message: "Re-check now",
        comment:
          "Drawer button that runs the check that blocked this package again, against current advisories and policy. Verb.",
      }),
      recheckResolvedToast: t({
        id: "blocked-packages.recheck-resolved",
        message: "No longer blocked. The entry is marked resolved.",
        comment:
          "Toast after a re-check found the package is no longer refused.",
      }),
      recheckActiveToast: t({
        id: "blocked-packages.recheck-active",
        message: "Still blocked.",
        comment: "Toast after a re-check found the package is still refused.",
      }),
      recheckExceptedToast: t({
        id: "blocked-packages.recheck-excepted",
        message:
          "Still refused by the check, but an exception lets it through.",
        comment:
          "Toast after a re-check found the package is still refused but an exception covers it.",
      }),
      recheckFailedToast: t({
        id: "blocked-packages.recheck-failed",
        message: "The check couldn't be completed. Try again later.",
        comment:
          "Toast when a re-check failed, for example because advisory data could not be read.",
      }),

      // Exceptions
      addExceptionAction: t({
        id: "blocked-packages.exception-add-action",
        message: "Add exception",
        comment:
          "Drawer button and row menu item that open the form to let a blocked package through. Verb.",
      }),
      colActions: t({
        id: "blocked-packages.col-actions",
        message: "Actions",
        comment: "Column header of the row actions menu.",
      }),
      viewDetailsAction: t({
        id: "blocked-packages.view-details-action",
        message: "View details",
        comment: "Row menu item that opens the entry's drawer.",
      }),
      openPackageLabel: (name: string) =>
        t({
          id: "blocked-packages.open-package-label",
          message: `Open ${{ name }} in the package browser`,
          comment:
            "Accessible name of the package link in a row. The placeholder is the package name and version.",
        }),
      blockedToast: t({
        id: "blocked-packages.block-done",
        message: "Package blocked. Every pull of it is now refused.",
        comment: "Toast after a package was blocked by hand.",
      }),
      blockFailed: t({
        id: "blocked-packages.block-failed",
        message: "Couldn't block the package.",
        comment:
          "Start of the error shown in the block a package form when saving failed. A reason follows.",
      }),
      removeExceptionAction: t({
        id: "blocked-packages.exception-remove-action",
        message: "Remove exception",
        comment:
          "Drawer button that removes the exception so the package is blocked again. Verb.",
      }),
      exceptionUnsupported: t({
        id: "blocked-packages.exception-unsupported",
        message: "Exceptions aren't available for this check yet.",
        comment:
          "Note in the drawer when the check that refused the package cannot be excepted.",
      }),
      exceptionHeading: t({
        id: "blocked-packages.exception-heading",
        message: "Exception",
        comment:
          "Drawer heading above the exception that lets this package through.",
      }),
      exceptionLoading: t({
        id: "blocked-packages.exception-loading",
        message: "Loading exception",
        comment:
          "Accessible name of the placeholder while the exception loads.",
      }),
      exceptionLoadFailed: t({
        id: "blocked-packages.exception-load-failed",
        message: "Couldn't load the exception.",
        comment: "Shown in the drawer when the exception could not be read.",
      }),
      exceptionMissing: t({
        id: "blocked-packages.exception-missing",
        message: "No exception was found for this package version.",
        comment:
          "Shown in the drawer when the entry is excepted but no matching exception was returned.",
      }),
      exceptionReason: t({
        id: "blocked-packages.exception-reason",
        message: "Reason",
        comment: "Exception label: why the package was let through.",
      }),
      exceptionAppliesTo: t({
        id: "blocked-packages.exception-applies-to",
        message: "Applies to",
        comment: "Exception label: which versions the exception covers.",
      }),
      exceptionScope: t({
        id: "blocked-packages.exception-scope",
        message: "Checks covered",
        comment: "Exception label: which automated checks it lets through.",
      }),
      exceptionAdvisories: t({
        id: "blocked-packages.exception-advisories",
        message: "Accepted advisories",
        comment: "Exception label: the advisory ids the exception accepts.",
      }),
      exceptionAnyAdvisory: t({
        id: "blocked-packages.exception-any-advisory",
        message: "Any advisory",
        comment: "Exception value: every advisory is accepted.",
      }),
      exceptionExpires: t({
        id: "blocked-packages.exception-expires",
        message: "Expires",
        comment: "Exception label: when the exception stops applying.",
      }),
      exceptionNeverExpires: t({
        id: "blocked-packages.exception-never-expires",
        message: "Never",
        comment: "Exception value: it does not expire.",
      }),
      exceptionSetBy: t({
        id: "blocked-packages.exception-set-by",
        message: "Added by",
        comment: "Exception label: the person who added it.",
      }),
      exceptionSetAt: t({
        id: "blocked-packages.exception-set-at",
        message: "Added",
        comment: "Exception label: when it was added.",
      }),
      exceptionAppliesVersion: (version: string) =>
        t({
          id: "blocked-packages.exception-applies-version",
          message: `Version ${{ version }}`,
          comment:
            "Exception value: it covers one version. The placeholder is the version.",
        }),
      exceptionAppliesPackage: t({
        id: "blocked-packages.exception-applies-package",
        message: "Every version",
        comment: "Exception value: it covers every version of the package.",
      }),
      exceptionScopeAll: t({
        id: "blocked-packages.exception-scope-all",
        message: "All automated checks",
        comment: "Exception value: it covers every automated check.",
      }),
      exceptionScopeAdvisory: t({
        id: "blocked-packages.exception-scope-advisory",
        message: "Vulnerability advisories only",
        comment: "Exception value: it covers only the advisory check.",
      }),
      exceptionScopeLicense: t({
        id: "blocked-packages.exception-scope-license",
        message: "License policy only",
        comment: "Exception value: it covers only the license check.",
      }),
      exceptionScopeMinAge: t({
        id: "blocked-packages.exception-scope-min-age",
        message: "Release age only",
        comment: "Exception value: it covers only the release-age check.",
      }),
      exceptionScopeReputation: t({
        id: "blocked-packages.exception-scope-reputation",
        message: "Name reputation only",
        comment: "Exception value: it covers only the name-reputation check.",
      }),
      exceptionScopeSignature: t({
        id: "blocked-packages.exception-scope-signature",
        message: "Upstream verification only",
        comment:
          "Exception value: it covers only the upstream verification check.",
      }),
      exceptionScopeAttestation: t({
        id: "blocked-packages.exception-scope-attestation",
        message: "Build attestation only",
        comment: "Exception value: it covers only the build attestation check.",
      }),

      // Add exception dialog
      addTitle: t({
        id: "blocked-packages.exception-add-title",
        message: "Add exception",
        comment: "Title of the form that lets a blocked package through.",
      }),
      addDescription: t({
        id: "blocked-packages.exception-add-description",
        message:
          "Let this package through when you know the check is a false positive. The exception is recorded in the audit log.",
        comment: "Description under the title of the add exception form.",
      }),
      addSubmit: t({
        id: "blocked-packages.exception-add-submit",
        message: "Add exception",
        comment: "Submit button of the add exception form. Verb.",
      }),
      addedToast: t({
        id: "blocked-packages.exception-added",
        message: "Exception added",
        comment: "Toast after an exception was added.",
      }),
      addFailed: t({
        id: "blocked-packages.exception-add-failed",
        message: "Couldn't add the exception.",
        comment:
          "Start of the error shown in the add exception form when saving failed. A reason follows.",
      }),
      appliesLabel: t({
        id: "blocked-packages.exception-applies-label",
        message: "Applies to",
        comment: "Form label: which versions the exception covers.",
      }),
      appliesThisVersion: t({
        id: "blocked-packages.exception-applies-this-version",
        message: "This version",
        comment: "Form option: the exception covers only the blocked version.",
      }),
      appliesEveryVersion: (name: string) =>
        t({
          id: "blocked-packages.exception-applies-every-version",
          message: `Every version of ${{ name }}`,
          comment:
            "Form option: the exception covers all versions. The placeholder is the package name.",
        }),
      scopeLabel: t({
        id: "blocked-packages.exception-scope-label",
        message: "Checks covered",
        comment:
          "Form label: which automated checks the exception lets through.",
      }),
      scopeOnlyThis: t({
        id: "blocked-packages.exception-scope-only-this",
        message: "Only this check",
        comment:
          "Form option: the exception covers only the check that refused the package.",
      }),
      scopeOnlyReleaseAge: t({
        id: "blocked-packages.exception-scope-only-release-age",
        message: "Only the release-age check",
        comment:
          "Form option: the exception covers only the minimum release age check.",
      }),
      scopeOnlyReputation: t({
        id: "blocked-packages.exception-scope-only-reputation",
        message: "Only the name-reputation check",
        comment:
          "Form option: the exception covers only the name reputation check.",
      }),
      scopeOnlySignature: t({
        id: "blocked-packages.exception-scope-only-signature",
        message: "Only the upstream verification check",
        comment:
          "Form option: the exception covers only the upstream verification check.",
      }),
      scopeOnlyAttestation: t({
        id: "blocked-packages.exception-scope-only-attestation",
        message: "Only the build attestation check",
        comment:
          "Form option: the exception covers only the build attestation check.",
      }),
      scopeAllChecks: t({
        id: "blocked-packages.exception-scope-all-checks",
        message: "All automated checks",
        comment: "Form option: the exception covers every automated check.",
      }),
      acceptOnlyToggle: t({
        id: "blocked-packages.exception-accept-only-toggle",
        message: "Accept only these advisories",
        comment:
          "Form switch label: limit the exception to the advisories listed below.",
      }),
      acceptOnlyHelp: t({
        id: "blocked-packages.exception-accept-only-help",
        message: "A new advisory will block this package again.",
        comment:
          "Helper text under the switch that limits the exception to the listed advisories.",
      }),
      acceptAnyHelp: t({
        id: "blocked-packages.exception-accept-any-help",
        message: "Accept any advisory, including ones published later.",
        comment:
          "Helper text under the switch when the exception accepts every advisory.",
      }),
      advisoriesLabel: t({
        id: "blocked-packages.exception-advisories-label",
        message: "Advisories to accept",
        comment: "Form label of the list of advisory checkboxes.",
      }),
      noAdvisoriesChosen: t({
        id: "blocked-packages.exception-no-advisories",
        message: "Choose at least one advisory, or accept any advisory.",
        comment:
          "Form error when the advisory list is limited but nothing is checked.",
      }),
      expiresLabel: t({
        id: "blocked-packages.exception-expires-label",
        message: "Expires",
        comment: "Form label: when the exception stops applying.",
      }),
      expiryNever: t({
        id: "blocked-packages.exception-expiry-never",
        message: "Never",
        comment: "Form option: the exception does not expire.",
      }),
      expiry30: t({
        id: "blocked-packages.exception-expiry-30",
        message: "In 30 days",
        comment: "Form option: the exception expires after 30 days.",
      }),
      expiry90: t({
        id: "blocked-packages.exception-expiry-90",
        message: "In 90 days",
        comment: "Form option: the exception expires after 90 days.",
      }),
      expiry365: t({
        id: "blocked-packages.exception-expiry-365",
        message: "In 1 year",
        comment: "Form option: the exception expires after one year.",
      }),
      expiryCustomDays: t({
        id: "blocked-packages.exception-expiry-custom-days",
        message: "Custom number of days",
        comment:
          "Form option: the person types how many days until the exception expires.",
      }),
      expiryCustomDate: t({
        id: "blocked-packages.exception-expiry-custom-date",
        message: "Custom date",
        comment:
          "Form option: the person picks the date the exception expires.",
      }),
      expiryDaysLabel: t({
        id: "blocked-packages.exception-expiry-days-label",
        message: "Days until it expires",
        comment: "Label of the number field for a custom expiry in days.",
      }),
      expiryDateLabel: t({
        id: "blocked-packages.exception-expiry-date-label",
        message: "Expiry date",
        comment: "Label of the date field for a custom expiry date.",
      }),
      expiryDaysInvalid: (min: number, max: number) =>
        t({
          id: "blocked-packages.exception-expiry-days-invalid",
          message: `Enter a whole number of days from ${min} to ${max}.`,
          comment:
            "Form error for a custom expiry in days. The placeholders are the smallest and largest number of days.",
        }),
      expiryDateRequired: t({
        id: "blocked-packages.exception-expiry-date-required",
        message: "Choose a date.",
        comment: "Form error when a custom expiry date is not chosen.",
      }),
      expiryDatePast: t({
        id: "blocked-packages.exception-expiry-date-past",
        message: "Choose today or a later date.",
        comment:
          "Form error when the custom expiry date has already passed. The exception lasts through the chosen day.",
      }),
      advisoryLinkLabel: (id: string) =>
        t({
          id: "blocked-packages.advisory-link-label",
          message: `Open details for ${{ id }} in a new tab`,
          comment:
            "Accessible name of a link to the page about an advisory. The placeholder is the advisory id.",
        }),
      advisoryWithSeverity: (title: string, severity: string) =>
        t({
          id: "blocked-packages.advisory-with-severity",
          message: `${{ title }} (${{ severity }})`,
          comment:
            "An advisory's title followed by its severity in brackets. The placeholders are the title and the severity.",
        }),
      expiresHelp: t({
        id: "blocked-packages.exception-expires-help",
        message: "When it expires, the package is checked again.",
        comment: "Helper text under the expiry select.",
      }),
      reasonLabel: t({
        id: "blocked-packages.exception-reason-label",
        message: "Reason",
        comment: "Form label: why the package is being let through.",
      }),
      reasonHelp: t({
        id: "blocked-packages.exception-reason-help",
        message: "Say why this is safe. It is kept in the audit log.",
        comment:
          "Helper text under the reason field of the add exception form.",
      }),
      reasonRequired: t({
        id: "blocked-packages.exception-reason-required",
        message: "Enter a reason.",
        comment: "Form error when the reason is empty.",
      }),
      reasonTooLong: (max: number) =>
        t({
          id: "blocked-packages.exception-reason-too-long",
          message: `Use ${max} characters or fewer.`,
          comment:
            "Form error when the reason is too long. The placeholder is the maximum length.",
        }),

      // Remove exception dialog
      removeTitle: t({
        id: "blocked-packages.exception-remove-title",
        message: "Remove this exception?",
        comment: "Title of the confirmation that removes an exception.",
      }),
      removeEffect: (identity: string) =>
        t({
          id: "blocked-packages.exception-remove-effect",
          message: `${identity} is checked again and may be blocked.`,
          comment:
            "Effect line of the remove exception confirmation. The placeholder is the package name and version.",
        }),
      removeConsequenceAudit: t({
        id: "blocked-packages.exception-remove-audit",
        message: "The removal is recorded in the audit log.",
        comment: "Consequence line of the remove exception confirmation.",
      }),
      removeConfirm: t({
        id: "blocked-packages.exception-remove-confirm",
        message: "Remove exception",
        comment: "Confirm button that removes the exception. Verb.",
      }),
      removeReasonLabel: t({
        id: "blocked-packages.exception-remove-reason-label",
        message: "Reason",
        comment: "Label of the optional reason for removing the exception.",
      }),
      removedToast: t({
        id: "blocked-packages.exception-removed",
        message: "Exception removed",
        comment: "Toast after an exception was removed.",
      }),
      removeFailed: t({
        id: "blocked-packages.exception-remove-failed",
        message: "Couldn't remove the exception.",
        comment:
          "Start of the error shown when removing failed. A reason follows.",
      }),
    }),
    [t],
  );
}

export type BlockedMessages = ReturnType<typeof useBlockedMessages>;
