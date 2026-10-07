import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import type { Entitlements } from "../lib/types-shell";
import {
  NAV_ITEMS,
  NAV_SECTIONS,
  SEARCH_ITEM,
  buildSections,
  currentNavId,
  hrefFor,
  linkFor,
  linkForId,
  isLocked,
  keywordsOf,
  labelOf,
  lockedReason,
  searchHref,
  visibleItems,
} from "./nav";

// The menu resolves its labels against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

// The organization keys of each organization role (tenant roles hold none).
const VIEWER_KEYS = [
  "organizations:read",
  "org_tenants:read",
  "org_settings:read",
  "entitlements:read",
];
const AUDITOR_KEYS = [
  ...VIEWER_KEYS,
  "org_memberships:read",
  "sso_connections:read",
  "network_allowlist:read",
  "workload_identity:read",
  "org_audit:read",
  "org_jobs:read",
];
const OWNER_KEYS = [
  ...AUDITOR_KEYS,
  "org_jobs:write",
  "organizations:write",
  "org_tenants:write",
  "org_settings:write",
  "org_memberships:write",
];
const TENANT_READ_KEYS = [
  "registries:read",
  "credentials:read",
  "bucket:read",
  "users:read",
  "tokens:read",
  "service_principals:read",
  "roles:read",
];
const ALL = ["governance:read", ...TENANT_READ_KEYS, ...OWNER_KEYS];
const licensed = (over: Partial<Entitlements> = {}): Entitlements => ({
  max_tenants: 5,
  max_upstreams: 10,
  sso: true,
  advanced_rbac: true,
  artifact_governance: true,
  sbom: true,
  custom_roles: true,
  typosquat_detection: true,
  minimum_age: true,
  advisory_quarantine: true,
  osv_proactive_sync: true,
  private_registry: true,
  distributed_runtime: true,
  slsa_provenance: true,
  private_network_allowlist: true,
  audit_export: true,
  workload_identity: true,
  hosted_registry: true,
  ...over,
});

// What the shell renders (SHL-08): hidden items and sections removed, and a section left empty.
const visibleSections = (sections: ReturnType<typeof buildSections>) =>
  sections
    .filter((s) => !s.hidden)
    .map((s) => ({ ...s, items: s.items.filter((i) => !i.hidden) }))
    .filter((s) => s.items.length > 0);

const labels = (sections: ReturnType<typeof buildSections>) =>
  visibleSections(sections).map((s) => [s.label, s.items.map((i) => i.label)]);

