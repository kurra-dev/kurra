import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

// All copy for Registry > Upstream credentials lives here. Nothing here ever takes a secret value.
export type CredentialsMessages = ReturnType<typeof useCredentialsMessages>;

export function useCredentialsMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "credentials.page-title",
        message: "Upstream credentials",
        comment:
          "Heading of the page that lists a tenant’s upstream credentials. An upstream credential is a stored secret kurra uses to authenticate to an upstream registry.",
      }),
      documentTitle: t({
        id: "credentials.document-title",
        message: "Upstream credentials | kurra",
        comment:
          "Browser tab title of the upstream credentials page. kurra is the product name.",
      }),
      routeKey: "registry/credentials",
      description: (tenant: string) =>
        t({
          id: "credentials.description",
          message: `An upstream credential is a stored secret that kurra uses to authenticate to an upstream. Many mirrors in ${{ tenant }} can use the same one. The secret is write-only: once saved, kurra never shows it again.`,
          comment:
            "Description under the page title. A mirror is a registry that fetches packages from an upstream. The placeholder is the name of the tenant. kurra is the product name.",
        }),
      scope: (tenant: string) =>
        t({
          id: "credentials.scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip naming the tenant that the upstream credentials belong to. The placeholder is the tenant name.",
        }),

      // Gates.
      noPermissionTitle: t({
        id: "credentials.no-permission-title",
        message: "You can’t view upstream credentials",
        comment:
          "Title shown when the signed-in person lacks the permission to read upstream credentials.",
      }),
      noPermissionDescription: t({
        id: "credentials.no-permission-description",
        message:
          "Viewing upstream credentials needs the credentials:read permission.",
        comment:
          "Body of the no-permission state. credentials:read is a permission key shown as written and must not be translated.",
      }),
      noPermissionAction: t({
        id: "credentials.no-permission-action",
        message: "Ask an administrator",
        comment:
          "Label of a button that is not available. The reason beside it says who can grant access.",
      }),
      noPermissionReason: t({
        id: "credentials.no-permission-reason",
        message:
          "Ask a tenant Admin for a role that includes credentials:read.",
        comment:
          "Why the action is not available. Admin is the name of a system role. credentials:read is a permission key and must not be translated.",
      }),
      needsWrite: t({
        id: "credentials.needs-write",
        message: "Needs the credentials:write permission.",
        comment:
          "Reason an action is not available. credentials:write is a permission key shown as written and must not be translated.",
      }),

      // Actions.
      addAction: t({
        id: "credentials.add-action",
        message: "Add upstream credential",
        comment: "Button that opens the dialog to add an upstream credential.",
      }),
      refreshAction: t({
        id: "credentials.refresh-action",
        message: "Refresh",
        comment:
          "Button that reloads the list of upstream credentials. Refresh is a verb.",
      }),
      editAction: t({
        id: "credentials.edit-action",
        message: "Edit upstream credential",
        comment:
          "Button and menu item that opens the dialog to edit an upstream credential.",
      }),
      rotateAction: t({
        id: "credentials.rotate-action",
        message: "Rotate secret",
        comment:
          "Button and menu item that opens the dialog to replace the secret of an upstream credential with a new one.",
      }),
      deleteAction: t({
        id: "credentials.delete-action",
        message: "Delete upstream credential",
        comment:
          "Button and menu item that starts deleting an upstream credential for good.",
      }),
      openDetails: t({
        id: "credentials.open-details",
        message: "Open details",
        comment:
          "Row menu item that opens the details panel of an upstream credential.",
      }),
      copyName: t({
        id: "credentials.copy-name",
        message: "Copy name",
        comment:
          "Row menu item that copies the name of an upstream credential to the clipboard.",
      }),
      copyId: t({
        id: "credentials.copy-id",
        message: "Copy ID",
        comment:
          "Accessible name of the button that copies an upstream credential’s identifier. ID is short for identifier.",
      }),
      copiedName: t({
        id: "credentials.copied-name",
        message: "Name copied",
        comment:
          "Notification after the name of an upstream credential was copied.",
      }),
      copyFailed: t({
        id: "credentials.copy-failed",
        message:
          "Couldn’t copy the name. Select the name and copy it yourself.",
        comment: "Notification when copying to the clipboard failed.",
      }),
      retry: t({
        id: "credentials.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),

      // Toolbar and table.
      filtersLabel: t({
        id: "credentials.filters-label",
        message: "Filter upstream credentials",
        comment:
          "Accessible name of the toolbar that narrows the list. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "credentials.search-label",
        message: "Search upstream credentials",
        comment: "Accessible name of the search field above the list.",
      }),
      searchPlaceholder: t({
        id: "credentials.search-placeholder",
        message: "Search name, username or mirror",
        comment:
          "Placeholder of the search field when the whole list is loaded.",
      }),
      // With the server filtering a long list, it matches the name and description only.
      searchPlaceholderServer: t({
        id: "credentials.search-placeholder-server",
        message: "Search name or description",
        comment:
          "Placeholder of the search field when a long list is searched on the server, which matches only these two fields.",
      }),
      colRotated: t({
        id: "credentials.col-rotated",
        message: "Secret last set",
        comment:
          "Column header: when the secret was created or last replaced by a rotation. A rename doesn’t change it.",
      }),
      colLastUsed: t({
        id: "credentials.col-last-used",
        message: "Last used",
        comment:
          "Column header: when kurra last applied the upstream credential to a real fetch from an upstream.",
      }),
      neverUsed: t({
        id: "credentials.never-used",
        message: "Never used",
        comment:
          "Cell text when an upstream credential has not been applied to a fetch yet.",
      }),
      loadMore: t({
        id: "credentials.load-more",
        message: "Load more",
        comment:
          "Button that loads the next page of upstream credentials. Load is a verb.",
      }),
      loadingMore: t({
        id: "credentials.loading-more",
        message: "Loading more upstream credentials",
        comment: "Label of the load more button while the next page loads.",
      }),
      showingOf: (shown: number, total: number) =>
        t({
          id: "credentials.showing-of",
          message: `Showing ${{ shown: format.number(shown) }} of ${plural(total, { one: "# upstream credential", other: "# upstream credentials" })}`,
          comment:
            "Count under a paged list. The first number is how many are loaded, the second is the total.",
        }),
      mirrorFallback: (id: string) =>
        t({
          id: "credentials.mirror-fallback",
          message: `Mirror ${{ id: id.slice(0, 8) }}`,
          comment:
            "Name shown for a mirror whose name is not known. The placeholder is the first characters of its identifier.",
        }),
      filterScheme: t({
        id: "credentials.filter-scheme",
        message: "Type",
        comment:
          "Filter label and chip prefix for the type of an upstream credential: Basic, Bearer or Raw. Type is a noun.",
      }),
      filterUse: t({
        id: "credentials.filter-use",
        message: "Mirror use",
        comment:
          "Filter label and chip prefix for whether any mirror uses the upstream credential. Use is a noun here.",
      }),
      useOptions: {
        used: t({
          id: "credentials.use-used",
          message: "In use",
          comment:
            "Filter choice: upstream credentials that at least one mirror uses.",
        }),
        unused: t({
          id: "credentials.use-unused",
          message: "Not used",
          comment: "Filter choice: upstream credentials that no mirror uses.",
        }),
      },
      chip: (label: string, value: string) =>
        t({
          id: "credentials.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "Applied filter chip. The first placeholder is the filter name, the second is the chosen value.",
        }),
      searchChip: (q: string) =>
        t({
          id: "credentials.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what was typed.",
        }),
      tableLabel: t({
        id: "credentials.table-label",
        message: "Upstream credentials",
        comment: "Accessible name of the table of upstream credentials.",
      }),
      resultsHeading: t({
        id: "credentials.results-heading",
        message: "Upstream credentials",
        comment: "Hidden heading above the table of upstream credentials.",
      }),
      rowLabel: (name: string, scheme: string) =>
        t({
          id: "credentials.row-label",
          message: `${{ name }}, ${{ scheme }}`,
          comment:
            "Accessible name of a table row. The first placeholder is the name of the upstream credential, the second is its type.",
        }),
      colName: t({
        id: "credentials.col-name",
        message: "Name",
        comment: "Column header: the name of the upstream credential.",
      }),
      colScheme: t({
        id: "credentials.col-scheme",
        message: "Type",
        comment: "Column header: Basic, Bearer or Raw.",
      }),
      colUsername: t({
        id: "credentials.col-username",
        message: "Username",
        comment: "Column header: the username of a Basic upstream credential.",
      }),
      colUsedBy: t({
        id: "credentials.col-used-by",
        message: "Used by",
        comment: "Column header: the mirrors that use the upstream credential.",
      }),
      colCreated: t({
        id: "credentials.col-created",
        message: "Created",
        comment: "Column header: when the upstream credential was created.",
      }),
      colUpdated: t({
        id: "credentials.col-updated",
        message: "Updated",
        comment:
          "Column header: when the upstream credential was last changed.",
      }),
      colActions: t({
        id: "credentials.col-actions",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      notUsed: t({
        id: "credentials.not-used",
        message: "Not used",
        comment: "Cell text when no mirror uses the upstream credential.",
      }),
      usageUnknown: t({
        id: "credentials.usage-unknown",
        message: "Needs the upstreams:read permission.",
        comment:
          "Hidden text for an empty Used by cell. upstreams:read is a permission key and must not be translated.",
      }),
      usageFailed: t({
        id: "credentials.usage-failed",
        message: "Couldn’t load mirror use",
        comment:
          "Hidden text for an empty Used by cell when loading the mirrors failed.",
      }),
      usageLoading: t({
        id: "credentials.usage-loading",
        message: "Loading mirror use",
        comment:
          "Hidden text for an empty Used by cell, and status text in the details panel, while the mirrors load.",
      }),
      copyUsername: t({
        id: "credentials.copy-username",
        message: "Copy username",
        comment: "Accessible name of the button that copies the username.",
      }),
      moreMirrors: (n: number) =>
        t({
          id: "credentials.more-mirrors",
          message: `+${{ n: format.number(n) }} more`,
          comment:
            "Link in the Used by cell after the first mirrors, for example +3 more. It opens the details panel.",
        }),
      moreMirrorsLabel: (more: number, name: string) =>
        t({
          id: "credentials.more-mirrors-label",
          message: `${plural(more, { one: "+# more mirror", other: "+# more mirrors" })} using ${{ name }}`,
          comment:
            "Accessible name of the +N more link. It starts with the visible text, for example +3 more. The placeholder is the name of the upstream credential.",
        }),
      mirrorNameRemoved: (name: string) =>
        t({
          id: "credentials.mirror-name-removed",
          message: `${{ name }}, removed`,
          comment:
            "A mirror’s name followed by its state, in the Used by cell. Removed mirrors can be restored.",
        }),
      mirrorNamePurged: (name: string) =>
        t({
          id: "credentials.mirror-name-purged",
          message: `${{ name }}, purged`,
          comment:
            "A mirror’s name followed by its state, in the Used by cell. Purged mirrors can’t be restored.",
        }),
      resultAnnouncement: (n: number) =>
        t({
          id: "credentials.result-announcement",
          message: plural(n, {
            0: "No upstream credentials match",
            one: "# upstream credential matches",
            other: "# upstream credentials match",
          }),
          comment:
            "Announced to screen readers after the search or filters change the list.",
        }),

      // Empty and error states.
      emptyTitle: t({
        id: "credentials.empty-title",
        message: "No upstream credentials yet",
        comment:
          "Title of the empty state before any upstream credential exists.",
      }),
      emptyDescription: t({
        id: "credentials.empty-description",
        message:
          "A mirror without an upstream credential fetches anonymously, which private upstreams refuse. Add one, then choose it on a mirror.",
        comment:
          "Body of the first-use empty state, at most 140 characters in English. A mirror is a registry that fetches packages from an upstream.",
      }),
      noMatchTitle: t({
        id: "credentials.no-match-title",
        message: "No matching upstream credentials",
        comment: "Title when the search or filters match nothing.",
      }),
      loadErrorTitle: t({
        id: "credentials.load-error-title",
        message: "Couldn’t load upstream credentials",
        comment:
          "Bold title of the error above the table. The reason follows it.",
      }),
      usageError: t({
        id: "credentials.usage-error",
        message:
          "Couldn’t load which mirrors use each upstream credential. Deleting one that a mirror uses is still refused.",
        comment:
          "Warning shown with a button to try again, when the list of mirrors failed to load.",
      }),
      notFoundTitle: t({
        id: "credentials.not-found-title",
        message: "Upstream credential not found",
        comment:
          "Title of the warning when the requested upstream credential doesn’t exist.",
      }),
      notFoundDescription: t({
        id: "credentials.not-found-description",
        message: "It was deleted, or it belongs to another tenant.",
        comment:
          "Body of the not found warning. It refers to the upstream credential.",
      }),
      notFoundAction: t({
        id: "credentials.not-found-action",
        message: "Back to upstream credentials",
        comment:
          "Button that closes the not found warning and returns to the list.",
      }),

      // Drawer.
      drawerDescription: t({
        id: "credentials.drawer-description",
        message:
          "How kurra authenticates to an upstream, and which mirrors use it.",
        comment:
          "Description under the name in the details panel. kurra is the product name. It refers to the upstream credential.",
      }),
      factScheme: t({
        id: "credentials.fact-scheme",
        message: "Type",
        comment: "Details label: Basic, Bearer or Raw.",
      }),
      factUsername: t({
        id: "credentials.fact-username",
        message: "Username",
        comment:
          "Details label for the username of a Basic upstream credential.",
      }),
      factDescription: t({
        id: "credentials.fact-description",
        message: "Description",
        comment: "Details label for the optional description.",
      }),
      factSecret: t({
        id: "credentials.fact-secret",
        message: "Secret",
        comment: "Details label for the secret, which is never shown.",
      }),
      secretNote: t({
        id: "credentials.secret-note",
        message:
          "The secret is write-only, so kurra never shows it again. To replace it, rotate the secret.",
        comment:
          "Shown in place of the secret value. kurra is the product name.",
      }),
      factUsedBy: t({
        id: "credentials.fact-used-by",
        message: "Used by",
        comment:
          "Details label for the list of mirrors that use the upstream credential.",
      }),
      factCreated: t({
        id: "credentials.fact-created",
        message: "Created",
        comment: "Details label: when the upstream credential was created.",
      }),
      factUpdated: t({
        id: "credentials.fact-updated",
        message: "Updated",
        comment:
          "Details label: when the upstream credential was last changed.",
      }),
      factRotated: t({
        id: "credentials.fact-rotated",
        message: "Secret last set",
        comment:
          "Details label: when the secret was created or last replaced by a rotation. A rename doesn’t change it.",
      }),
      factLastUsed: t({
        id: "credentials.fact-last-used",
        message: "Last used",
        comment:
          "Details label: when kurra last applied the upstream credential to a real fetch.",
      }),
      lastUsedNote: t({
        id: "credentials.last-used-note",
        message:
          "Recorded when kurra applies the upstream credential to a real fetch from an upstream, at most once a minute. Verifying doesn’t count.",
        comment:
          "Explains how the last used time is recorded. kurra is the product name.",
      }),
      factVerify: t({
        id: "credentials.fact-verify",
        message: "Verify",
        comment:
          "Details label for the section that tests the upstream credential against an upstream. Verify is a verb.",
      }),
      factId: t({
        id: "credentials.fact-id",
        message: "ID",
        comment:
          "Details label for the identifier. ID is short for identifier.",
      }),

      // Verify.
      verifyHelp: t({
        id: "credentials.verify-help",
        message:
          "Sends one request to a mirror’s upstream URL with this upstream credential applied, and reports how the upstream answered. Upstreams that need a token exchange first, such as container registries, can’t be confirmed this way.",
        comment:
          "Explains the verify section. A mirror is a registry that fetches packages from an upstream.",
      }),
      verifyMirrorLabel: t({
        id: "credentials.verify-mirror-label",
        message: "Mirror to verify against",
        comment:
          "Label of the choice of mirror whose upstream receives the request.",
      }),
      verifyAction: t({
        id: "credentials.verify-action",
        message: "Verify upstream credential",
        comment: "Button that sends the verification request.",
      }),
      verifying: t({
        id: "credentials.verifying",
        message: "Verifying upstream credential",
        comment: "Label of the verify button while the request is running.",
      }),
      verifyOne: (mirror: string) =>
        t({
          id: "credentials.verify-one",
          message: `Uses the upstream URL of ${{ mirror }}.`,
          comment:
            "Says which mirror’s upstream receives the request when only one is available. The placeholder is the mirror name.",
        }),
      verifyNoMirror: t({
        id: "credentials.verify-no-mirror",
        message:
          "No active mirror is available to verify against. First choose this upstream credential on a mirror, under Registry, then Mirrors.",
        comment:
          "Shown instead of a mirror choice when there is no active mirror.",
      }),
      verifyNoMirrorList: t({
        id: "credentials.verify-no-mirror-list",
        message:
          "Finding a mirror to verify against needs the upstreams:read permission, and no active mirror is known to use this upstream credential.",
        comment:
          "Shown instead of a mirror choice when the person can’t list mirrors. upstreams:read is a permission key and must not be translated.",
      }),
      verifyOkTitle: t({
        id: "credentials.verify-ok-title",
        message: "Upstream accepted the request",
        comment:
          "Title of the result when the upstream answered with a success or redirect status.",
      }),
      verifyRejectedTitle: t({
        id: "credentials.verify-rejected-title",
        message: "Upstream credential not confirmed",
        comment:
          "Title of the result when the upstream answered but not with success: for example it rejected the upstream credential, or answered not found.",
      }),
      verifyUnreachableTitle: t({
        id: "credentials.verify-unreachable-title",
        message: "Couldn’t reach the upstream",
        comment: "Title of the result when the upstream didn’t answer.",
      }),
      verifyStatus: (status: number) =>
        t({
          id: "credentials.verify-status",
          message: `HTTP status ${{ status }}`,
          comment:
            "The HTTP status code the upstream answered with, for example HTTP status 401.",
        }),
      verifyChecked: t({
        id: "credentials.verify-checked",
        message: "Checked",
        comment:
          "Precedes the time the verification ran, for example Checked January 5, 2027, 14:32 UTC.",
      }),
      verifyAnnounceOk: (name: string) =>
        t({
          id: "credentials.verify-announce-ok",
          message: `${{ name }}: upstream accepted the request`,
          comment:
            "Announced to screen readers after a successful verification. The placeholder is the name of the upstream credential.",
        }),
      verifyAnnounceFail: (name: string, message: string) =>
        t({
          id: "credentials.verify-announce-fail",
          message: `${{ name }}: ${{ message }}`,
          comment:
            "Announced to screen readers after a verification that did not succeed. The first placeholder is the name of the upstream credential, the second is the reason.",
        }),
      verifyFailedTitle: t({
        id: "credentials.verify-failed-title",
        message: "Couldn’t verify the upstream credential",
        comment:
          "Title of the error when the verification request itself failed.",
      }),
      verifyTooSoon: t({
        id: "credentials.verify-too-soon",
        message:
          "This upstream credential was verified a moment ago. Try again in a few seconds.",
        comment: "Shown when verification is repeated within 5 seconds.",
      }),
      verifyGone: t({
        id: "credentials.verify-gone",
        message:
          "That mirror or upstream credential no longer exists. Refresh the list.",
        comment:
          "Shown when the verification request finds the mirror or upstream credential missing.",
      }),
      verifyNotMirror: t({
        id: "credentials.verify-not-mirror",
        message:
          "That registry can’t be used for verification. Choose a mirror with an http or https upstream URL.",
        comment:
          "Shown when the chosen registry has no usable upstream URL. http and https are URL schemes.",
      }),
      usedByNone: t({
        id: "credentials.used-by-none",
        message:
          "No mirror uses this upstream credential. Choose it on a mirror under Registry, then Mirrors, or delete it.",
        comment:
          "Shown in the details panel when no mirror uses the upstream credential.",
      }),
      usedByUnknown: t({
        id: "credentials.used-by-unknown",
        message:
          "Which mirrors use this upstream credential isn’t shown without the upstreams:read permission.",
        comment:
          "Shown in the details panel when the person can’t list mirrors. upstreams:read is a permission key and must not be translated.",
      }),
      mirrorRemoved: t({
        id: "credentials.mirror-removed",
        message: "Removed",
        comment:
          "State label beside a mirror that was removed. A removed mirror is kept and can be restored.",
      }),
      mirrorPurged: t({
        id: "credentials.mirror-purged",
        message: "Purged",
        comment:
          "State label beside a mirror that was purged. Its stored content is permanently deleted.",
      }),
      schemeHelp: {
        basic: t({
          id: "credentials.scheme-help-basic",
          message:
            "Sends the username with the secret as the password, using HTTP Basic authentication.",
          comment:
            "Explains the Basic type. HTTP Basic is a standard authentication scheme.",
        }),
        bearer: t({
          id: "credentials.scheme-help-bearer",
          message:
            "Sends the header Authorization: Bearer followed by the secret.",
          comment:
            "Explains the Bearer type. Authorization and Bearer are header text shown as written and must not be translated.",
        }),
        raw: t({
          id: "credentials.scheme-help-raw",
          message:
            "Sends the secret as the entire Authorization header value, with no prefix. Cargo registries expect this.",
          comment:
            "Explains the Raw type. Authorization is a header name and Cargo is an ecosystem name; neither is translated.",
        }),
      },

      // Forms (shared).
      nameLabel: t({
        id: "credentials.name-label",
        message: "Name",
        comment: "Form label for the name of the upstream credential.",
      }),
      nameHelp: t({
        id: "credentials.name-help",
        message:
          "Shown when you choose this upstream credential on a mirror. It must be unique in the tenant.",
        comment: "Helper text under the name field.",
      }),
      descriptionLabel: t({
        id: "credentials.description-label",
        message: "Description",
        comment: "Form label for the optional description.",
      }),
      descriptionHelp: t({
        id: "credentials.description-help",
        message: "Optional. What it’s for, or who owns it.",
        comment:
          "Helper text under the description field. It refers to the upstream credential.",
      }),
      schemeLabel: t({
        id: "credentials.scheme-label",
        message: "Type",
        comment: "Form label for the choice of Basic, Bearer or Raw.",
      }),
      usernameLabel: t({
        id: "credentials.username-label",
        message: "Username",
        comment: "Form label for the username.",
      }),
      usernameHelp: t({
        id: "credentials.username-help",
        message: "Not secret. Needed for the Basic type only.",
        comment:
          "Helper text under the username field. Basic is the name of a type.",
      }),
      secretLabelBasic: t({
        id: "credentials.secret-label-basic",
        message: "Password or access token",
        comment:
          "Form label for the secret of a Basic upstream credential. Issued by the upstream, not a kurra token.",
      }),
      secretLabelBearer: t({
        id: "credentials.secret-label-bearer",
        message: "Access token",
        comment:
          "Form label for the secret of a Bearer upstream credential. Issued by the upstream, not a kurra token.",
      }),
      secretLabelRaw: t({
        id: "credentials.secret-label-raw",
        message: "Header value",
        comment:
          "Form label for the secret of a Raw upstream credential, which is a whole header value.",
      }),
      secretHelp: t({
        id: "credentials.secret-help",
        message:
          "Paste the value exactly as the upstream issued it. It’s stored encrypted, and kurra never shows it again.",
        comment: "Helper text under a secret field. kurra is the product name.",
      }),
      nameRequired: t({
        id: "credentials.name-required",
        message: "Enter a name.",
        comment: "Validation message for an empty name.",
      }),
      nameTooLong: (max: number) =>
        t({
          id: "credentials.name-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a name that is too long. The placeholder is the limit.",
        }),
      nameTaken: t({
        id: "credentials.name-taken",
        message:
          "An upstream credential with this name already exists. Choose another name.",
        comment:
          "Validation message when the name is already used in the tenant.",
      }),
      descriptionTooLong: (max: number) =>
        t({
          id: "credentials.description-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a description that is too long. The placeholder is the limit.",
        }),
      schemeInvalid: t({
        id: "credentials.scheme-invalid",
        message: "Choose one of the types.",
        comment: "Validation message when the type isn’t Basic, Bearer or Raw.",
      }),
      usernameRequired: t({
        id: "credentials.username-required",
        message: "Enter a username. The Basic type needs one.",
        comment:
          "Validation message for an empty username. Basic is the name of a type.",
      }),
      usernameTooLong: (max: number) =>
        t({
          id: "credentials.username-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a username that is too long. The placeholder is the limit.",
        }),
      secretRequired: t({
        id: "credentials.secret-required",
        message: "Enter the secret.",
        comment: "Validation message for an empty secret.",
      }),
      secretTooLong: (max: number) =>
        t({
          id: "credentials.secret-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a secret that is too long. The placeholder is the limit.",
        }),

      // Add.
      addTitle: t({
        id: "credentials.add-title",
        message: "Add upstream credential",
        comment: "Title of the dialog that adds an upstream credential.",
      }),
      addDescription: t({
        id: "credentials.add-description",
        message:
          "Store a secret that kurra uses to authenticate to an upstream. After you add it, choose it on any mirror.",
        comment:
          "Description in the add dialog. kurra is the product name. It refers to the upstream credential.",
      }),
      addSubmit: t({
        id: "credentials.add-submit",
        message: "Add upstream credential",
        comment: "Button that saves the new upstream credential.",
      }),
      added: (name: string) =>
        t({
          id: "credentials.added",
          message: `Upstream credential ${{ name }} added`,
          comment: "Notification after adding. The placeholder is the name.",
        }),
      addFailed: t({
        id: "credentials.add-failed",
        message: "Couldn’t add the upstream credential.",
        comment:
          "First sentence of the error in the add dialog. The reason follows it.",
      }),

      // Edit.
      editTitle: (name: string) =>
        t({
          id: "credentials.edit-title",
          message: `Edit ${{ name }}`,
          comment:
            "Title of the edit dialog. The placeholder is the name of the upstream credential.",
        }),
      editDescription: t({
        id: "credentials.edit-description",
        message:
          "Change the name, description, type or username. To replace the secret, use Rotate secret.",
        comment:
          "Description in the edit dialog. Rotate secret is the label of another button.",
      }),
      editSubmit: t({
        id: "credentials.edit-submit",
        message: "Save changes",
        comment: "Button that saves the edited upstream credential.",
      }),
      editNothing: t({
        id: "credentials.edit-nothing",
        message: "You haven’t changed anything.",
        comment: "Shown when saving in the edit dialog with no changes.",
      }),
      edited: (name: string) =>
        t({
          id: "credentials.edited",
          message: `${{ name }} saved`,
          comment:
            "Notification after saving changes. The placeholder is the name.",
        }),
      editFailed: t({
        id: "credentials.edit-failed",
        message: "Couldn’t save the upstream credential.",
        comment:
          "First sentence of the error in the edit dialog. The reason follows it.",
      }),
      editGone: t({
        id: "credentials.edit-gone",
        message: "That upstream credential no longer exists. Refresh the list.",
        comment:
          "Reason shown when the upstream credential was deleted while it was open.",
      }),

      // Rotate.
      rotateTitle: (name: string) =>
        t({
          id: "credentials.rotate-title",
          message: `Rotate secret for ${{ name }}`,
          comment:
            "Title of the rotate dialog. The placeholder is the name of the upstream credential.",
        }),
      rotateDescription: (n: number | null) =>
        n === null
          ? t({
              id: "credentials.rotate-description-unknown",
              message:
                "The new secret replaces the old one for every mirror that uses this upstream credential, starting with each mirror’s next fetch from its upstream. The old secret is discarded and can’t be recovered.",
              comment:
                "Description in the rotate dialog when it isn’t known which mirrors use the upstream credential.",
            })
          : n === 0
            ? t({
                id: "credentials.rotate-description-none",
                message:
                  "No mirror uses this upstream credential yet. The old secret is discarded and can’t be recovered.",
                comment:
                  "Description in the rotate dialog when no mirror uses the upstream credential.",
              })
            : t({
                id: "credentials.rotate-description-used",
                message: plural(n, {
                  one: "The new secret replaces the old one for # mirror, starting with its next fetch from its upstream. The old secret is discarded and can’t be recovered.",
                  other:
                    "The new secret replaces the old one for # mirrors, starting with their next fetch from their upstreams. The old secret is discarded and can’t be recovered.",
                }),
                comment:
                  "Description in the rotate dialog. The number is how many mirrors use the upstream credential.",
              }),
      rotateSecretLabel: t({
        id: "credentials.rotate-secret-label",
        message: "New secret",
        comment: "Form label for the replacement secret.",
      }),
      rotateSubmit: t({
        id: "credentials.rotate-submit",
        message: "Rotate secret",
        comment: "Button that replaces the secret.",
      }),
      rotated: (name: string) =>
        t({
          id: "credentials.rotated",
          message: `Secret rotated for ${{ name }}`,
          comment: "Notification after rotating. The placeholder is the name.",
        }),
      rotateFailed: t({
        id: "credentials.rotate-failed",
        message: "Couldn’t rotate the secret.",
        comment:
          "First sentence of the error in the rotate dialog. The reason follows it.",
      }),
      auditNote: t({
        id: "credentials.audit-note",
        message:
          "The rotation is recorded in the audit log, without the secret.",
        comment:
          "Note in the rotate dialog. The audit log is the record of events behind Activity.",
      }),

      // Delete.
      deleteTitle: (name: string) =>
        t({
          id: "credentials.delete-title",
          message: `Delete ${{ name }}?`,
          comment:
            "Title of the delete confirmation. The placeholder is the name of the upstream credential.",
        }),
      deleteConsequenceUnused: t({
        id: "credentials.delete-consequence-unused",
        message:
          "No mirror uses this upstream credential, so no fetch changes.",
        comment:
          "Consequence listed in the delete confirmation when no mirror uses it.",
      }),
      deleteConsequenceUnknown: t({
        id: "credentials.delete-consequence-unknown",
        message:
          "If a mirror still uses this upstream credential, kurra refuses the delete and lists the mirrors, so no fetch is cut off.",
        comment:
          "Consequence listed in the delete confirmation when it isn’t known which mirrors use it. kurra is the product name.",
      }),
      deleteConsequenceSecret: t({
        id: "credentials.delete-consequence-secret",
        message:
          "This can’t be undone. The secret is discarded, so adding the upstream credential again needs the secret from the upstream.",
        comment: "Consequence listed in the delete confirmation.",
      }),
      deleteClientImpact: t({
        id: "credentials.delete-client-impact",
        message: "Clients that install through kurra aren’t affected.",
        comment:
          "Impact on package clients, shown in the delete confirmation. kurra is the product name.",
      }),
      deleteConfirm: t({
        id: "credentials.delete-confirm",
        message: "Delete upstream credential",
        comment: "Button that deletes the upstream credential for good.",
      }),
      deleteFailed: (name: string) =>
        t({
          id: "credentials.delete-failed",
          message: `Couldn’t delete ${{ name }}.`,
          comment:
            "First sentence of the error in the delete confirmation. The reason follows it. The placeholder is the name.",
        }),
      deleted: (name: string) =>
        t({
          id: "credentials.deleted",
          message: `${{ name }} deleted`,
          comment: "Notification after deleting. The placeholder is the name.",
        }),
      deleteGone: t({
        id: "credentials.delete-gone",
        message: "That upstream credential was already deleted.",
        comment:
          "Reason shown when deleting finds the upstream credential already gone.",
      }),

      // Blocked delete.
      blockedTitle: (name: string) =>
        t({
          id: "credentials.blocked-title",
          message: `Can’t delete ${{ name }}`,
          comment:
            "Title of the dialog shown when mirrors still use the upstream credential. The placeholder is the name.",
        }),
      blockedDescription: (n: number) =>
        t({
          id: "credentials.blocked-description",
          message: plural(n, {
            one: "# mirror still uses this upstream credential. Open it, switch it to another upstream credential or to none, then delete this one.",
            other:
              "# mirrors still use this upstream credential. Open each, switch it to another upstream credential or to none, then delete this one.",
          }),
          comment:
            "Body of the dialog shown when mirrors still use the upstream credential. The number is how many mirrors.",
        }),
      blockedRemovedNote: t({
        id: "credentials.blocked-removed-note",
        message:
          "Removed mirrors count too, because restoring a mirror needs its upstream credential.",
        comment:
          "Note in the blocked dialog when a removed mirror is in the list.",
      }),
      blockedUnknownMirror: t({
        id: "credentials.blocked-unknown-mirror",
        message: "A mirror you can’t see",
        comment:
          "Shown before the identifier of a mirror that the person has no permission to see.",
      }),
      blockedMirrorsList: t({
        id: "credentials.blocked-mirrors-list",
        message: "Mirrors that use this upstream credential",
        comment:
          "Accessible name of the list of mirrors in the blocked dialog.",
      }),
      blockedClose: t({
        id: "credentials.blocked-close",
        message: "Got it",
        comment:
          "Button that dismisses the blocked dialog. Nothing else happens.",
      }),
    }),
    [t, format],
  );
}
