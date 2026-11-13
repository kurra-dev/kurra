import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { ShellMessages } from "./shell.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useShellMessages(): ShellMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      skipLinkLabel: t({
        id: "shell.skip-link-label",
        message: "Skip to main content",
        comment:
          "Link that moves keyboard focus past the navigation to the page content. Visible only on focus.",
      }),
      primaryNavLabel: t({
        id: "shell.primary-nav-label",
        message: "Primary",
        comment:
          "Accessible name of the main navigation landmark, which holds the menu sections and links.",
      }),
      searchLabel: t({
        id: "shell.search-label",
        message: "Search",
        comment:
          "Name of the search control in the top bar and of the Search item in the collapsed menu. Opens the command palette.",
      }),
      menuButtonLabel: t({
        id: "shell.menu-button-label",
        message: "Open menu",
        comment:
          "Accessible name of the top bar button that opens the navigation menu on a narrow screen.",
      }),
      drawerTitle: t({
        id: "shell.drawer-title",
        message: "Menu",
        comment:
          "Heading of the navigation menu on a narrow screen. Read by screen readers only.",
      }),
      closeMenuLabel: t({
        id: "shell.close-menu-label",
        message: "Close menu",
        comment:
          "Accessible name of the button that closes the navigation menu on a narrow screen.",
      }),
      collapseMenuLabel: t({
        id: "shell.collapse-menu-label",
        message: "Collapse menu",
        comment:
          "Accessible name of the button that shrinks the navigation menu to icons. Contains the visible label.",
      }),
      collapseHint: t({
        id: "shell.collapse-hint",
        message: "Collapse",
        comment:
          "Visible label of the button that shrinks the navigation menu to icons. A keyboard shortcut is shown beside it.",
      }),
      expandMenuLabel: t({
        id: "shell.expand-menu-label",
        message: "Expand menu",
        comment:
          "Accessible name of the button that widens the icon-only navigation menu back to full size.",
      }),
      docsLabel: t({
        id: "shell.docs-label",
        message: "Docs",
        comment: "Link in the navigation menu footer that opens documentation.",
      }),
      helpLabel: t({
        id: "shell.help-label",
        message: "Help",
        comment: "Accessible name of the help button in the top bar.",
      }),
      accountMenuLabel: t({
        id: "shell.account-menu-label",
        message: "Account menu",
        comment:
          "Accessible name of the top bar button that opens the menu with profile settings and sign out.",
      }),
      scopeName: (organization, tenant) =>
        t({
          id: "shell.scope-name",
          message: `${{ organization }}, ${{ tenant }}: switch organization or tenant`,
          comment:
            "Accessible name of the button that shows the current organization and tenant and opens the switcher. It starts with the two names because they are the button's visible text.",
        }),
      scopeListLabel: t({
        id: "shell.scope-list-label",
        message: "Tenants",
        comment:
          "Accessible name of the list of tenants the person can switch to.",
      }),
      scopeTitle: t({
        id: "shell.scope-title",
        message: "Switch organization or tenant",
        comment:
          "Accessible name of the popover for choosing which organization and tenant the console shows.",
      }),
      organizationHeading: t({
        id: "shell.organization-heading",
        message: "Organization",
        comment:
          "Heading above the list of organizations in the switcher, and the name of that list.",
      }),
      tenantHeading: t({
        id: "shell.tenant-heading",
        message: "Tenant",
        comment: "Heading above the list of tenants in the switcher.",
      }),
      filterTenantsLabel: t({
        id: "shell.filter-tenants-label",
        message: "Search tenants",
        comment:
          "Accessible name of the field that narrows the list of tenants in the switcher by name.",
      }),
      manageTenantsLabel: t({
        id: "shell.manage-tenants-label",
        message: "Manage tenants",
        comment:
          "Link at the end of the switcher that opens the page listing the organization's tenants.",
      }),
      scopeChangedAnnouncement: (tenant) =>
        t({
          id: "shell.scope-changed-announcement",
          message: `Switched to tenant ${{ tenant }}`,
          comment:
            "Announced to screen readers after the person picks another tenant.",
        }),
      attentionName: (label, count) =>
        t({
          id: "shell.attention-name",
          message: `${{ label }}, ${{ count: format.number(count) }} quarantined`,
          comment:
            "Accessible name of a menu link that carries a count of quarantined packages, for example Governance, 3 quarantined.",
        }),
      attentionLabel: t({
        id: "shell.attention-label",
        message: "quarantined",
        comment:
          "Read right after a menu count of quarantined packages, for example 5 quarantined. Lowercase, no number.",
      }),
      countOverflow: () =>
        t({
          id: "shell.count-overflow",
          message: `${{ max: format.number(999) }}+`,
          comment:
            "Menu count shown when it is too large to fit, for example 999+. The exact number is in a tooltip.",
        }),
      countExact: (value) => format.number(value),
    }),
    [t, format],
  );
}
