import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import type { Labeled } from "../../lib/api-types";
import type { RegistryState } from "../../lib/types-registries";

// The route key is an identifier, not copy.
export const MIRRORS_ROUTE_KEY = "registry/mirrors";

// Copy for Registry > Mirrors.
export function useMirrorsMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "mirrors.page-title",
        message: "Mirrors",
        comment:
          "Heading of the Mirrors page. A mirror is a registry that fetches packages from an upstream.",
      }),
      documentTitle: t({
        id: "mirrors.document-title",
        message: "Mirrors | Kurra",
        comment:
          "Browser tab title of the Mirrors page. Keep the vertical bar.",
      }),
      // Gates.
      noPermissionTitle: t({
        id: "mirrors.no-permission-title",
        message: "You can't view mirrors",
        comment:
          "Heading shown when the person lacks the permission to read mirrors.",
      }),
      noPermissionDescription: t({
        id: "mirrors.no-permission-description",
        message:
          "Viewing mirrors requires the registries:read permission. Ask a tenant admin to give you a role that includes it.",
        comment:
          "Shown when the person lacks the permission to read mirrors. The permission key is shown as written.",
      }),
      needsAdmin: t({
        id: "mirrors.needs-admin",
        message: "Needs the registries:admin permission.",
        comment:
          "Shown next to an action the person can't use. The permission key is shown as written.",
      }),
      needsHardDelete: t({
        id: "mirrors.needs-hard-delete",
        message: "Needs the registries:hard_delete permission.",
        comment:
          "Shown next to the purge action when the person can't use it. The permission key is shown as written.",
      }),

      // Limit.
      mirrorChip: (used: number, max: number) =>
        t({
          id: "mirrors.mirror-chip",
          message: `${{ used: format.number(used) }} of ${plural(max, { one: "# mirror", other: "# mirrors" })}`,
          comment:
            "Header chip: mirrors in use out of the number this tenant can have. The first placeholder is the mirrors in use, the second the limit with the noun.",
        }),
      mirrorChipNote: t({
        id: "mirrors.mirror-chip-note",
        message:
          "The most mirrors this tenant can have, all ecosystems together, the default ones included.",
        comment:
          "Tooltip on the mirror count in the page header. A tenant is a team or business unit. Default mirrors are the ones Kurra creates for a new tenant.",
      }),
      atLimit: (max: number) =>
        t({
          id: "mirrors.at-limit",
          message: plural(max, {
            one: "This tenant can have # mirror, and that limit is reached. Remove one, or upgrade to an Enterprise license for more.",
            other:
              "This tenant can have # mirrors, and that limit is reached. Remove one, or upgrade to an Enterprise license for more.",
          }),
          comment:
            "Reason Add and Restore are not available because the tenant has as many mirrors as it may. The number is the limit. A tenant is a team or business unit.",
        }),

      // Actions.
      addAction: t({
        id: "mirrors.add-action",
        message: "Add mirror",
        comment: "Button that opens the dialog to add a mirror.",
      }),
      refreshAction: t({
        id: "mirrors.refresh-action",
        message: "Refresh",
        comment: "Button that reloads the list of mirrors. A verb.",
      }),

      // Toolbar and table.
      filtersLabel: t({
        id: "mirrors.filters-label",
        message: "Filter mirrors",
        comment:
          "Accessible name of the toolbar that narrows the list of mirrors. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "mirrors.search-label",
        message: "Search mirrors",
        comment:
          "Accessible name of the search field above the list of mirrors.",
      }),
      searchPlaceholder: t({
        id: "mirrors.search-placeholder",
        message: "Name, address or upstream",
        comment:
          "Placeholder of the search field. It lists what the search looks at.",
      }),
      filterEcosystem: t({
        id: "mirrors.filter-ecosystem",
        message: "Ecosystem",
        comment:
          "Name of the filter by package ecosystem, such as npm or PyPI.",
      }),
      filterState: t({
        id: "mirrors.filter-state",
        message: "Status",
        comment:
          "Name of the filter by lifecycle status: active, removed or purged.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "mirrors.chip",
          message: `${label}: ${value}`,
          comment:
            "An applied filter shown as a chip. The first placeholder is the filter name, the second the chosen value.",
        }),
      searchChip: (q: string) =>
        t({
          id: "mirrors.search-chip",
          message: `Search: ${q}`,
          comment:
            "The applied search shown as a chip. The placeholder is the text that was searched for.",
        }),
      tableLabel: t({
        id: "mirrors.table-label",
        message: "Mirrors",
        comment: "Accessible name of the table of mirrors.",
      }),
      resultsHeading: t({
        id: "mirrors.results-heading",
        message: "Mirrors",
        comment:
          "Heading for the list of mirrors, read by screen readers only.",
      }),
      rowLabel: (name: string, ecosystem: string) =>
        t({
          id: "mirrors.row-label",
          message: `${name}, ${ecosystem}`,
          comment:
            "Accessible name of a table row. Placeholders: the mirror name and its ecosystem.",
        }),
      colStatus: t({
        id: "mirrors.col-status",
        message: "Status",
        comment:
          "Column header: whether the mirror is active, removed or purged.",
      }),
      colName: t({
        id: "mirrors.col-name",
        message: "Name",
        comment: "Column header: the mirror's name.",
      }),
      colEcosystem: t({
        id: "mirrors.col-ecosystem",
        message: "Ecosystem",
        comment: "Column header: the package ecosystem, such as npm or PyPI.",
      }),
      colAddress: t({
        id: "mirrors.col-address",
        message: "Address",
        comment: "Column header: the address clients use to reach the mirror.",
      }),
      colUpstream: t({
        id: "mirrors.col-upstream",
        message: "Upstream",
        comment:
          "Column header: the external registry the mirror fetches from.",
      }),
      colCredential: t({
        id: "mirrors.col-credential",
        message: "Upstream credential",
        comment:
          "Column header: the stored secret the mirror uses to authenticate to its upstream.",
      }),
      colCreated: t({
        id: "mirrors.col-created",
        message: "Added",
        comment: "Column header: when the mirror was added. Past participle.",
      }),
      colActions: t({
        id: "mirrors.col-actions",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      defaultTag: t({
        id: "mirrors.default-tag",
        message: "Default",
        comment:
          "Badge on a mirror that Kurra created for the tenant as one of its defaults.",
      }),
      credentialNone: t({
        id: "mirrors.credential-none",
        message: "None",
        comment: "Shown when the mirror has no upstream credential.",
      }),
      credentialMissing: t({
        id: "mirrors.credential-missing",
        message: "Not found",
        comment:
          "Shown when the mirror refers to an upstream credential that no longer exists in the tenant.",
      }),
      credentialHidden: t({
        id: "mirrors.credential-hidden",
        message:
          "Showing the upstream credential needs the credentials:read permission.",
        comment:
          "Read by screen readers in place of the upstream credential name. The permission key is shown as written.",
      }),
      stateOptions: {
        active: t({
          id: "mirrors.state-active",
          message: "Active",
          comment: "Status of a mirror that is serving clients.",
        }),
        removed: t({
          id: "mirrors.state-removed",
          message: "Removed",
          comment:
            "Status of a mirror that was removed and can be restored until retention ends.",
        }),
        purged: t({
          id: "mirrors.state-purged",
          message: "Purged",
          comment: "Status of a mirror whose content was permanently deleted.",
        }),
      } satisfies Labeled<RegistryState, string>,
      resultAnnouncement: (n: number) =>
        t({
          id: "mirrors.result-announcement",
          message: plural(n, {
            0: "No mirrors match",
            one: "# mirror matches",
            other: "# mirrors match",
          }),
          comment:
            "Announced to screen readers after the list is filtered. The number is how many mirrors match.",
        }),

      // Empty and error states.
      emptyTitle: t({
        id: "mirrors.empty-title",
        message: "No mirrors yet",
        comment: "Heading of the empty state when the tenant has no mirrors.",
      }),
      emptyDescription: t({
        id: "mirrors.empty-description",
        message:
          "A mirror fetches each package from its upstream on the first request and serves its own copy after that. Add a mirror for each upstream you use.",
        comment: "Body of the empty state when the tenant has no mirrors.",
      }),
      noMatchTitle: t({
        id: "mirrors.no-match-title",
        message: "No mirrors match your filters",
        comment:
          "Heading of the empty state when filters or search hide every mirror.",
      }),
      loadError: (reason: string) =>
        t({
          id: "mirrors.load-error",
          message: `Couldn't load mirrors. ${reason}`,
          comment:
            "Error shown in place of the table. The placeholder is a sentence that says why and what to do.",
        }),
      partialError: (states: string[]) =>
        t({
          id: "mirrors.partial-error",
          message: `Couldn't load the ${{ states: format.list(states) }} mirrors.`,
          comment:
            "Warning when some statuses loaded and others didn't. The placeholder is a list of the statuses that failed, such as Removed and Purged.",
        }),
      retry: t({
        id: "mirrors.retry",
        message: "Try again",
        comment: "Button that repeats a failed load.",
      }),

      // Row and drawer.
      openDetails: t({
        id: "mirrors.open-details",
        message: "Open details",
        comment: "Row menu item that opens the mirror's details panel.",
      }),
      removeAction: t({
        id: "mirrors.remove-action",
        message: "Remove mirror",
        comment:
          "Menu item and button that remove a mirror. It can be restored until retention ends.",
      }),
      restoreAction: t({
        id: "mirrors.restore-action",
        message: "Restore mirror",
        comment: "Menu item that restores a removed mirror.",
      }),
      purgeAction: t({
        id: "mirrors.purge-action",
        message: "Purge content",
        comment:
          "Menu item and button that permanently delete a removed mirror's stored content.",
      }),
      purgeCacheAction: t({
        id: "mirrors.purge-cache-action",
        message: "Purge cache",
        comment:
          "Button in the details panel that deletes the packages an active mirror has cached. The mirror stays and refills from its upstream.",
      }),
      copyAddress: t({
        id: "mirrors.copy-address",
        message: "Copy address",
        comment:
          "Menu item and button that copy the address clients use to the clipboard.",
      }),
      copyUpstream: t({
        id: "mirrors.copy-upstream",
        message: "Copy upstream URL",
        comment: "Button that copies the upstream URL to the clipboard.",
      }),
      copyId: t({
        id: "mirrors.copy-id",
        message: "Copy mirror ID",
        comment: "Button that copies the mirror's identifier to the clipboard.",
      }),
      copiedAddress: t({
        id: "mirrors.copied-address",
        message: "Address copied",
        comment: "Notification after the address was copied.",
      }),
      copyFailed: t({
        id: "mirrors.copy-failed",
        message: "Couldn't copy the address. Select it and copy it yourself.",
        comment: "Notification when copying to the clipboard fails.",
      }),
      editAction: t({
        id: "mirrors.edit-action",
        message: "Edit mirror",
        comment: "Menu item and button that open the dialog to edit a mirror.",
      }),
      manageCredential: t({
        id: "mirrors.manage-credential",
        message: "Manage upstream credential",
        comment:
          "Link to the page where the mirror's upstream credential is managed.",
      }),
      drawerDescription: t({
        id: "mirrors.drawer-description",
        message: "Where this mirror fetches from and how clients reach it.",
        comment: "Description under the heading of the mirror details panel.",
      }),
      scope: (tenant: string) =>
        t({
          id: "mirrors.scope",
          message: `Tenant ${tenant}`,
          comment:
            "Chip in the details panel header that names the tenant. The placeholder is the tenant name.",
        }),
      notFoundTitle: t({
        id: "mirrors.not-found-title",
        message: "Couldn't find that mirror",
        comment:
          "Heading of the warning when the mirror in the address isn't in the list.",
      }),
      notFoundDescription: t({
        id: "mirrors.not-found-description",
        message:
          "It may belong to another tenant, or its status may be hidden by the filter. Choose a mirror from the list.",
        comment:
          "Body of the warning when the mirror in the address isn't in the list.",
      }),
      notFoundAction: t({
        id: "mirrors.not-found-action",
        message: "Back to mirrors",
        comment:
          "Button in the warning that closes the details panel and returns to the list.",
      }),
      factEcosystem: t({
        id: "mirrors.fact-ecosystem",
        message: "Ecosystem",
        comment: "Label in the details panel.",
      }),
      factAddress: t({
        id: "mirrors.fact-address",
        message: "Address",
        comment:
          "Label in the details panel: the address clients use to reach the mirror.",
      }),
      factUpstream: t({
        id: "mirrors.fact-upstream",
        message: "Upstream URL",
        comment:
          "Label in the details panel: where the mirror fetches packages from.",
      }),
      factCredential: t({
        id: "mirrors.fact-credential",
        message: "Upstream credential",
        comment:
          "Label in the details panel: the stored secret the mirror uses to authenticate to its upstream.",
      }),
      factRetention: t({
        id: "mirrors.fact-retention",
        message: "Retention",
        comment:
          "Label in the details panel: how long a removed mirror can be restored.",
      }),
      factSettings: t({
        id: "mirrors.fact-settings",
        message: "Settings",
        comment:
          "Label in the details panel for the mirror's ecosystem-specific settings.",
      }),
      factStatus: t({
        id: "mirrors.fact-status",
        message: "Status",
        comment: "Label in the details panel: active, removed or purged.",
      }),
      factAdded: t({
        id: "mirrors.fact-added",
        message: "Added",
        comment:
          "Label in the details panel: when the mirror was added. Past participle.",
      }),
      factUpdated: t({
        id: "mirrors.fact-updated",
        message: "Updated",
        comment:
          "Label in the details panel: when the mirror last changed. Past participle.",
      }),
      factRemoved: t({
        id: "mirrors.fact-removed",
        message: "Removed",
        comment:
          "Label in the details panel: when the mirror was removed. Past participle.",
      }),
      factPurged: t({
        id: "mirrors.fact-purged",
        message: "Purged",
        comment:
          "Label in the details panel: when the mirror's content was deleted for good. Past participle.",
      }),
      factSlug: t({
        id: "mirrors.fact-slug",
        message: "Slug",
        comment:
          "Label in the details panel: the short name in the mirror's address.",
      }),
      factId: t({
        id: "mirrors.fact-id",
        message: "ID",
        comment: "Label in the details panel for the mirror's identifier.",
      }),
      slugNote: t({
        id: "mirrors.slug-note",
        message: "You can't change it, and Kurra never reuses it.",
        comment: "Note next to the slug in the details panel.",
      }),
      credentialNoneDetail: t({
        id: "mirrors.credential-none-detail",
        message:
          "No upstream credential is set, so Kurra fetches from the upstream anonymously. An upstream that requires authentication refuses the request.",
        comment: "Explains a mirror that has no upstream credential.",
      }),
      credentialRecommendedDetail: t({
        id: "mirrors.credential-recommended-detail",
        message:
          "A credential is recommended. Without one, pulls share the upstream's anonymous rate limit with everyone on your network. Edit the mirror to add one.",
        comment:
          "Explains a Docker Hub mirror that has no upstream credential, which the server recommends adding. The limit is Docker Hub's cap on anonymous pulls.",
      }),
      credentialGoneDetail: t({
        id: "mirrors.credential-gone-detail",
        message:
          "This mirror refers to an upstream credential that no longer exists in this tenant.",
        comment: "Explains an upstream credential that can't be found.",
      }),
      retentionValue: (days: number) =>
        t({
          id: "mirrors.retention-value",
          message: plural(days, {
            one: "Restorable for # day after removal",
            other: "Restorable for # days after removal",
          }),
          comment:
            "Value of the retention row in the details panel. The number is the retention period in days.",
        }),
      factRateLimit: t({
        id: "mirrors.fact-rate-limit",
        message: "Upstream rate limit",
        comment:
          "Label in the details panel: the most requests a second Kurra sends to the upstream with the mirror's upstream credential.",
      }),
      rateLimitValue: (rate: number, burst: number, credential: string) =>
        t({
          id: "mirrors.rate-limit-value",
          message: `${{ rate: format.number(rate) }} requests per second, up to ${{ burst: format.number(burst) }} at once, set on the credential ${credential} and shared by every mirror using it`,
          comment:
            "Value of the upstream rate limit row in the details panel. The first number is the rate, the second how many requests may go at once, the last placeholder the upstream credential's name.",
        }),
      rateLimitNone: (credential: string) =>
        t({
          id: "mirrors.rate-limit-none",
          message: `None set on the credential ${credential}. The deployment's upstream limits apply.`,
          comment:
            "Value of the upstream rate limit row when the mirror's upstream credential has no rate limit. The placeholder is the credential's name. The deployment's limits are the ones the operator who runs Kurra sets.",
        }),
      defaultNote: t({
        id: "mirrors.default-note",
        message:
          "Kurra created this default mirror for the tenant. You can edit or remove it like any other mirror. If you remove it, Kurra won't add it back.",
        comment: "Note shown in the details panel of a default mirror.",
      }),
      connectNote: t({
        id: "mirrors.connect-note",
        message:
          "Replace each placeholder with your own value. Create a token under Account, then Personal tokens, or on a service principal.",
        comment:
          "Note under the client snippets. Account and Personal tokens are the names of a navigation item and a section of the Account page.",
      }),
      warningsTitle: t({
        id: "mirrors.warnings-title",
        message: "Needs attention",
        comment:
          "Heading of the warning that lists conditions of the mirror an admin should know about.",
      }),
      settingValue: (key: string, value: string) =>
        t({
          id: "mirrors.setting-value",
          message: `${key}: ${value}`,
          comment:
            "One setting of the mirror in the details panel. The first placeholder is the setting key, shown as the API names it, the second its value.",
        }),

      // Removed state.
      removedBanner: (days: number) =>
        t({
          id: "mirrors.removed-banner",
          message: plural(days, {
            one: "This mirror is removed and no longer serves clients. You can restore it for # more day.",
            other:
              "This mirror is removed and no longer serves clients. You can restore it for # more days.",
          }),
          comment:
            "Banner in the details panel of a removed mirror. The number is the days left to restore it.",
        }),
      removedExpiredBanner: t({
        id: "mirrors.removed-expired-banner",
        message:
          "This mirror is removed and its retention has ended. You can't restore it, and Kurra will purge its content.",
        comment:
          "Banner in the details panel of a removed mirror whose retention period is over.",
      }),
      purgedBanner: t({
        id: "mirrors.purged-banner",
        message:
          "This mirror was purged. Its content is deleted and you can't restore it. Its slug stays taken.",
        comment:
          "Banner in the details panel of a purged mirror. A slug is the short name in a mirror's address.",
      }),
      restoreLabel: t({
        id: "mirrors.restore-label",
        message: "Restore mirror",
        comment:
          "Button in the banner and the footer that restores a removed mirror.",
      }),
    }),
    [t, format],
  );
}

export type MirrorsMessages = ReturnType<typeof useMirrorsMessages>;
