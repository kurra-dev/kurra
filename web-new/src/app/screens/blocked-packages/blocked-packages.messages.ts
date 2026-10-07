import { useMemo } from "react";
import { i18n } from "@lingui/core";
import { msg, plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

type Descriptor = ReturnType<typeof msg>;

const GATE_LABELS: Record<string, Descriptor> = {
  governance: msg({
    id: "blocked-packages.gate-governance",
    message: "Manual decision",
    comment:
      "Name of the check that refused a package: a person decided to block or quarantine it in governance.",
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
};

const GATE_EXPLANATIONS: Record<string, Descriptor> = {
  governance: msg({
    id: "blocked-packages.gate-governance-explain",
    message: "A person decided to block or quarantine this package version.",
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
};

const DECISION_LABELS: Record<string, Descriptor> = {
  quarantine: msg({
    id: "blocked-packages.decision-quarantine",
    message: "Quarantined",
    comment:
      "Decision on a package version: held back until a person reviews it.",
  }),
  block: msg({
    id: "blocked-packages.decision-block",
    message: "Blocked",
    comment: "Decision on a package version: refused outright.",
  }),
};

const STATUS_LABELS: Record<string, Descriptor> = {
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

const lookup = (table: Record<string, Descriptor>, key: string) => {
  const d = table[key];
  return d ? i18n._(d) : key;
};

/** The gate's name in the active language; a gate this app has no name for shows as it is. */
export const gateLabel = (gate: string) => lookup(GATE_LABELS, gate);
export const gateExplanation = (gate: string) =>
  lookup(GATE_EXPLANATIONS, gate);
export const decisionLabel = (decision: string) =>
  lookup(DECISION_LABELS, decision);
export const statusLabel = (status: string) => lookup(STATUS_LABELS, status);

export function useBlockedMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "blocked-packages.page-title",
        message: "Blocked packages",
        comment:
          "Heading of the page that lists package versions kurra refused.",
      }),
      documentTitle: t({
        id: "blocked-packages.document-title",
        message: "Blocked packages | kurra",
        comment: "Browser tab title of the blocked packages page.",
      }),
      routeKey: "compliance/blocked",
      description: t({
        id: "blocked-packages.description",
        message:
          "Package versions kurra refused to serve, including ones never downloaded because the first pull was stopped.",
        comment: "Description under the heading of the blocked packages page.",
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
      filterDecision: t({
        id: "blocked-packages.filter-decision",
        message: "Decision",
        comment:
          "Filter label: whether the package was blocked or quarantined.",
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
      colDecision: t({
        id: "blocked-packages.col-decision",
        message: "Decision",
        comment: "Table column: blocked or quarantined.",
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
        message:
          "About this many pulls were refused. Pulls are counted at most once a minute for each package and gate.",
        comment:
          "Tooltip on the number of blocked pulls: the count is approximate because it is recorded at most once a minute.",
      }),
      approx: (count: string) =>
        t({
          id: "blocked-packages.approx-count",
          message: `About ${{ count }}`,
          comment:
            "A number of refused pulls that is approximate. The placeholder is the formatted number.",
        }),
      rowLabel: (name: string, gate: string, decision: string) =>
        t({
          id: "blocked-packages.row-label",
          message: `${{ name }}, ${{ decision }} by ${{ gate }}`,
          comment:
            "Accessible name of a row: the package, then the decision and the check that made it.",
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
        message: "Why kurra refused this package version and how often.",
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
      closeAction: t({
        id: "blocked-packages.close-action",
        message: "Close",
        comment: "Button that closes the blocked package drawer. Verb.",
      }),
      factEcosystem: t({
        id: "blocked-packages.fact-ecosystem",
        message: "Ecosystem",
        comment: "Drawer label: the package ecosystem.",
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
      factDecision: t({
        id: "blocked-packages.fact-decision",
        message: "Decision",
        comment: "Drawer label: blocked or quarantined.",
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
      openAdvisory: (id: string) =>
        t({
          id: "blocked-packages.open-advisory",
          message: `Open advisory ${{ id }} on GitHub`,
          comment:
            "Accessible name of a link to a GitHub advisory page. The placeholder is the advisory id.",
        }),
    }),
    [t],
  );
}

export type BlockedMessages = ReturnType<typeof useBlockedMessages>;
