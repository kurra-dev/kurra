import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import type { Me } from "../lib/types";
import type { Organization, Tenant } from "../lib/types-shell";
import { buildScope, landingAfterSwitch, pickTenantForOrg } from "./scope";

// Building the menu resolves its labels against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [],
  tenant: {
    id: "t1",
    name: "platform-team",
    slug: "platform-team",
    max_upstreams: 5,
  },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
};
const org = (id: string, name: string): Organization => ({
  id,
  name,
  max_tenants: 3,
  max_members: 0,
  created_at: "",
});
const tenant = (id: string, slug: string, orgId = "o1"): Tenant => ({
  id,
  organization_id: orgId,
  name: slug,
  slug,
  max_upstreams: 5,
  created_at: "",
});

describe("buildScope", () => {
  it("shows the session's own scope before the lists load", () => {
    const scope = buildScope(me, undefined, undefined, undefined);
    expect(scope.organization).toEqual({ id: "o1", name: "Acme Corp" });
    expect(scope.tenant).toEqual({ id: "t1", name: "platform-team" });
    expect(scope.organizations).toEqual([{ id: "o1", name: "Acme Corp" }]);
    expect(scope.tenants).toEqual([{ id: "t1", name: "platform-team" }]);
  });

  it("lists every Organization and Tenant, in the API's order", () => {
    const scope = buildScope(
      me,
      [org("o1", "Acme Corp"), org("o2", "Globex")],
      [tenant("t1", "platform-team"), tenant("t2", "data-eng")],
      "/dashboard/organization/tenants",
    );
    expect(scope.organizations?.map((o) => o.name)).toEqual([
      "Acme Corp",
      "Globex",
    ]);
    expect(scope.tenants.map((t) => t.name)).toEqual([
      "platform-team",
      "data-eng",
    ]);
    expect(scope.manageHref).toBe("/dashboard/organization/tenants");
  });

  it("always contains the current Tenant, even when the list omits it", () => {
    const scope = buildScope(me, [], [tenant("t2", "data-eng")], undefined);
    expect(scope.tenants.map((t) => t.id)).toEqual(["t1", "t2"]);
  });
});

describe("pickTenantForOrg", () => {
  it("keeps the person's place: the Tenant with the same slug", () => {
    const tenants = [
      tenant("a", "x", "o2"),
      tenant("t9", "platform-team", "o2"),
    ];
    expect(pickTenantForOrg(tenants, "platform-team")?.id).toBe("t9");
  });
  it("else the first", () => {
    expect(
      pickTenantForOrg([tenant("a", "x", "o2")], "platform-team")?.id,
    ).toBe("a");
  });
  it("undefined when the person has no Tenant there", () => {
    expect(pickTenantForOrg([], "platform-team")).toBeUndefined();
  });
});

describe("landingAfterSwitch (SHL-16)", () => {
  const base = {
    currentUrl: "/dashboard/compliance/blocked?x=1",
    searchUrl: "/dashboard/packages",
  };
  it("stays on the page when the new scope's menu still has it", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["governance:read"],
        currentId: "compliance.blocked",
      }),
    ).toBe(base.currentUrl);
  });
  it("stays on Organization settings when the new scope's role still reads them", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["org_settings:read"],
        currentId: "organization.settings",
        currentUrl: "/dashboard/organization/settings",
      }),
    ).toBe("/dashboard/organization/settings");
  });
  it("lands on the section's first sub-link that has a page when the page is gone", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["org_tenants:read", "org_memberships:read"],
        currentId: "organization.settings",
        currentUrl: "/dashboard/organization/settings",
      }),
    ).toBe("/dashboard/organization/members");
  });
  it("never lands on an entry that has no page yet", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["entitlements:read"],
        currentId: "organization.settings",
        currentUrl: "/dashboard/organization/settings",
      }),
    ).toBe(base.searchUrl);
  });
  it("lands on Tenants when that is the section's first page the person can open", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["org_tenants:read"],
        currentId: "organization.settings",
        currentUrl: "/dashboard/organization/settings",
      }),
    ).toBe("/dashboard/organization/tenants");
  });
  it("falls back to another section, then Search", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: ["registries:read"],
        currentId: "compliance.blocked",
      }),
    ).toBe("/dashboard/registry/mirrors");
    expect(
      landingAfterSwitch({
        ...base,
        permissions: [],
        currentId: "compliance.blocked",
      }),
    ).toBe("/dashboard/packages");
  });
  it("keeps Search (and unknown pages) where they are", () => {
    expect(
      landingAfterSwitch({
        ...base,
        permissions: [],
        currentId: "search",
        currentUrl: "/dashboard/packages?q=x",
      }),
    ).toBe("/dashboard/packages?q=x");
    expect(
      landingAfterSwitch({ ...base, permissions: [], currentId: null }),
    ).toBe(base.currentUrl);
  });
});
