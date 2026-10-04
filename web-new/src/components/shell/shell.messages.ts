import { numberFormat, pluralRules } from "@/lib/i18n";

import type { ShellMessages } from "./shell.types";

const exact = numberFormat();
const plural = pluralRules();

export const shellMessages: ShellMessages = {
  skipLinkLabel: "Skip to main content",
  primaryNavLabel: "Primary",
  searchLabel: "Search",
  menuButtonLabel: "Open menu",
  drawerTitle: "Menu",
  closeMenuLabel: "Close menu",
  collapseMenuLabel: "Collapse menu",
  collapseHint: "collapse",
  expandMenuLabel: "Expand menu",
  docsLabel: "Docs",
  helpLabel: "Help",
  accountMenuLabel: "Account menu",
  scopeName: (organization, tenant) =>
    `Organization ${organization}, Tenant ${tenant}`,
  scopeListLabel: "Tenants",
  scopeTitle: "Switch scope",
  organizationHeading: "Organization",
  tenantHeading: "Tenant",
  filterTenantsLabel: "Filter Tenants",
  manageTenantsLabel: "Manage tenants",
  scopeChangedAnnouncement: (tenant) => `Switched to Tenant ${tenant}`,
  attentionName: (label, count) =>
    `${label}, ${exact.format(count)} ${plural.select(count) === "one" ? "needs" : "need"} review`,
  countOverflow: () => "999+",
  countExact: (value) => exact.format(value),
};
