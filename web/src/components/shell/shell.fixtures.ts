import type {
  ShellAccountData,
  ShellScopeData,
  ShellSectionData,
} from "./shell.types";

// The console's own sections and tab labels (specimen menu).
export const fixtureSections: readonly ShellSectionData[] = [
  {
    id: "registry",
    label: "Registry",
    icon: "section-registry",
    items: [
      {
        id: "registry.upstreams",
        label: "Upstreams",
        href: "#registry/upstreams",
        count: 12,
      },
      {
        id: "registry.credentials",
        label: "Credentials",
        href: "#registry/credentials",
        count: 9,
      },
      { id: "registry.access", label: "Access", href: "#registry/access" },
    ],
  },
  {
    id: "access",
    label: "Access",
    icon: "section-access",
    items: [
      {
        id: "access.members",
        label: "Members",
        href: "#access/members",
        count: 24,
      },
      {
        id: "access.tokens",
        label: "Tokens",
        href: "#access/tokens",
        count: 8,
      },
      {
        id: "access.permissions",
        label: "Permissions",
        href: "#access/permissions",
      },
      { id: "access.roles", label: "Roles", href: "#access/roles" },
    ],
  },
  {
    id: "compliance",
    label: "Compliance",
    icon: "section-compliance",
    items: [
      {
        id: "governance",
        label: "Governance",
        href: "#compliance/governance",
        attention: { count: 5 },
      },
      {
        id: "compliance.advisories",
        label: "Security advisories",
        href: "#compliance/advisories",
      },
      {
        id: "compliance.policies",
        label: "Policies",
        href: "#compliance/policies",
      },
    ],
  },
  {
    id: "organization",
    label: "Organization",
    icon: "section-organization",
    items: [
      {
        id: "organization.settings",
        label: "Settings",
        href: "#organization/settings",
      },
      {
        id: "organization.tenants",
        label: "Tenants",
        href: "#organization/tenants",
        count: 4,
      },
      {
        id: "organization.activity",
        label: "Activity",
        href: "#organization/activity",
      },
      {
        id: "organization.usage",
        label: "Usage & entitlements",
        href: "#organization/usage",
      },
    ],
  },
];

/** A person without `governance:read`: the consumer sets `hidden` on Compliance (SHL-08). */
export const fixtureSectionsNoCompliance: readonly ShellSectionData[] =
  fixtureSections.map((s) =>
    s.id === "compliance" ? { ...s, hidden: true } : s,
  );

export const fixtureScope: ShellScopeData = {
  organization: { id: "acme", name: "Acme Corp" },
  tenant: { id: "platform-team", name: "platform-team" },
  tenants: [
    { id: "platform-team", name: "platform-team" },
    { id: "data-eng", name: "data-eng" },
    { id: "security", name: "security" },
  ],
  organizations: [
    { id: "acme", name: "Acme Corp" },
    { id: "acme-labs", name: "Acme Labs" },
  ],
  manageHref: "#organization/tenants",
};

export const fixtureAccount: ShellAccountData = {
  name: "Ada Voss",
  items: [
    { id: "account", label: "Account", icon: "settings", href: "#account" },
    { id: "billing", label: "Billing", icon: "billing", href: "#billing" },
    {
      id: "sign-out",
      label: "Sign out",
      icon: "sign-out",
      separatorBefore: true,
    },
  ],
};
