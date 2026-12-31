import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { CvssMetricKey } from "../../lib/cvss";

/** The advisory severities, lowest first. */
export type SeverityKey = "info" | "low" | "moderate" | "high" | "critical";

/** CVSS value words, shared by the metrics that use them. */
type CvssValueKey =
  | "network"
  | "adjacent"
  | "local"
  | "physical"
  | "low"
  | "high"
  | "none"
  | "required"
  | "unchanged"
  | "changed";

const METRIC_VALUES: Record<CvssMetricKey, Record<string, CvssValueKey>> = {
  AV: { N: "network", A: "adjacent", L: "local", P: "physical" },
  AC: { L: "low", H: "high" },
  PR: { N: "none", L: "low", H: "high" },
  UI: { N: "none", R: "required" },
  S: { U: "unchanged", C: "changed" },
  C: { N: "none", L: "low", H: "high" },
  I: { N: "none", L: "low", H: "high" },
  A: { N: "none", L: "low", H: "high" },
};

/** Copy for the Security advisories page. No literal text lives in the components. */
export function useAdvisoriesMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const severity: Record<SeverityKey, string> = {
      info: t({
        id: "security-advisories.severity-info",
        message: "Info",
        comment: "Advisory severity, the lowest level.",
      }),
      low: t({
        id: "security-advisories.severity-low",
        message: "Low",
        comment: "Advisory severity, the second lowest level.",
      }),
      moderate: t({
        id: "security-advisories.severity-moderate",
        message: "Moderate",
        comment: "Advisory severity, the middle level.",
      }),
      high: t({
        id: "security-advisories.severity-high",
        message: "High",
        comment: "Advisory severity, the second highest level.",
      }),
      critical: t({
        id: "security-advisories.severity-critical",
        message: "Critical",
        comment: "Advisory severity, the highest level.",
      }),
    };

    const noSeverity = t({
      id: "security-advisories.no-severity",
      message: "Unknown",
      comment: "Severity shown when the advisory source gave none.",
    });

    const cvssMetricLabels: Record<CvssMetricKey, string> = {
      AV: t({
        id: "security-advisories.cvss-metric-av",
        message: "Attack vector",
        comment: "CVSS base metric name: how the vulnerability is reached.",
      }),
      AC: t({
        id: "security-advisories.cvss-metric-ac",
        message: "Attack complexity",
        comment: "CVSS base metric name.",
      }),
      PR: t({
        id: "security-advisories.cvss-metric-pr",
        message: "Privileges required",
        comment: "CVSS base metric name.",
      }),
      UI: t({
        id: "security-advisories.cvss-metric-ui",
        message: "User interaction",
        comment: "CVSS base metric name.",
      }),
      S: t({
        id: "security-advisories.cvss-metric-s",
        message: "Scope",
        comment: "CVSS base metric name.",
      }),
      C: t({
        id: "security-advisories.cvss-metric-c",
        message: "Confidentiality",
        comment: "CVSS base metric name: the impact on confidentiality.",
      }),
      I: t({
        id: "security-advisories.cvss-metric-i",
        message: "Integrity",
        comment: "CVSS base metric name: the impact on integrity.",
      }),
      A: t({
        id: "security-advisories.cvss-metric-a",
        message: "Availability",
        comment: "CVSS base metric name: the impact on availability.",
      }),
    };

    const cvssValues: Record<CvssValueKey, string> = {
      network: t({
        id: "security-advisories.cvss-value-network",
        message: "Network",
        comment: "CVSS metric value for Attack vector.",
      }),
      adjacent: t({
        id: "security-advisories.cvss-value-adjacent",
        message: "Adjacent",
        comment: "CVSS metric value for Attack vector.",
      }),
      local: t({
        id: "security-advisories.cvss-value-local",
        message: "Local",
        comment: "CVSS metric value for Attack vector.",
      }),
      physical: t({
        id: "security-advisories.cvss-value-physical",
        message: "Physical",
        comment: "CVSS metric value for Attack vector.",
      }),
      low: t({
        id: "security-advisories.cvss-value-low",
        message: "Low",
        comment:
          "CVSS metric value: low complexity, low privileges or low impact.",
      }),
      high: t({
        id: "security-advisories.cvss-value-high",
        message: "High",
        comment:
          "CVSS metric value: high complexity, high privileges or high impact.",
      }),
      none: t({
        id: "security-advisories.cvss-value-none",
        message: "None",
        comment:
          "CVSS metric value: no privileges required, no user interaction or no impact.",
      }),
      required: t({
        id: "security-advisories.cvss-value-required",
        message: "Required",
        comment: "CVSS metric value for User interaction.",
      }),
      unchanged: t({
        id: "security-advisories.cvss-value-unchanged",
        message: "Unchanged",
        comment: "CVSS metric value for Scope.",
      }),
      changed: t({
        id: "security-advisories.cvss-value-changed",
        message: "Changed",
        comment: "CVSS metric value for Scope.",
      }),
    };

    return {
      pageTitle: t({
        id: "security-advisories.page-title",
        message: "Security advisories",
        comment: "Page heading.",
      }),
      documentTitle: t({
        id: "security-advisories.document-title",
        message: "Security advisories | Kurra",
        comment:
          "Browser tab title. Kurra is the product name and stays untranslated.",
      }),
      routeKey: "compliance/security",
      description: t({
        id: "security-advisories.description",
        message:
          "Cached package versions with an advisory on file, across every ecosystem Kurra checks.",
        comment:
          "Under the page heading. An advisory is a published security notice about a package version.",
      }),
      tableLabel: t({
        id: "security-advisories.table-label",
        message: "Cached versions with advisories",
        comment: "Accessible name of the main table.",
      }),
      resultsHeading: t({
        id: "security-advisories.results-heading",
        message: "Versions with advisories",
        comment: "Heading read by screen readers before the results.",
      }),

      // Columns, in the order a reader scans a row: what, how serious, how many, what kurra decided, how fresh.
      colPackage: t({
        id: "security-advisories.col-package",
        message: "Package",
        comment: "Table column header.",
      }),
      colEcosystem: t({
        id: "security-advisories.col-ecosystem",
        message: "Ecosystem",
        comment: "Table column header, for example npm.",
      }),
      colSeverity: t({
        id: "security-advisories.col-severity",
        message: "Highest severity",
        comment:
          "Table column header: the most serious advisory on a package version.",
      }),
      colExploitLikelihood: t({
        id: "security-advisories.col-exploit-likelihood",
        message: "Exploit likelihood",
        comment:
          "Table column header: how likely the most exploitable advisory on a package version is to be exploited, as an EPSS score.",
      }),
      colAdvisories: t({
        id: "security-advisories.col-advisories",
        message: "Advisories",
        comment: "Table column header: how many advisories a version has.",
      }),
      colDecision: t({
        id: "security-advisories.col-decision",
        message: "Decision",
        comment:
          "Table column header: Allowed or Blocked for a package version.",
      }),
      colActions: t({
        id: "security-advisories.col-actions",
        message: "Actions",
        comment: "Column header of the row actions menu.",
      }),
      blockVersionAction: t({
        id: "security-advisories.block-version-action",
        message: "Block this version",
        comment:
          "Row menu item that stops Kurra serving this package version. Opens a dialog that asks for a reason.",
      }),
      blockNeedsWrite: t({
        id: "security-advisories.block-needs-write",
        message:
          "Blocking needs the governance:write permission. Ask an administrator for access.",
        comment:
          "Why the row's block action isn't available. governance:write is a permission key and stays as written.",
      }),
      blockNeedsPlan: t({
        id: "security-advisories.block-needs-plan",
        message: "Manual decisions require the Enterprise plan.",
        comment:
          "Why the row's block action isn't available. Enterprise is a plan name.",
      }),
      colChecked: t({
        id: "security-advisories.col-checked",
        message: "Last checked",
        comment:
          "Table column header: when Kurra last looked up advisories for the version.",
      }),
      notEvaluated: t({
        id: "security-advisories.not-evaluated",
        message: "Not evaluated",
        comment:
          "Shown in the Decision column when Kurra has no decision to show for the version. It does not mean allowed.",
      }),
      noSeverity,
      severity,
      /** The word for a severity from the API; an unknown word is shown as given. */
      severityLabel: (value: string) =>
        (severity as Record<string, string | undefined>)[value] ??
        (value || noSeverity),
      rowLabel: (pkg: string, level: string, count: number) =>
        t({
          id: "security-advisories.row-label",
          message: `${{ pkg }}, highest severity ${{ level }}, ${plural(count, {
            one: "# advisory",
            other: "# advisories",
          })}`,
          comment:
            "Accessible name of a table row. The first placeholder is a package name and version.",
        }),

      // Row detail.
      detailPackage: t({
        id: "security-advisories.detail-package",
        message: "Package",
        comment: "Label in the row detail, above the package name.",
      }),
      detailVersion: t({
        id: "security-advisories.detail-version",
        message: "Version",
        comment: "Label in the row detail, for the package version.",
      }),
      detailImage: t({
        id: "security-advisories.detail-image",
        message: "Image",
        comment:
          "Label in the row detail of a container image, above the image (repository) name.",
      }),
      detailDigest: t({
        id: "security-advisories.detail-digest",
        message: "Digest",
        comment:
          "Label in the row detail of a container image, for its manifest digest (sha256:...).",
      }),
      detailPackagesAffected: t({
        id: "security-advisories.detail-packages-affected",
        message: "Packages affected",
        comment:
          "Label in the row detail of a container image: how many of the packages inside the image the advisories affect.",
      }),
      detailFixable: t({
        id: "security-advisories.detail-fixable",
        message: "Packages with a fix",
        comment:
          "Label in the row detail of a container image: how many affected packages have a newer release that fixes them.",
      }),
      detailStale: t({
        id: "security-advisories.detail-stale",
        message:
          "The advisory data changed since this image was checked; it is being checked again. These are the last results.",
        comment: "Note in the row detail of a container image.",
      }),
      detailEcosystem: t({
        id: "security-advisories.detail-ecosystem",
        message: "Ecosystem",
        comment: "Label in the row detail.",
      }),
      detailSeverity: t({
        id: "security-advisories.detail-severity",
        message: "Highest severity",
        comment: "Label in the row detail.",
      }),
      detailExploit: t({
        id: "security-advisories.detail-exploit",
        message: "Exploit likelihood",
        comment:
          "Heading in the row detail for how likely the version's most exploitable advisory is to be exploited. Also its label when there is no score.",
      }),
      detailCount: t({
        id: "security-advisories.detail-count",
        message: "Advisories",
        comment:
          "Label in the row detail: how many advisories the version has.",
      }),
      detailChecked: t({
        id: "security-advisories.detail-checked",
        message: "Last checked",
        comment: "Label in the row detail.",
      }),
      detailDecision: t({
        id: "security-advisories.detail-decision",
        message: "Decision",
        comment: "Label in the row detail.",
      }),
      advisoryTableLabel: (pkg: string) =>
        t({
          id: "security-advisories.advisory-table-label",
          message: `Advisories for ${{ pkg }}`,
          comment:
            "Accessible name of the table of advisories. The placeholder is a package name and version.",
        }),
      advColAffected: t({
        id: "security-advisories.adv-col-affected",
        message: "Affected versions",
        comment: "Column header: the versions an advisory applies to.",
      }),
      advToggleShow: (id: string) =>
        t({
          id: "security-advisories.adv-toggle-show",
          message: `Show details for ${{ id }}`,
          comment:
            "Accessible name of a button that opens an advisory's details. The placeholder is an advisory identifier.",
        }),
      advToggleHide: (id: string) =>
        t({
          id: "security-advisories.adv-toggle-hide",
          message: `Hide details for ${{ id }}`,
          comment:
            "Accessible name of a button that closes an advisory's details. The placeholder is an advisory identifier.",
        }),
      advFixedIn: (version: string) =>
        t({
          id: "security-advisories.adv-fixed-in",
          message: `Fixed in ${{ version }}`,
          comment:
            "The version that fixes an advisory. The placeholder is a version or a version range.",
        }),
      advNoRange: t({
        id: "security-advisories.adv-no-range",
        message: "Not provided",
        comment: "Shown when the advisory source gave no version range.",
      }),
      advNoFix: t({
        id: "security-advisories.adv-no-fix",
        message: "No fix released",
        comment:
          "Under a package inside a container image that an advisory affects: no newer release fixes it yet.",
      }),
      advNoTitle: t({
        id: "security-advisories.adv-no-title",
        message: "No title",
        comment: "Shown when an advisory has no title.",
      }),
      advRangeOr: (ranges: string[]) =>
        format.list(ranges, { type: "disjunction" }),
      advAffectedPackages: t({
        id: "security-advisories.adv-affected-packages",
        message: "Affected packages",
        comment:
          "Label above the packages inside a container image that an advisory affects.",
      }),
      advBySeverity: t({
        id: "security-advisories.adv-by-severity",
        message: "Advisories by severity",
        comment:
          "Accessible name of the control that shows only the advisories of one severity.",
      }),
      advAllSeverities: t({
        id: "security-advisories.adv-all-severities",
        message: "All",
        comment:
          "Option of the severity control that shows every advisory, whatever its severity.",
      }),
      showAdvisories: (count: number) =>
        t({
          id: "security-advisories.show-advisories",
          message: plural(count, {
            one: "Show the advisory",
            other: "Show # advisories",
          }),
          comment:
            "Button in the row detail that opens a side panel listing the version's advisories. The number is how many it has.",
        }),
      drawerDescription: (count: number) =>
        t({
          id: "security-advisories.drawer-description",
          message: plural(count, {
            one: "One known advisory.",
            other: "# known advisories, most severe first.",
          }),
          comment:
            "Under the title of the side panel listing a version's advisories. The number is how many it has.",
        }),
      drawerScope: (tenant: string) =>
        t({
          id: "security-advisories.drawer-scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip in the side panel of advisories naming the tenant whose cached version it shows. The placeholder is the tenant name.",
        }),
      drawerFallbackTitle: t({
        id: "security-advisories.drawer-fallback-title",
        message: "Advisories",
        comment:
          "Title of the side panel of advisories while its version is loading or not found.",
      }),
      drawerLoading: t({
        id: "security-advisories.drawer-loading",
        message: "Loading advisories",
        comment:
          "Accessible name of the loading placeholder in the side panel.",
      }),
      drawerMissing: t({
        id: "security-advisories.drawer-missing",
        message:
          "No advisories are on file for this version in this tenant. It may no longer be cached, or its advisories may have been withdrawn.",
        comment:
          "Shown in the side panel of advisories when the version it was opened for has no advisories, or this tenant no longer has it cached.",
      }),
      cvssHeading: t({
        id: "security-advisories.cvss-heading",
        message: "CVSS",
        comment:
          "Heading for the Common Vulnerability Scoring System details of an advisory. Keep the acronym.",
      }),
      cvssScoreLabel: t({
        id: "security-advisories.cvss-score-label",
        message: "Base score",
        comment: "Label beside a CVSS base score.",
      }),
      cvssScoreOutOf: (score: string) =>
        t({
          id: "security-advisories.cvss-score-out-of",
          message: `${{ score }} out of 10`,
          comment:
            "Accessible name of a CVSS score. The placeholder is a number such as 6.1.",
        }),
      cvssRating: {
        none: t({
          id: "security-advisories.cvss-rating-none",
          message: "None",
          comment: "Rating of a CVSS score of 0.",
        }),
        low: t({
          id: "security-advisories.cvss-rating-low",
          message: "Low",
          comment: "Rating of a CVSS score from 0.1 to 3.9.",
        }),
        medium: t({
          id: "security-advisories.cvss-rating-moderate",
          message: "Moderate",
          comment:
            "Rating of a CVSS score from 4.0 to 6.9. The CVSS standard calls it medium; Kurra says moderate.",
        }),
        high: t({
          id: "security-advisories.cvss-rating-high",
          message: "High",
          comment: "Rating of a CVSS score from 7.0 to 8.9.",
        }),
        critical: t({
          id: "security-advisories.cvss-rating-critical",
          message: "Critical",
          comment: "Rating of a CVSS score from 9.0 to 10.",
        }),
      } as Record<string, string>,
      cvssScoreFromSource: t({
        id: "security-advisories.cvss-score-from-source",
        message: "Score given by the advisory source",
        comment: "Says where a CVSS score came from.",
      }),
      cvssScoreCalculated: t({
        id: "security-advisories.cvss-score-calculated",
        message: "Calculated from the vector",
        comment:
          "Says a CVSS score was worked out from the vector string, not given by the advisory source.",
      }),
      cvssVersion: (v: string) =>
        t({
          id: "security-advisories.cvss-version",
          message: `CVSS ${{ v }}`,
          comment: "The CVSS version of a vector, for example CVSS 3.1.",
        }),
      cvssVector: t({
        id: "security-advisories.cvss-vector",
        message: "Vector",
        comment: "Label for the CVSS vector string.",
      }),
      copyVector: t({
        id: "security-advisories.copy-vector",
        message: "Copy CVSS vector",
        comment: "Accessible name of a button that copies the CVSS vector.",
      }),
      cvssMetrics: t({
        id: "security-advisories.cvss-metrics",
        message: "Metrics",
        comment: "Accessible name of the list of CVSS base metrics.",
      }),
      cvssMetricLabel: (key: CvssMetricKey) => cvssMetricLabels[key],
      cvssMetricValue: (key: CvssMetricKey, code: string) => {
        const value = METRIC_VALUES[key][code];
        return value === undefined ? undefined : cvssValues[value];
      },
      cvssNoBreakdown: (v: string | undefined) =>
        v
          ? t({
              id: "security-advisories.cvss-no-breakdown-version",
              message: `A breakdown is available only for CVSS 3.x vectors. This vector is CVSS ${{ v }}.`,
              comment:
                "The placeholder is a CVSS version such as 4.0. 3.x means 3.0 or 3.1.",
            })
          : t({
              id: "security-advisories.cvss-no-breakdown",
              message: "A breakdown is available only for CVSS 3.x vectors.",
              comment: "3.x means 3.0 or 3.1.",
            }),
      cvssNone: t({
        id: "security-advisories.cvss-none",
        message: "The advisory has no CVSS vector.",
        comment:
          "Shown when an advisory has neither a CVSS vector nor a severity.",
      }),
      cvssSeverityOnly: (level: string) =>
        t({
          id: "security-advisories.cvss-severity-only",
          message: `The advisory source gives severity ${{ level }} and no score.`,
          comment:
            "The placeholder is a severity such as High. Shown when an advisory has a severity but no CVSS data.",
        }),
      detailPublished: t({
        id: "security-advisories.detail-published",
        message: "Published",
        comment: "Label for the date an advisory was published.",
      }),
      detailModified: t({
        id: "security-advisories.detail-modified",
        message: "Updated",
        comment: "Label for the date an advisory was last updated.",
      }),
      detailCwes: t({
        id: "security-advisories.detail-cwes",
        message: "Weaknesses",
        comment:
          "Label for the CWE (Common Weakness Enumeration) ids of an advisory.",
      }),
      detailAffected: t({
        id: "security-advisories.detail-affected",
        message: "Affected versions",
        comment: "Label for the versions an advisory applies to.",
      }),
      detailFixed: t({
        id: "security-advisories.detail-fixed",
        message: "Fixed in",
        comment: "Label for the version that fixes an advisory.",
      }),
      advisoryTruncated: (shown: number) =>
        t({
          id: "security-advisories.advisory-truncated",
          message: plural(shown, {
            one: "Showing the most severe advisory. The package page lists all of them.",
            other:
              "Showing the # most severe advisories. The package page lists all of them.",
          }),
          comment:
            "Says the list is cut short. The number is how many advisories are shown, worst first.",
        }),
      detailMatched: t({
        id: "security-advisories.detail-matched",
        message: "Matched advisories",
        comment: "Label for the advisories that led to the automatic decision.",
      }),
      detailReasons: t({
        id: "security-advisories.detail-reasons",
        message: "Reasons",
        comment: "Label for why Kurra reached the decision.",
      }),
      /** Reasons or ids as one phrase, in the locale's own list style. */
      reasonList: (items: readonly string[]) =>
        format.list(items, { type: "conjunction" }),
      detailNoVerdict: t({
        id: "security-advisories.detail-no-decision",
        message: "No automatic decision is recorded for this version.",
        comment:
          "Shown in the row detail when Kurra has no automatic decision for the version.",
      }),
      detailVerdictLoading: t({
        id: "security-advisories.detail-reasons-loading",
        message: "Loading reasons",
        comment: "Shown while the reasons for a decision load.",
      }),
      detailVerdictError: t({
        id: "security-advisories.detail-reasons-error",
        message:
          "Couldn't load the reasons for this decision. Select Refresh to try again.",
        comment: "Refresh is the name of a button on the same page.",
      }),
      copyCoordinates: t({
        id: "security-advisories.copy-coordinates",
        message: "Copy package name and version",
        comment:
          "Accessible name of a button that copies a package name and version.",
      }),
      openPackage: t({
        id: "security-advisories.open-package",
        message: "Package page",
        comment: "Label above a link to the package's page.",
      }),
      openPackageLabel: (pkg: string) =>
        t({
          id: "security-advisories.open-package-label",
          message: `${{ pkg }}, package page`,
          comment:
            "Accessible name of a link. It starts with the visible text, a package name and version.",
        }),

      // Filters.
      filtersLabel: t({
        id: "security-advisories.filters-label",
        message: "Advisory filters",
        comment: "Accessible name of the filter bar.",
      }),
      filterEcosystem: t({
        id: "security-advisories.filter-ecosystem",
        message: "Ecosystem",
        comment: "Name of a filter, for example npm or PyPI.",
      }),
      filterSeverity: t({
        id: "security-advisories.filter-severity",
        message: "Severity from",
        comment:
          "Name of a filter that keeps advisories at or above a severity. A value such as High follows it, so it reads Severity from High.",
      }),
      filterDecision: t({
        id: "security-advisories.filter-decision",
        message: "Decision",
        comment: "Name of a filter: Allowed, Blocked, Not evaluated.",
      }),
      decisionOptions: {
        allow: t({
          id: "security-advisories.decision-allowed",
          message: "Allowed",
          comment: "Filter value: versions Kurra allows.",
        }),
        block: t({
          id: "security-advisories.decision-blocked",
          message: "Blocked",
          comment: "Filter value: versions Kurra blocks.",
        }),
        not_evaluated: t({
          id: "security-advisories.decision-not-evaluated",
          message: "Not evaluated",
          comment: "Filter value: versions that have no decision to show.",
        }),
      } as Record<string, string>,
      anySeverity: t({
        id: "security-advisories.any-severity",
        message: "Any",
        comment: "Filter value that applies no severity limit.",
      }),
      refreshAction: t({
        id: "security-advisories.refresh-action",
        message: "Refresh",
        comment: "Button that loads the list again.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "security-advisories.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "An applied filter, for example Ecosystem: npm. The first placeholder is the filter name.",
        }),

      // States.
      loadErrorTitle: t({
        id: "security-advisories.load-error-title",
        message: "Couldn't load security advisories.",
        comment: "Error shown in place of the table. A sentence on its own.",
      }),
      emptyTitle: t({
        id: "security-advisories.empty-title",
        message: "No cached versions with advisories",
        comment:
          "Title when no cached version has an advisory on file. Not a claim that any package is safe.",
      }),
      emptyDescription: t({
        id: "security-advisories.empty-description",
        message: "No version in this tenant's cache has an advisory on file.",
        comment:
          "Body when the list is empty. A tenant is a team or business unit with its own registries.",
      }),
      noMatchTitle: t({
        id: "security-advisories.no-match-title",
        message: "No cached version matches these filters",
        comment: "Title when filters leave no results.",
      }),
      matchingCount: (n: number) =>
        t({
          id: "security-advisories.matching-count",
          message: plural(n, {
            one: "# matching version",
            other: "# matching versions",
          }),
          comment: "How many cached package versions match the filters.",
        }),
      knownAdvisoriesCount: (n: number) =>
        t({
          id: "security-advisories.known-advisories-count",
          message: plural(n, {
            one: "across # known advisory",
            other: "across # known advisories",
          }),
          comment:
            "Follows the matching-versions count, so the line reads 3 matching versions across 521,058 known advisories. The number is every advisory in the OSV database kurra has downloaded, not only ones that affect this tenant.",
        }),
      resultAnnouncement: (count: number, more: boolean) =>
        more
          ? t({
              id: "security-advisories.result-announcement-more",
              message: plural(count, {
                one: "# version shown. More are available.",
                other: "# versions shown. More are available.",
              }),
              comment: "Announced to screen readers after the list loads.",
            })
          : t({
              id: "security-advisories.result-announcement",
              message: plural(count, {
                one: "# version shown.",
                other: "# versions shown.",
              }),
              comment: "Announced to screen readers after the list loads.",
            }),
      rangeLabel: t({
        id: "security-advisories.range-label",
        message: "Advisory list pages",
        comment: "Accessible name of the page navigation under the table.",
      }),
      decisionsLockedTitle: t({
        id: "security-advisories.decisions-locked-title",
        message: "Decisions aren't shown",
        comment: "Title of a notice about the Decision column.",
      }),
      decisionsLockedBody: t({
        id: "security-advisories.decisions-locked-body",
        message:
          "Automatic decisions by advisory aren't part of this plan, so versions here have no decision. The advisories are still listed.",
        comment:
          "Body of the notice. A plan is what an organization may use: Free, Team or Enterprise.",
      }),

      // Access.
      noPermissionTitle: t({
        id: "security-advisories.no-permission-title",
        message: "You don't have access to security advisories",
        comment: "Title shown when the person lacks the permission.",
      }),
      noPermissionDescription: t({
        id: "security-advisories.no-permission-description",
        message:
          "Viewing security advisories needs the governance:read permission in this tenant, which an administrator of this tenant can grant.",
        comment: "governance:read is a permission key and stays untranslated.",
      }),
    };
  }, [t, format]);
}

export type AdvisoriesMessages = ReturnType<typeof useAdvisoriesMessages>;
