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
          "A mirror fetches packages from an upstream the first time something asks for them, and keeps a copy. Add a mirror for each upstream you use.",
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
          "A credential is recommended. Without one, pulls count against the anonymous limit that every anonymous caller from the same address shares. Edit the mirror to add one.",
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
      defaultNote: t({
        id: "mirrors.default-note",
        message:
          "Kurra created this default mirror for the tenant. You can edit or remove it like any other mirror, and Kurra doesn't create a removed default again.",
        comment: "Note shown in the details panel of a default mirror.",
      }),
      connectTitle: t({
        id: "mirrors.connect-title",
        message: "Connect a client",
        comment:
          "Heading of the section with snippets that set up a package client to use the mirror.",
      }),
      connectLabel: t({
        id: "mirrors.connect-label",
        message: "Client configuration",
        comment: "Accessible name of the tabs that hold the client snippets.",
      }),
      connectNote: t({
        id: "mirrors.connect-note",
        message:
          "Replace each placeholder with your own value. Create a token under Access, then Tokens.",
        comment:
          "Note under the client snippets. Access and Tokens are the names of navigation items.",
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

      // Client IP ranges (Enterprise plan).
      allowTitle: t({
        id: "mirrors.allow-title",
        message: "Client IP ranges",
        comment:
          "Heading of the section that limits which client IP addresses can use the mirror.",
      }),
      allowIntro: t({
        id: "mirrors.allow-intro",
        message:
          "Limit which client IP addresses can use this mirror. With no ranges, any address can. After you add a range, Kurra refuses requests from addresses outside the listed ranges.",
        comment: "Introduction to the client IP ranges section.",
      }),
      allowLockedNote: t({
        id: "mirrors.allow-locked-note",
        message:
          "Enforcing client IP ranges requires the Enterprise plan. Ranges you add are saved, but Kurra doesn't enforce them.",
        comment:
          "Warning shown when the organization's plan doesn't enforce client IP ranges.",
      }),
      allowUnavailable: t({
        id: "mirrors.allow-unavailable",
        message: "Client IP ranges aren't available on this Kurra deployment.",
        comment:
          "Shown when the server has no routes for client IP ranges, because the deployment doesn't include the feature.",
      }),
      allowLoadError: (reason: string) =>
        t({
          id: "mirrors.allow-load-error",
          message: `Couldn't load the client IP ranges. ${reason}`,
          comment:
            "Error in the client IP ranges section. The placeholder is a sentence that says why and what to do.",
        }),
      allowLoading: t({
        id: "mirrors.allow-loading",
        message: "Loading client IP ranges",
        comment: "Shown while the client IP ranges load.",
      }),
      allowEmpty: t({
        id: "mirrors.allow-empty",
        message: "No ranges yet. Any IP address can use this mirror.",
        comment: "Empty state of the client IP ranges list.",
      }),
      allowListLabel: t({
        id: "mirrors.allow-list-label",
        message: "Client IP ranges",
        comment: "Accessible name of the list of client IP ranges.",
      }),
      allowAddLabel: t({
        id: "mirrors.allow-add-label",
        message: "Add client IP range",
        comment: "Accessible name of the form that adds a client IP range.",
      }),
      allowCidrLabel: t({
        id: "mirrors.allow-cidr-label",
        message: "CIDR range",
        comment:
          "Label of the field for an IP range written in CIDR notation, such as 10.0.0.0/8. CIDR is a networking term and stays as written.",
      }),
      allowCidrHelp: t({
        id: "mirrors.allow-cidr-help",
        message: "For example 10.0.0.0/8 or 2001:db8::/32.",
        comment:
          "Helper text of the CIDR range field. The examples are IPv4 and IPv6 ranges.",
      }),
      allowCidrInvalid: t({
        id: "mirrors.allow-cidr-invalid",
        message: "Enter a range in CIDR notation, for example 10.0.0.0/8.",
        comment: "Validation error for the CIDR range field.",
      }),
      allowAdd: t({
        id: "mirrors.allow-add",
        message: "Add range",
        comment: "Button that adds a client IP range.",
      }),
      allowAdded: (cidr: string) =>
        t({
          id: "mirrors.allow-added",
          message: `Added ${cidr}`,
          comment:
            "Notification after a client IP range is added. The placeholder is the range.",
        }),
      allowAddFailed: (reason: string) =>
        t({
          id: "mirrors.allow-add-failed",
          message: `Couldn't add the range. ${reason}`,
          comment:
            "Error when adding a client IP range fails. The placeholder is a sentence that says why.",
        }),
      allowRemove: (cidr: string) =>
        t({
          id: "mirrors.allow-remove",
          message: `Remove ${cidr}`,
          comment:
            "Accessible name of the button that removes a client IP range. The placeholder is the range.",
        }),
      allowRemoved: (cidr: string) =>
        t({
          id: "mirrors.allow-removed",
          message: `Removed ${cidr}`,
          comment:
            "Notification after a client IP range is removed. The placeholder is the range.",
        }),
      allowRemoveFailed: (cidr: string, reason: string) =>
        t({
          id: "mirrors.allow-remove-failed",
          message: `Couldn't remove ${cidr}. ${reason}`,
          comment:
            "Error when removing a client IP range fails. The first placeholder is the range, the second a sentence that says why.",
        }),
      allowLastWarning: t({
        id: "mirrors.allow-last-warning",
        message:
          "This is the last range. If you remove it, any address can use the mirror again.",
        comment: "Warning shown when the list has exactly one client IP range.",
      }),
      allowFirstWarning: t({
        id: "mirrors.allow-first-warning",
        message:
          "After you add the first range, only addresses in it can use the mirror. You could lock out your own address.",
        comment:
          "Helper text of the CIDR range field while the client IP range list is empty.",
      }),
    }),
    [t, format],
  );
}

export type MirrorsMessages = ReturnType<typeof useMirrorsMessages>;
