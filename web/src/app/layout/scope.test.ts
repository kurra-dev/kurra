import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import type { Me } from "../lib/types";
import type { Tenant } from "../lib/types-shell";
import { buildScope, landingAfterSwitch } from "./scope";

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
  },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
};
const tenant = (id: string, slug: string): Tenant => ({
  id,
  organization_id: "o1",
  name: slug,
  slug,
  created_at: "",
});

const NO_TENANT = "No tenant";

// An organization session: an organization role, no tenant.
const orgSession: Me = { ...me, tenant: null, role: null, org_role: "owner" };

describe("buildScope", () => {
  it("shows the session's own scope before the list loads", () => {
    const scope = buildScope(me, undefined, undefined, NO_TENANT);
    expect(scope.organization).toEqual({ id: "o1", name: "Acme Corp" });
    expect(scope.tenant).toEqual({ id: "t1", name: "platform-team" });
    expect(scope.tenants).toEqual([{ id: "t1", name: "platform-team" }]);
  });

  it("has no Organization list: a session belongs to one Organization", () => {
    expect(
      buildScope(me, [], undefined, NO_TENANT).organizations,
    ).toBeUndefined();
  });

  it("lists every Tenant, in the API's order", () => {
    const scope = buildScope(
      me,
      [tenant("t1", "platform-team"), tenant("t2", "data-eng")],
      "/dashboard/organization/tenants",
      NO_TENANT,
    );
    expect(scope.tenants.map((t) => t.name)).toEqual([
      "platform-team",
      "data-eng",
    ]);
    expect(scope.manageHref).toBe("/dashboard/organization/tenants");
  });

  it("always contains the current Tenant, even when the list omits it", () => {
    const scope = buildScope(
      me,
      [tenant("t2", "data-eng")],
      undefined,
      NO_TENANT,
    );
    expect(scope.tenants.map((t) => t.id)).toEqual(["t1", "t2"]);
  });

  it("shows No tenant for an organization session, with the caller's tenants to switch into and none checked", () => {
    const scope = buildScope(
      orgSession,
      [tenant("t1", "platform-team"), tenant("t2", "data-eng")],
      "/dashboard/organization/tenants",
      NO_TENANT,
    );
    expect(scope.organization).toEqual({ id: "o1", name: "Acme Corp" });
    expect(scope.tenant).toEqual({ id: "", name: NO_TENANT });
    expect(scope.tenants.map((t) => t.id)).toEqual(["t1", "t2"]);
    expect(scope.tenants.some((t) => t.id === scope.tenant.id)).toBe(false);
    expect(scope.manageHref).toBe("/dashboard/organization/tenants");
  });

  it("lists no tenant for an organization session before the list loads", () => {
    const scope = buildScope(orgSession, undefined, undefined, NO_TENANT);
    expect(scope.tenant.name).toBe(NO_TENANT);
    expect(scope.tenants).toEqual([]);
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