describe("nav table", () => {
  it("has the four sections and the console's own sub-links, in order", () => {
    expect(labels(buildSections({ permissions: ALL }, {}))).toEqual([
      [
        "Registry",
        ["Mirrors", "Hosted", "Upstream credentials", "Object storage"],
      ],
      ["Access", ["Members", "Tokens", "Service principals", "Roles"]],
      [
        "Compliance",
        ["Governance", "Security advisories", "Blocked packages", "Policies"],
      ],
      [
        "Organization",
        [
          "Settings",
          "Organization members",
          "Tenants",
          "Activity",
          "Blocked packages",
          "Background jobs",
          "Usage and plan",
        ],
      ],
    ]);
  });

  it("gives every item a label and keywords that name its own page, with no retired terms", () => {
    const retired = /proxy|virtual|isolat|review|approve|entitlement|scan/i;
    for (const item of [...NAV_ITEMS, SEARCH_ITEM]) {
      expect(labelOf(item.label)).not.toMatch(retired);
      expect(keywordsOf(item).join(" ")).not.toMatch(retired);
    }
    expect(NAV_SECTIONS.map((s) => labelOf(s.label))).toEqual([
      "Registry",
      "Access",
      "Compliance",
      "Organization",
    ]);
    expect(
      keywordsOf(NAV_ITEMS.find((i) => i.id === "governance") ?? {}),
    ).toEqual(["quarantine", "block", "allow", "manual decision"]);
  });

  it("links only to pages that exist: an item that is not implemented has no link", () => {
    const tokens = NAV_ITEMS.find((i) => i.id === "access.tokens");
    expect(tokens?.implemented).toBe(false);
    expect(tokens && linkFor(tokens)).toBeUndefined();
    expect(linkForId("access.tokens")).toBeUndefined();
    expect(linkForId("access.members")).toBe("/dashboard/access/users");
    expect(linkForId("no-such-item")).toBeUndefined();
    const members = NAV_ITEMS.find((i) => i.id === "access.members");
    expect(members && hrefFor(members)).toBe("/dashboard/access/users");
    expect(hrefFor({ path: "/registry/mirrors" })).toBe(
      "/dashboard/registry/mirrors",
    );
    // Search and Activity are the destinations in the new app today.
    expect(searchHref).toBe("/dashboard/packages");
    expect(NAV_ITEMS.filter((i) => i.implemented).map((i) => i.id)).toEqual([
      "registry.mirrors",
      "registry.hosted",
      "registry.credentials",
      "registry.storage",
      "access.members",
      "access.service-principals",
      "access.roles",
      "governance",
      "compliance.advisories",
      "compliance.blocked",
      "compliance.policies",
      "organization.settings",
      "organization.members",
      "organization.tenants",
      "organization.activity",
      "organization.blocked",
      "organization.jobs",
    ]);
    expect(linkForId("organization.settings")).toBe(
      "/dashboard/organization/settings",
    );
    const orgMembers = NAV_ITEMS.find((i) => i.id === "organization.members");
    expect(orgMembers && hrefFor(orgMembers)).toBe(
      "/dashboard/organization/members",
    );
    expect(linkForId("organization.tenants")).toBe(
      "/dashboard/organization/tenants",
    );
  });

  it("shows an item with no page as unavailable, never current and out of the palette", () => {
    const sections = buildSections({ permissions: ALL }, {});
    const items = sections.flatMap((s) => s.items);
    const unavailable = items.filter((i) => i.unavailable !== undefined);
    expect(unavailable.map((i) => i.id)).toEqual(
      NAV_ITEMS.filter((i) => !i.implemented).map((i) => i.id),
    );
    for (const item of unavailable)
      expect(item.unavailable).toBe("Not available yet");
    expect(
      items
        .filter((i) => i.unavailable === undefined)
        .every((i) => i.href.startsWith("/dashboard/")),
    ).toBe(true);
    expect(visibleItems({ permissions: ALL }).map((i) => i.id)).not.toContain(
      "access.tokens",
    );
    expect(currentNavId("/access/tokens")).toBeNull();
    expect(currentNavId("/access/users")).toBe("access.members");
  });

  it("has unique ids and unique paths", () => {
    expect(new Set(NAV_ITEMS.map((i) => i.id)).size).toBe(NAV_ITEMS.length);
    expect(new Set(NAV_ITEMS.map((i) => i.path)).size).toBe(NAV_ITEMS.length);
  });
});

describe("permission gating (SHL-08)", () => {
  it("hides Compliance without governance:read", () => {
    const perms = ALL.filter((p) => p !== "governance:read");
    expect(
      labels(buildSections({ permissions: perms }, {})).map((s) => s[0]),
    ).toEqual(["Registry", "Access", "Organization"]);
  });

  const orgItems = (permissions: string[]) =>
    visibleSections(buildSections({ permissions }, {}))
      .find((s) => s.id === "organization")
      ?.items.map((i) => i.label);

  it("hides the whole Organization section from a tenant admin with no organization role", () => {
    const tenantAdmin = ["governance:read", ...TENANT_READ_KEYS, "users:write"];
    expect(orgItems(tenantAdmin)).toBeUndefined();
    expect(
      labels(buildSections({ permissions: tenantAdmin }, {})).map((s) => s[0]),
    ).toEqual(["Registry", "Access", "Compliance"]);
  });

  it("shows each organization role the pages its keys open", () => {
    // org_settings:read is held by every organization role, so each sees the (read-only) Settings page.
    expect(orgItems(VIEWER_KEYS)).toEqual([
      "Settings",
      "Tenants",
      "Usage and plan",
    ]);
    expect(orgItems(AUDITOR_KEYS)).toEqual([
      "Settings",
      "Organization members",
      "Tenants",
      "Activity",
      "Background jobs",
      "Usage and plan",
    ]);
    expect(orgItems(OWNER_KEYS)).toEqual([
      "Settings",
      "Organization members",
      "Tenants",
      "Activity",
      "Background jobs",
      "Usage and plan",
    ]);
  });

  it("shows Service principals only with service_principals:read", () => {
    const accessItems = (permissions: string[]) =>
      visibleSections(buildSections({ permissions }, {}))
        .find((s) => s.id === "access")
        ?.items.map((i) => i.id);
    expect(accessItems(["users:read"])).not.toContain(
      "access.service-principals",
    );
    expect(accessItems(["service_principals:read"])).toContain(
      "access.service-principals",
    );
    const item = NAV_ITEMS.find((i) => i.id === "access.service-principals");
    expect(item && hrefFor(item)).toBe("/dashboard/access/service-principals");
  });

  it("hides every tenant page whose read key is missing", () => {
    const ids = (permissions: string[]) =>
      visibleSections(buildSections({ permissions }, {})).flatMap((s) =>
        s.items.map((i) => i.id),
      );
    expect(ids(["registries:read"])).toEqual([
      "registry.mirrors",
      "registry.hosted",
    ]);
    expect(ids(["credentials:read", "tokens:read"])).toEqual([
      "registry.credentials",
      "access.tokens",
    ]);
    expect(ids(["users:read", "roles:read"])).toEqual([
      "access.members",
      "access.roles",
    ]);
  });

  it("hides Registry and Access when no key opens any of their pages", () => {
    expect(
      labels(buildSections({ permissions: ["governance:read"] }, {})).map(
        (s) => s[0],
      ),
    ).toEqual(["Compliance"]);
  });

  it("gives every sub-link a permission, so none shows to a person who cannot open it", () => {
    expect(NAV_ITEMS.filter((i) => !i.permission).map((i) => i.id)).toEqual([]);
  });

  it("visibleItems follows the same gate", () => {
    expect(visibleItems({ permissions: [] }).map((i) => i.id)).not.toContain(
      "governance",
    );
    expect(visibleItems({ permissions: ALL }).map((i) => i.id)).toContain(
      "organization.members",
    );
  });
});

