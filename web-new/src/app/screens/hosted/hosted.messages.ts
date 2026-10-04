import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

/** Copy for Registry > Hosted, in the active locale. No literal text lives in the components. */
export function useHostedMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const retentionDays = (n: number) =>
      t({
        id: "hosted.retention-days",
        message: plural(n, { one: "# day", other: "# days" }),
        comment:
          "Number of days a removed hosted registry can be restored. Used in a table cell.",
      });

    /** One hint per ecosystem, shown under the field for a reserved name. */
    const reservePatternHelp = (ecosystem: string): string => {
      switch (ecosystem) {
        case "npm":
          return t({
            id: "hosted.reserve-pattern-help-npm",
            message:
              "An npm scope such as @acme, or a package name or glob pattern.",
            comment:
              "Hint under the reserved name field of an npm hosted registry. A glob pattern uses * as a wildcard.",
          });
        case "maven":
          return t({
            id: "hosted.reserve-pattern-help-maven",
            message: "A group ID prefix such as com.acme.",
            comment:
              "Hint under the reserved name field of a Maven hosted registry.",
          });
        case "nuget":
          return t({
            id: "hosted.reserve-pattern-help-nuget",
            message: "A package ID prefix such as Acme.",
            comment:
              "Hint under the reserved name field of a NuGet hosted registry.",
          });
        case "composer":
          return t({
            id: "hosted.reserve-pattern-help-composer",
            message: "A vendor name such as acme.",
            comment:
              "Hint under the reserved name field of a Composer hosted registry. A vendor is the part before the slash in a package name.",
          });
        case "terraform":
          return t({
            id: "hosted.reserve-pattern-help-terraform",
            message: "A namespace such as acme.",
            comment:
              "Hint under the reserved name field of a Terraform hosted registry.",
          });
        case "go":
          return t({
            id: "hosted.reserve-pattern-help-go",
            message: "A module path prefix such as example.com/acme.",
            comment:
              "Hint under the reserved name field of a Go hosted registry.",
          });
        case "docker":
          return t({
            id: "hosted.reserve-pattern-help-docker",
            message: "A repository name prefix such as team/.",
            comment:
              "Hint under the reserved name field of a Docker hosted registry.",
          });
        case "helm":
          return t({
            id: "hosted.reserve-pattern-help-helm",
            message: "A chart name prefix such as acme-.",
            comment:
              "Hint under the reserved name field of a Helm hosted registry.",
          });
        default:
          return t({
            id: "hosted.reserve-pattern-help-default",
            message: "A package name, or a glob pattern such as acme-*.",
            comment:
              "Hint under the reserved name field of a hosted registry. A glob pattern uses * as a wildcard.",
          });
      }
    };

    return {
      pageTitle: t({
        id: "hosted.page-title",
        message: "Hosted",
        comment:
          "Heading of the page that lists hosted registries, which are registries kurra owns and teams publish to.",
      }),
      documentTitle: t({
        id: "hosted.document-title",
        message: "Hosted | kurra",
        comment:
          "Browser tab title of the hosted registries page. kurra is the product name.",
      }),
      routeKey: "registry/hosted",
      description: (tenant: string) =>
        t({
          id: "hosted.description",
          message: `Hosted registries are registries kurra owns. Teams in ${{ tenant }} publish packages to them, and kurra stores and serves the packages.`,
          comment:
            "Page description. The placeholder is a tenant name. A tenant is a team or business unit with its own registries.",
        }),

      // Permission and plan gates.
      noPermissionTitle: t({
        id: "hosted.no-permission-title",
        message: "You can’t view hosted registries",
        comment: "Title shown when the person lacks the permission to read.",
      }),
      noPermissionDescription: t({
        id: "hosted.no-permission-description",
        message:
          "Viewing hosted registries in this tenant needs the upstreams:read permission.",
        comment:
          "upstreams:read is a permission key and stays in English. A tenant is a team or business unit.",
      }),
      noPermissionAction: t({
        id: "hosted.no-permission-action",
        message: "Request access",
        comment:
          "Button that cannot be used. The reason next to it says who to ask.",
      }),
      noPermissionReason: t({
        id: "hosted.no-permission-reason",
        message:
          "Ask an administrator of this tenant for a role that includes upstreams:read.",
        comment:
          "Reason a button is unavailable. upstreams:read is a permission key and stays in English.",
      }),
      needsAdmin: t({
        id: "hosted.needs-admin",
        message: "Requires the registries:admin permission.",
        comment:
          "Reason a control is unavailable. registries:admin is a permission key and stays in English.",
      }),
      needsHardDelete: t({
        id: "hosted.needs-hard-delete",
        message: "Requires the registries:hard_delete permission.",
        comment:
          "Reason a control is unavailable. registries:hard_delete is a permission key and stays in English.",
      }),
      licenseTitle: t({
        id: "hosted.license-title",
        message: "Hosted registries require the Enterprise plan",
        comment:
          "Title of a notice about the plan. Enterprise is the name of a plan.",
      }),
      licenseDescription: t({
        id: "hosted.license-description",
        message:
          "Your plan doesn’t include the hosted registry feature. You can still view hosted registries, remove, restore, and purge them, and release their names. Creating a hosted registry, publishing to one, changing strict mode, and adding reserved names require the Enterprise plan.",
        comment:
          "Notice shown when the plan lacks hosted registries. Strict mode is a setting that accepts only reserved package names. Enterprise is the name of a plan.",
      }),
      licenseReason: t({
        id: "hosted.license-reason",
        message:
          "Requires the Enterprise plan. Ask an organization owner about your plan.",
        comment:
          "Reason a button is unavailable. An organization owner is a person who manages the paying organization.",
      }),
      reserveLicenseNote: t({
        id: "hosted.reserve-license-note",
        message: "Adding a reserved name requires the Enterprise plan.",
        comment:
          "Reason a button is unavailable. Enterprise is the name of a plan.",
      }),

      // Actions.
      addAction: t({
        id: "hosted.add-action",
        message: "Create hosted registry",
        comment:
          "Button and menu action that starts creating a hosted registry.",
      }),
      refreshAction: t({
        id: "hosted.refresh-action",
        message: "Refresh",
        comment: "Button that loads the list again. A verb.",
      }),
      retry: t({
        id: "hosted.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),

      // Tabs.
      tabsLabel: t({
        id: "hosted.tabs-label",
        message: "Hosted registries",
        comment: "Accessible name of the tabs on the hosted registries page.",
      }),
      tabRegistries: t({
        id: "hosted.tab-registries",
        message: "Registries",
        comment: "Tab that lists hosted registries.",
      }),
      tabNames: t({
        id: "hosted.tab-names",
        message: "Previously published names",
        comment:
          "Tab that lists package names that were ever published to a hosted registry. Mirrors refuse these names.",
      }),

      // Toolbar and table.
      filtersLabel: t({
        id: "hosted.filters-label",
        message: "Filter hosted registries",
        comment:
          "Accessible name of the toolbar that narrows the list. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "hosted.search-label",
        message: "Search hosted registries",
        comment: "Accessible name of the search box. Search is a verb here.",
      }),
      searchPlaceholder: t({
        id: "hosted.search-placeholder",
        message: "Search by name, slug, or address",
        comment:
          "Placeholder in the search box. A slug is the short name in a registry’s address.",
      }),
      filterEcosystem: t({
        id: "hosted.filter-ecosystem",
        message: "Ecosystem",
        comment:
          "Label of the filter by package ecosystem, such as npm or PyPI. Also used in a filter chip.",
      }),
      filterState: t({
        id: "hosted.filter-state",
        message: "Status",
        comment:
          "Label of the filter by registry status: active, removed or purged. Also used in a filter chip.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "hosted.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "Applied filter chip. The first placeholder is the filter name, the second is the chosen value, for example Ecosystem: npm.",
        }),
      searchChip: (q: string) =>
        t({
          id: "hosted.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what the person typed.",
        }),
      tableLabel: t({
        id: "hosted.table-label",
        message: "Hosted registries",
        comment: "Accessible name of the table of hosted registries.",
      }),
      resultsHeading: t({
        id: "hosted.results-heading",
        message: "Hosted registries",
        comment: "Heading read by screen readers before the table.",
      }),
      rowLabel: (name: string, ecosystem: string) =>
        t({
          id: "hosted.row-label",
          message: `${{ name }}, ${{ ecosystem }}`,
          comment:
            "Accessible name of a table row. The first placeholder is a registry name, the second is its ecosystem.",
        }),
      colStatus: t({
        id: "hosted.col-status",
        message: "Status",
        comment:
          "Column header: whether the registry is active, removed or purged.",
      }),
      colName: t({
        id: "hosted.col-name",
        message: "Name",
        comment: "Column header: the registry’s display name.",
      }),
      colEcosystem: t({
        id: "hosted.col-ecosystem",
        message: "Ecosystem",
        comment: "Column header: the package ecosystem, such as npm or PyPI.",
      }),
      colAddress: t({
        id: "hosted.col-address",
        message: "Address",
        comment:
          "Column header: where clients publish to and install from. It is a path under kurra’s address or the registry’s own hostname.",
      }),
      colStrict: t({
        id: "hosted.col-strict",
        message: "Strict mode",
        comment:
          "Column header. Strict mode is a setting: when on, the registry accepts only package names reserved in it.",
      }),
      colRetention: t({
        id: "hosted.col-retention",
        message: "Retention",
        comment:
          "Column header: how long a removed registry is kept before it is purged.",
      }),
      colCreated: t({
        id: "hosted.col-created",
        message: "Created",
        comment: "Column header: the date the registry was created.",
      }),
      colActions: t({
        id: "hosted.col-actions",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      strictOn: t({
        id: "hosted.strict-on",
        message: "On",
        comment: "Value of the strict mode setting when it is turned on.",
      }),
      strictOff: t({
        id: "hosted.strict-off",
        message: "Off",
        comment: "Value of the strict mode setting when it is turned off.",
      }),
      retentionCell: retentionDays,
      stateOptions: {
        active: t({
          id: "hosted.state-active",
          message: "Active",
          comment: "Registry status: in service.",
        }),
        removed: t({
          id: "hosted.state-removed",
          message: "Removed",
          comment:
            "Registry status: taken out of service and kept until retention ends. It can be restored.",
        }),
        purged: t({
          id: "hosted.state-purged",
          message: "Purged",
          comment:
            "Registry status: its stored content was permanently deleted.",
        }),
      },
      resultAnnouncement: (n: number) =>
        n === 0
          ? t({
              id: "hosted.result-announcement-none",
              message: "No hosted registries match",
              comment:
                "Announced to screen readers after filtering finds nothing.",
            })
          : t({
              id: "hosted.result-announcement",
              message: plural(n, {
                one: "# hosted registry shown",
                other: "# hosted registries shown",
              }),
              comment:
                "Announced to screen readers after the list changes. The number is how many rows are shown.",
            }),
      nameResultAnnouncement: (n: number) =>
        n === 0
          ? t({
              id: "hosted.name-result-announcement-none",
              message: "No names match",
              comment:
                "Announced to screen readers after filtering finds no previously published names.",
            })
          : t({
              id: "hosted.name-result-announcement",
              message: plural(n, {
                one: "# name shown",
                other: "# names shown",
              }),
              comment:
                "Announced to screen readers after the list of previously published names changes.",
            }),

      // Storage.
      storageDescription: (bucket: string) =>
        t({
          id: "hosted.storage-description",
          message: `kurra stores published packages in the storage bucket ${{ bucket }}, each registry under its own prefix.`,
          comment:
            "The placeholder is the name of an object storage bucket. A prefix is the start of the storage path.",
        }),
      storageNoBucketTitle: t({
        id: "hosted.storage-no-bucket-title",
        message: "No storage bucket of its own",
        comment:
          "Title of a warning: this tenant has not configured its own object storage bucket.",
      }),
      storageNoBucketDescription: t({
        id: "hosted.storage-no-bucket-description",
        message:
          "This tenant has no storage bucket of its own. Published packages go to the default bucket when the deployment has one.",
        comment:
          "The default bucket is the shared bucket a self-hosted install uses when a tenant has none of its own.",
      }),
      storageLink: t({
        id: "hosted.storage-link",
        message: "Configure tenant bucket",
        comment:
          "Link to the page where the tenant’s storage bucket is set up.",
      }),
      storageUnknown: t({
        id: "hosted.storage-unknown",
        message:
          "kurra stores published packages in the storage bucket, each registry under its own prefix.",
        comment:
          "Shown when the bucket name is not known. A prefix is the start of the storage path.",
      }),

      // Empty and error states.
      emptyTitle: t({
        id: "hosted.empty-title",
        message: "No hosted registries yet",
        comment: "Title of the empty state before any hosted registry exists.",
      }),
      emptyDescription: t({
        id: "hosted.empty-description",
        message:
          "A hosted registry is a registry kurra owns, not a cache of an upstream. Your teams publish packages to it with the ecosystem’s own client, and kurra stores and serves them. Choose an ecosystem and a slug to create one.",
        comment:
          "Explains hosted registries on first use. An upstream is the external registry a mirror fetches from. A slug is the short name in a registry’s address.",
      }),
      emptyLockedDescription: t({
        id: "hosted.empty-locked-description",
        message:
          "A hosted registry is a registry kurra owns, not a cache of an upstream. Creating one requires the Enterprise plan. Ask an organization owner about your plan.",
        comment:
          "Empty state when the plan lacks hosted registries. Enterprise is the name of a plan.",
      }),
      noMatchTitle: t({
        id: "hosted.no-match-title",
        message: "No hosted registries match these filters",
        comment: "Title shown when filters or search hide every row.",
      }),
      loadError: (reason: string) =>
        t({
          id: "hosted.load-error",
          message: `Couldn’t load hosted registries. ${{ reason }}`,
          comment:
            "Error shown in place of the table. The placeholder is a full sentence that says why and what to do.",
        }),
      partialError: (states: string[]) =>
        t({
          id: "hosted.partial-error",
          message: `Couldn’t load hosted registries in these statuses: ${{ states: format.list(states) }}.`,
          comment:
            "Warning when only some statuses failed to load. The placeholder is a list such as Removed, Purged.",
        }),

      // Row and drawer.
      openDetails: t({
        id: "hosted.open-details",
        message: "Open details",
        comment: "Row menu item that opens the details panel of a registry.",
      }),
      copyAddress: t({
        id: "hosted.copy-address",
        message: "Copy address",
        comment: "Menu item and button that copies the registry address.",
      }),
      copyAddressNoun: (name: string) =>
        t({
          id: "hosted.copy-address-noun",
          message: `address of ${{ name }}`,
          comment:
            "Lowercase noun phrase. The copy button turns it into Copy address of the registry. The placeholder is a registry name.",
        }),
      copiedAddress: t({
        id: "hosted.copied-address",
        message: "Address copied",
        comment: "Notification after the registry address was copied.",
      }),
      copyFailed: t({
        id: "hosted.copy-failed",
        message: "Couldn’t copy the address. Select it and copy it manually.",
        comment: "Notification when the clipboard is not available.",
      }),
      editAction: t({
        id: "hosted.edit-action",
        message: "Edit hosted registry",
        comment: "Button and menu item that opens the edit form.",
      }),
      removeAction: t({
        id: "hosted.remove-action",
        message: "Remove hosted registry",
        comment:
          "Button and menu item. Removing takes the registry out of service. It is kept until retention ends and can be restored.",
      }),
      restoreAction: t({
        id: "hosted.restore-action",
        message: "Restore hosted registry",
        comment: "Menu item that brings a removed registry back as it was.",
      }),
      purgeAction: t({
        id: "hosted.purge-action",
        message: "Purge content",
        comment:
          "Button and menu item that permanently deletes the stored content of a removed registry.",
      }),
      scope: (tenant: string) =>
        t({
          id: "hosted.scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip that names the tenant a panel belongs to. The placeholder is a tenant name.",
        }),
      drawerDescription: t({
        id: "hosted.drawer-description",
        message:
          "Where clients publish and install, which names it accepts, and where kurra stores its content.",
        comment: "Description in the details panel of a hosted registry.",
      }),
      notFoundTitle: t({
        id: "hosted.not-found-title",
        message: "Couldn’t find that hosted registry",
        comment: "Title of a warning when a link points to a missing registry.",
      }),
      notFoundDescription: t({
        id: "hosted.not-found-description",
        message:
          "Removed and purged registries are hidden unless you change the Status filter. The registry might also not exist in this tenant.",
        comment:
          "Status is the name of a filter on the page. A tenant is a team or business unit.",
      }),
      notFoundAction: t({
        id: "hosted.not-found-action",
        message: "Back to hosted registries",
        comment: "Button that closes the warning and shows the list.",
      }),
      factStatus: t({
        id: "hosted.fact-status",
        message: "Status",
        comment: "Label in the details panel: active, removed or purged.",
      }),
      factEcosystem: t({
        id: "hosted.fact-ecosystem",
        message: "Ecosystem",
        comment: "Label in the details panel: the package ecosystem.",
      }),
      factAddress: t({
        id: "hosted.fact-address",
        message: "Address",
        comment:
          "Label in the details panel: where clients publish to and install from.",
      }),
      factStrict: t({
        id: "hosted.fact-strict",
        message: "Strict mode",
        comment: "Label in the details panel for the strict mode setting.",
      }),
      factRetention: t({
        id: "hosted.fact-retention",
        message: "Retention",
        comment: "Label in the details panel for the retention period.",
      }),
      factStorage: t({
        id: "hosted.fact-storage",
        message: "Storage prefix",
        comment:
          "Label in the details panel for the path inside the storage bucket where the registry’s content is kept.",
      }),
      factSlug: t({
        id: "hosted.fact-slug",
        message: "Slug",
        comment:
          "Label in the details panel. A slug is the short name in a registry’s address.",
      }),
      factSettings: t({
        id: "hosted.fact-settings",
        message: "Settings",
        comment:
          "Label in the details panel for the settings specific to the ecosystem.",
      }),
      factCreated: t({
        id: "hosted.fact-created",
        message: "Created",
        comment: "Label in the details panel for the creation time.",
      }),
      factUpdated: t({
        id: "hosted.fact-updated",
        message: "Updated",
        comment: "Label in the details panel for the last update time.",
      }),
      factRemoved: t({
        id: "hosted.fact-removed",
        message: "Removed",
        comment:
          "Label in the details panel for the time the registry was removed.",
      }),
      restorableUntil: t({
        id: "hosted.restorable-until",
        message: "Restorable until",
        comment:
          "Shown directly before a date. The registry can be restored until then.",
      }),
      factId: t({
        id: "hosted.fact-id",
        message: "ID",
        comment: "Label in the details panel for the registry’s identifier.",
      }),
      copyId: t({
        id: "hosted.copy-id",
        message: "Copy ID",
        comment: "Button that copies the registry identifier.",
      }),
      slugNote: t({
        id: "hosted.slug-note",
        message: "Permanent, never reused",
        comment:
          "Note next to a slug: it can’t be changed, and no registry can take it again, even after removal.",
      }),
      strictOnDetail: t({
        id: "hosted.strict-on-detail",
        message:
          "Only names that are reserved in this registry can be published. kurra refuses all others.",
        comment: "Explains the strict mode setting when it is turned on.",
      }),
      strictOffDetail: t({
        id: "hosted.strict-off-detail",
        message:
          "Any name can be published, unless a mirror in this tenant already serves it.",
        comment:
          "Explains the strict mode setting when it is turned off. A mirror is a registry that caches packages from an upstream.",
      }),
      retentionValue: (days: number) =>
        t({
          id: "hosted.retention-value",
          message: plural(days, {
            one: "Restorable for # day after removal",
            other: "Restorable for # days after removal",
          }),
          comment:
            "Retention period of a registry. The number is a count of days.",
        }),
      storagePrefix: (bucket: string | undefined, id: string) =>
        bucket ? `${bucket}/${id}/` : `${id}/`,
      settingValue: (key: string, value: string) => `${key}: ${value}`,
      removedBanner: (days: number) =>
        t({
          id: "hosted.removed-banner",
          message: plural(days, {
            one: "kurra no longer serves this registry. You can restore it for # more day.",
            other:
              "kurra no longer serves this registry. You can restore it for # more days.",
          }),
          comment:
            "Warning in the details panel of a removed registry. The number is the days left before retention ends.",
        }),
      removedExpiredBanner: t({
        id: "hosted.removed-expired-banner",
        message:
          "This registry is removed and its retention period has ended. It can’t be restored, and its content is due to be purged.",
        comment:
          "Warning in the details panel of a removed registry whose retention has ended.",
      }),
      purgedBanner: t({
        id: "hosted.purged-banner",
        message:
          "This registry was purged. Its content is deleted and it can’t be restored. Its slug stays taken, and mirrors still refuse the names that were published to it.",
        comment:
          "Notice in the details panel of a purged registry. A slug is the short name in a registry’s address. A mirror is a registry that caches packages from an upstream.",
      }),
      restoreLabel: t({
        id: "hosted.restore-label",
        message: "Restore registry",
        comment: "Button that brings a removed registry back as it was.",
      }),
      warningsTitle: t({
        id: "hosted.warnings-title",
        message: "Needs attention",
        comment:
          "Title of a list of warnings the server reported for a registry.",
      }),

      // Connect.
      connectTitle: t({
        id: "hosted.connect-title",
        message: "Publish and install",
        comment:
          "Heading of the section with client commands to publish to and install from the registry.",
      }),
      connectLabel: t({
        id: "hosted.connect-label",
        message: "Client configuration",
        comment: "Accessible name of the tabs that hold the client commands.",
      }),
      connectNote: t({
        id: "hosted.connect-note",
        message:
          "Replace the placeholders with your values. Use a kurra token from Access, then Tokens. Publishing needs the publish permission for the ecosystem, for example npm:publish.",
        comment:
          "Access and Tokens are navigation labels. npm:publish is a permission key and stays in English.",
      }),
      connectUploadNote: t({
        id: "hosted.connect-upload-note",
        message:
          "This ecosystem has no client publish protocol, so you upload packages through the kurra API. The token needs the write permission for the ecosystem, for example go_modules:write.",
        comment:
          "go_modules:write is a permission key and stays in English. API is the kurra REST API.",
      }),
      connectStrictNote: t({
        id: "hosted.connect-strict-note",
        message:
          "Strict mode is on. Reserve the package name in Reserved names before you publish it, or kurra refuses the publish.",
        comment:
          "Reserved names is the heading of the section that lists reserved names.",
      }),

      // Reserved names.
      reserveTitle: t({
        id: "hosted.reserve-title",
        message: "Reserved names",
        comment:
          "Heading of the section that lists package names or prefixes reserved by this registry.",
      }),
      reserveIntro: t({
        id: "hosted.reserve-intro",
        message:
          "A reserved name is a package name or prefix that only this registry can publish. Reserved names are unique across your organization, and no mirror in the organization will serve them.",
        comment:
          "A prefix can be an npm scope, a Maven group prefix or a Composer vendor. A mirror is a registry that caches packages from an upstream.",
      }),
      reserveNeedsAdmin: t({
        id: "hosted.reserve-needs-admin",
        message:
          "Listing reserved names needs the registries:admin permission.",
        comment: "registries:admin is a permission key and stays in English.",
      }),
      reserveLoadError: (reason: string) =>
        t({
          id: "hosted.reserve-load-error",
          message: `Couldn’t load reserved names. ${{ reason }}`,
          comment:
            "Error shown in place of the list. The placeholder is a full sentence that says why and what to do.",
        }),
      reserveEmpty: t({
        id: "hosted.reserve-empty",
        message: "No names are reserved.",
        comment: "Shown when the registry has no reserved names.",
      }),
      reserveEmptyStrict: t({
        id: "hosted.reserve-empty-strict",
        message:
          "No names are reserved. Strict mode is on, so nothing can be published until you reserve a name.",
        comment:
          "Shown when the registry has no reserved names and strict mode is on.",
      }),
      reserveListLabel: t({
        id: "hosted.reserve-list-label",
        message: "Reserved names",
        comment: "Accessible name of the list of reserved names.",
      }),
      reservePatternLabel: t({
        id: "hosted.reserve-pattern-label",
        message: "Name or prefix",
        comment:
          "Label of the field where a name or prefix to reserve is typed.",
      }),
      reservePatternHelp,
      reserveOverrideLabel: t({
        id: "hosted.reserve-override-label",
        message: "Reserve even if a mirror already serves this exact name",
        comment:
          "Checkbox label. A mirror is a registry that caches packages from an upstream.",
      }),
      reserveOverrideHelp: t({
        id: "hosted.reserve-override-help",
        message: "Applies to one exact name only. kurra records the override.",
        comment: "Helper text under the override checkbox.",
      }),
      reserveAdd: t({
        id: "hosted.reserve-add",
        message: "Reserve name",
        comment: "Button that reserves the name or prefix that was typed.",
      }),
      reserveAdded: (pattern: string) =>
        t({
          id: "hosted.reserve-added",
          message: `Reserved ${{ pattern }}`,
          comment:
            "Notification after a name was reserved. The placeholder is the name or prefix.",
        }),
      reserveAddFailedTitle: t({
        id: "hosted.reserve-add-failed-title",
        message: "Couldn’t reserve name",
        comment:
          "Title of an error shown when reserving a name failed. The reason follows in its own sentence.",
      }),
      reservePatternOverlap: t({
        id: "hosted.reserve-pattern-overlap",
        message:
          "This name or prefix overlaps a reserved name in your organization. Choose a different one.",
        comment:
          "Field error. Reserved names are unique across the organization, so a name that overlaps another is refused.",
      }),
      reservePatternInvalid: t({
        id: "hosted.reserve-pattern-invalid",
        message: "Enter a valid name or prefix for this ecosystem.",
        comment: "Field error when the typed name or prefix isn’t valid.",
      }),
      reservePatternDetail: (detail: string) =>
        t({
          id: "hosted.reserve-pattern-detail",
          message: `Details: ${{ detail }}`,
          comment:
            "Follows a field error. The placeholder is text from the server, which may be in English.",
        }),
      reserveRemove: (pattern: string) =>
        t({
          id: "hosted.reserve-remove",
          message: `Delete reserved name ${{ pattern }}`,
          comment:
            "Accessible name of an icon button that deletes one reserved name. The placeholder is the name or prefix.",
        }),
      reserveRemoved: (pattern: string) =>
        t({
          id: "hosted.reserve-removed",
          message: `Deleted reserved name ${{ pattern }}`,
          comment:
            "Notification after a reserved name was deleted. The placeholder is the name or prefix.",
        }),
      reserveRemoveFailedTitle: t({
        id: "hosted.reserve-remove-failed-title",
        message: "Couldn’t delete reserved name",
        comment:
          "Title of an error shown when deleting a reserved name failed. The reason follows in its own sentence.",
      }),
      reserveRemoveNote: t({
        id: "hosted.reserve-remove-note",
        message:
          "Deleting a reserved name doesn’t delete published packages. Mirrors still refuse any name that was previously published.",
        comment:
          "A mirror is a registry that caches packages from an upstream.",
      }),
      reservePatternRequired: t({
        id: "hosted.reserve-pattern-required",
        message: "Enter a name or prefix to reserve.",
        comment: "Field error when the name field is empty.",
      }),
      reserveWarnings: (n: number) =>
        t({
          id: "hosted.reserve-warnings",
          message: plural(n, {
            one: "Reserved, with # warning",
            other: "Reserved, with # warnings",
          }),
          comment:
            "Title of a warning list shown after a name was reserved. The number is how many warnings the server returned.",
        }),
      reserveLoading: t({
        id: "hosted.reserve-loading",
        message: "Loading reserved names",
        comment: "Shown while the reserved names load.",
      }),

      // Previously published names.
      namesTitle: t({
        id: "hosted.names-title",
        message: "Previously published names",
        comment:
          "Heading read by screen readers before the table of previously published names.",
      }),
      namesDescription: t({
        id: "hosted.names-description",
        message:
          "Names that were ever published to a hosted registry in this tenant. Mirrors refuse them even after the content is gone, so a public package can’t replace your own package with the same name (dependency confusion). Release a name to let mirrors serve it again.",
        comment:
          "A mirror is a registry that caches packages from an upstream. Dependency confusion is an attack where a public package with the same name replaces a private one.",
      }),
      namesTableLabel: t({
        id: "hosted.names-table-label",
        message: "Previously published names",
        comment: "Accessible name of the table of previously published names.",
      }),
      namesSearchLabel: t({
        id: "hosted.names-search-label",
        message: "Search names",
        comment: "Accessible name of the search box. Search is a verb here.",
      }),
      namesSearchPlaceholder: t({
        id: "hosted.names-search-placeholder",
        message: "Search by name",
        comment: "Placeholder in the search box for names.",
      }),
      namesFiltersLabel: t({
        id: "hosted.names-filters-label",
        message: "Filter names",
        comment:
          "Accessible name of the toolbar that narrows the names. Filter is a verb here.",
      }),
      colName2: t({
        id: "hosted.col-name-2",
        message: "Name",
        comment: "Column header: the package name.",
      }),
      colFirstPublished: t({
        id: "hosted.col-first-published",
        message: "First published",
        comment: "Column header: when the name was first published.",
      }),
      colFirstRegistry: t({
        id: "hosted.col-first-registry",
        message: "First registry",
        comment:
          "Column header: the hosted registry the name was first published to.",
      }),
      colRelease: t({
        id: "hosted.col-release",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      unknownRegistry: t({
        id: "hosted.unknown-registry",
        message: "Removed or purged registry",
        comment:
          "Shown in place of a registry name when the registry is not active.",
      }),
      namesNoPermissionTitle: t({
        id: "hosted.names-no-permission-title",
        message: "You can’t view previously published names",
        comment:
          "Title shown when the person lacks the permission to read the names.",
      }),
      namesNoPermissionDescription: t({
        id: "hosted.names-no-permission-description",
        message:
          "Viewing previously published names needs the registries:admin permission.",
        comment: "registries:admin is a permission key and stays in English.",
      }),
      namesEmptyTitle: t({
        id: "hosted.names-empty-title",
        message: "No names published yet",
        comment: "Title of the empty state before any name was published.",
      }),
      namesEmptyDescription: t({
        id: "hosted.names-empty-description",
        message:
          "A name appears here after a package with that name is published to a hosted registry in this tenant. Mirrors then refuse the name.",
        comment:
          "A mirror is a registry that caches packages from an upstream.",
      }),
      namesNoMatchTitle: t({
        id: "hosted.names-no-match-title",
        message: "No names match these filters",
        comment: "Title shown when filters or search hide every name.",
      }),
      namesLoadError: (reason: string) =>
        t({
          id: "hosted.names-load-error",
          message: `Couldn’t load previously published names. ${{ reason }}`,
          comment:
            "Error shown in place of the table. The placeholder is a full sentence that says why and what to do.",
        }),
      namesRowLabel: (name: string, ecosystem: string) =>
        t({
          id: "hosted.names-row-label",
          message: `${{ name }}, ${{ ecosystem }}`,
          comment:
            "Accessible name of a table row. The first placeholder is a package name, the second is its ecosystem.",
        }),
      releaseAction: t({
        id: "hosted.release-action",
        message: "Release name",
        comment:
          "Row menu item. Releasing removes a name from the previously published names so mirrors can serve it again.",
      }),

      // Release dialog.
      releaseTitle: t({
        id: "hosted.release-title",
        message: "Release name?",
        comment: "Title of the confirmation dialog for releasing a name.",
      }),
      releaseConsequenceRisk: t({
        id: "hosted.release-consequence-risk",
        message:
          "If a public package has this name, mirrors in this tenant will serve it. This is the dependency confusion risk the guard prevents.",
        comment:
          "Consequence listed in the release dialog. A mirror is a registry that caches packages from an upstream. Dependency confusion is an attack where a public package with the same name replaces a private one.",
      }),
      releaseConsequenceReservation: t({
        id: "hosted.release-consequence-reservation",
        message:
          "A reserved name that covers this name keeps mirrors from serving it until you delete that reserved name.",
        comment: "Consequence listed in the release dialog.",
      }),
      releaseConsequenceAudit: t({
        id: "hosted.release-consequence-audit",
        message:
          "kurra records the release in the audit log, with the person who confirmed it.",
        comment: "Consequence listed in the release dialog.",
      }),
      releaseConfirmNeededTitle: t({
        id: "hosted.release-confirm-needed-title",
        message: "Versions may still be hosted",
        comment: "Title of a warning in the release dialog.",
      }),
      releaseConfirmNeeded: t({
        id: "hosted.release-confirm-needed",
        message:
          "kurra can’t confirm that every version of this name was purged from every hosted registry in this tenant. Purge them first, or release the name anyway.",
        comment: "Warning in the release dialog.",
      }),
      releaseConfirm: t({
        id: "hosted.release-confirm",
        message: "Release name",
        comment: "Button that confirms releasing a name.",
      }),
      releaseConfirmAnyway: t({
        id: "hosted.release-confirm-anyway",
        message: "Release anyway",
        comment:
          "Button that releases a name although versions of it may still be hosted.",
      }),
      releaseClientImpact: t({
        id: "hosted.release-client-impact",
        message:
          "Nothing already published is deleted. Clients can still install what is hosted.",
        comment: "What happens to clients when a name is released.",
      }),
      releaseFailedTitle: t({
        id: "hosted.release-failed-title",
        message: "Couldn’t release name",
        comment:
          "Title of an error in the release dialog. The reason follows in its own sentence.",
      }),
      released: (name: string) =>
        t({
          id: "hosted.released",
          message: `Released ${{ name }}`,
          comment:
            "Notification after a name was released. The placeholder is a package name.",
        }),
      releaseNotFound: t({
        id: "hosted.release-not-found",
        message:
          "That name isn’t in the list anymore. Refresh the list to see the current names.",
        comment:
          "Error in the release dialog when the name was already released.",
      }),
    };
  }, [t, format]);
}

export type HostedMessages = ReturnType<typeof useHostedMessages>;
