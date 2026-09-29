import type {
  CommandAction,
  CommandDestination,
  CommandPackage,
} from "./command-palette.types";

// The console's real destinations: five sections and their sub-links.
export const destinations: readonly CommandDestination[] = [
  {
    id: "search",
    label: "Search",
    href: "/search",
    icon: "section-search",
    chain: "g s",
  },
  {
    id: "registry",
    label: "Registry",
    href: "/registry/upstreams",
    icon: "section-registry",
    chain: "g r",
  },
  {
    id: "access",
    label: "Access",
    href: "/access/tokens",
    icon: "section-access",
    chain: "g a",
  },
  {
    id: "compliance",
    label: "Compliance",
    href: "/compliance/governance",
    icon: "section-compliance",
    chain: "g c",
  },
  {
    id: "organization",
    label: "Organization",
    href: "/organization/settings",
    icon: "section-organization",
    chain: "g o",
  },
  {
    id: "upstreams",
    label: "Upstreams",
    context: "Registry",
    href: "/registry/upstreams",
    icon: "section-registry",
  },
  {
    id: "credentials",
    label: "Credentials",
    context: "Registry",
    href: "/registry/credentials",
    icon: "section-registry",
  },
  {
    id: "members",
    label: "Members",
    context: "Access",
    href: "/access/members",
    icon: "section-access",
  },
  {
    id: "tokens",
    label: "Tokens",
    context: "Access",
    href: "/access/tokens",
    icon: "section-access",
  },
  {
    id: "governance",
    label: "Governance",
    context: "Compliance",
    href: "/compliance/governance",
    icon: "section-compliance",
  },
];

export const recent: readonly CommandDestination[] = [
  destinations.find((d) => d.id === "tokens")!,
  destinations.find((d) => d.id === "governance")!,
];

export const actions: readonly CommandAction[] = [
  {
    id: "add-upstream",
    label: "Add upstream",
    context: "Registry",
    href: "/registry/upstreams/new",
  },
  {
    id: "create-token",
    label: "Create token",
    context: "Access",
    href: "/access/tokens/new",
  },
  {
    id: "invite-member",
    label: "Invite member",
    context: "Access",
    href: "/access/members/invite",
    unavailable: { reason: "Requires members:write" },
  },
];

export const lodashPackages: readonly CommandPackage[] = [
  {
    id: "npm:lodash-es@4.17.22",
    name: "lodash-es",
    version: "4.17.22",
    ecosystem: "npm",
    verdict: "allowed",
    href: "/search/npm/lodash-es",
  },
  {
    id: "npm:lodash@4.17.21",
    name: "lodash",
    version: "4.17.21",
    ecosystem: "npm",
    verdict: "quarantined",
    href: "/search/npm/lodash",
  },
  {
    id: "go:github.com/sirupsen/logrus@v1.9.3",
    name: "github.com/sirupsen/logrus",
    version: "v1.9.3",
    ecosystem: "go",
    verdict: "allowed",
    href: "/search/go/logrus",
  },
];