describe("entitlement locked state", () => {
  const governance = NAV_ITEMS.find((i) => i.id === "governance");
  const members = NAV_ITEMS.find((i) => i.id === "access.members");

  it("is unknown (not locked) while entitlements load", () => {
    expect(governance && isLocked(governance, { permissions: ALL })).toBe(
      false,
    );
  });

  it("locks an item whose entitlement is off, and only that item", () => {
    const access = {
      permissions: ALL,
      entitlements: licensed({ artifact_governance: false }),
    };
    expect(governance && isLocked(governance, access)).toBe(true);
    expect(members && isLocked(members, access)).toBe(false);
  });

  it("marks Hosted locked on a plan without hosted registries, and Mirrors never", () => {
    const hosted = NAV_ITEMS.find((i) => i.id === "registry.hosted");
    const mirrors = NAV_ITEMS.find((i) => i.id === "registry.mirrors");
    const access = {
      permissions: ALL,
      entitlements: licensed({ hosted_registry: false }),
    };
    expect(hosted && isLocked(hosted, access)).toBe(true);
    expect(hosted && lockedReason(hosted)).toBe(
      "Hosted registries require the Enterprise plan.",
    );
    expect(mirrors && isLocked(mirrors, access)).toBe(false);
  });

  it("does not hide a locked item", () => {
    const sections = buildSections(
      {
        permissions: ALL,
        entitlements: licensed({ artifact_governance: false }),
      },
      {},
    );
    expect(labels(sections)[2]?.[1]).toContain("Governance");
  });
});

describe("counts (SHL-06, SHL-20)", () => {
  const item = (id: string) =>
    buildSections(
      { permissions: ALL },
      { members: 24, governance: 5, tenants: 0 },
    )
      .flatMap((s) => s.items)
      .find((i) => i.id === id);

  it("puts a known count on its item and omits an unknown one", () => {
    expect(item("access.members")?.count).toBe(24);
    expect(item("access.tokens")).not.toHaveProperty("count");
  });

  it("gives Governance the attention count, not a plain count", () => {
    expect(item("governance")?.attention).toEqual({ count: 5 });
    expect(item("governance")).not.toHaveProperty("count");
  });

  it("gives no attention for zero or unknown Governance", () => {
    const none = buildSections({ permissions: ALL }, { governance: 0 })
      .flatMap((s) => s.items)
      .find((i) => i.id === "governance");
    expect(none).not.toHaveProperty("attention");
  });
});

describe("active state", () => {
  it("Search for /packages", () => {
    expect(currentNavId("/packages")).toBe("search");
  });
  it("the item whose path is the longest prefix", () => {
    expect(currentNavId("/access/rbac")).toBeNull();
    expect(currentNavId("/access/rbac/roles/abc")).toBe("access.roles");
    expect(currentNavId("/organization/members/m1")).toBe(
      "organization.members",
    );
    expect(currentNavId("/organization/tenants")).toBe("organization.tenants");
    expect(currentNavId("/compliance/governance")).toBe("governance");
  });
  it("nothing for a page outside the menu", () => {
    expect(currentNavId("/account/general")).toBeNull();
    expect(currentNavId("/packagesx")).toBeNull();
  });
});
