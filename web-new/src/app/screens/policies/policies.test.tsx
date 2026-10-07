import { i18n } from "@lingui/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { SettingsMap } from "../../lib/types-policies";
import { Policies } from "./policies";
import type { PoliciesSearch } from "./policies-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "governance:read",
    "settings:read",
    "settings:write",
    "org_settings:read",
    "org_settings:write",
    "org_tenants:read",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  login: "ada",
  name: "Ada",
};

const viewer: Me = {
  ...admin,
  role: "viewer",
  permissions: ["governance:read", "settings:read"],
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

interface World {
  tenantSettings?: SettingsMap;
  otherTenantSettings?: SettingsMap;
  orgSettings?: SettingsMap;
  advisoryEntitled?: boolean;
  minAgeEntitled?: boolean;
  /** The server's per-field messages for a rejected write. */
  putDetails?: { field: string; message: string }[];
  tenantsStatus?: number;
  putStatus?: number;
  /** Answer `?include=own` like a current server ({effective, own}); otherwise like an older one (flat merged map). */
  ownField?: boolean;
}

function stubApi(world: World = {}) {
  const state = {
    tenant: world.tenantSettings ?? {},
    org: world.orgSettings ?? {},
  };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const p = new URL(input, "http://x").pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/organizations/o1/tenants") {
      if (world.tenantsStatus)
        return json(
          { error: { code: "internal", message: "boom" } },
          world.tenantsStatus,
        );
      return json({
        data: [
          {
            id: "t1",
            organization_id: "o1",
            name: "platform-team",
            slug: "p",
            settings: state.tenant,
          },
          {
            id: "t2",
            organization_id: "o1",
            name: "data-eng",
            slug: "d",
            settings: world.otherTenantSettings ?? {},
          },
        ],
      });
    }
    if (p === "/api/v1/organizations/o1/settings") {
      if (method === "PUT" || method === "PATCH") {
        if (world.putStatus)
          return json(
            { error: { code: "forbidden", message: "owners only" } },
            world.putStatus,
          );
        const body = JSON.parse(String(init?.body)).settings;
        if (method === "PUT") {
          state.org = body;
          return new Response(null, { status: 204 });
        }
        // PATCH merges: a null value removes the key.
        const merged: Record<string, unknown> = { ...state.org };
        for (const [k, v] of Object.entries(body))
          if (v === null) delete merged[k];
          else merged[k] = v;
        state.org = merged;
        return json(merged);
      }
      return json(state.org);
    }
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({
        advisory_quarantine: world.advisoryEntitled ?? true,
        minimum_age: world.minAgeEntitled ?? true,
      });
    if (p === "/api/v1/tenants/t1/settings") {
      if (method === "PUT") {
        if (world.putStatus)
          return json(
            {
              error: {
                code: "validation_error",
                message: "invalid",
                details: world.putDetails ?? [
                  {
                    field: "x",
                    message:
                      "must be at least high: your organization requires it",
                  },
                ],
              },
            },
            world.putStatus,
          );
        state.tenant = JSON.parse(String(init?.body)).settings;
        return new Response(null, { status: 204 });
      }
      if (
        world.ownField &&
        new URL(input, "http://x").searchParams.get("include") === "own"
      )
        return json({
          effective: { ...state.tenant, ...state.org },
          own: state.tenant,
        });
      return json({ ...state.tenant, ...state.org });
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

/** The settings bodies sent to PATCH /organizations/o1/settings. */
const orgPatches = (fn: ReturnType<typeof stubApi>) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname ===
          "/api/v1/organizations/o1/settings" &&
        (init as RequestInit | undefined)?.method === "PATCH",
    )
    .map(([, init]) => JSON.parse(String((init as RequestInit).body)).settings);

const puts = (fn: ReturnType<typeof stubApi>, path: string) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname === path &&
        (init as RequestInit | undefined)?.method === "PUT",
    )
    .map(([, init]) => JSON.parse(String((init as RequestInit).body)).settings);

function renderPolicies(
  me: Me = admin,
  search: PoliciesSearch = {},
  onSearchChange: (p: Partial<PoliciesSearch>) => void = () => undefined,
  locale?: string,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <Policies search={search} onSearchChange={onSearchChange} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true, ...(locale ? { locale } : {}) },
  );
}

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => vi.unstubAllGlobals());

const row = (label: string) => {
  const el = document.querySelector(`[data-setting]`);
  void el;
  return screen
    .getAllByText(label, { exact: true })
    .map((n) => n.closest("[data-setting]") as HTMLElement | null)
    .find((n) => n !== null)!;
};

describe("Policies (tenant level)", () => {
  it("renders the groups with their sources and the organization's values", async () => {
    stubApi({
      orgSettings: { npm_advisory_quarantine_severity: "moderate" },
      tenantSettings: { disabled_ecosystems: ["go"] },
    });
    renderPolicies();
    expect(
      await screen.findByRole("heading", { name: /npm advisories/ }),
    ).toBeTruthy();
    expect(screen.getByRole("heading", { name: /OSV\.dev/ })).toBeTruthy();
    expect(
      screen.getByRole("heading", { name: "Ecosystem access" }),
    ).toBeTruthy();
    expect(row("Go access").getAttribute("data-setting-kind")).toBe(
      "overridden",
    );
    expect(row("npm access").getAttribute("data-setting-kind")).toBe(
      "inherited",
    );
    expect(
      screen.getByText(/The organization sets a minimum of Moderate/),
    ).toBeTruthy();
  });

  it("saves an override with both thresholds written, without a confirmation (it tightens)", async () => {
    const fn = stubApi({ tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /npm advisories/ });
    const r = row("npm: advisory check");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      keep: 1,
      npm_advisory_quarantine_enabled: true,
      npm_advisory_quarantine_severity: "high",
      npm_advisory_block_severity: "critical",
    });
    expect(await screen.findByText("Settings saved")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("asks before a weaker policy is saved; cancel keeps the draft and sends nothing, confirm sends it", async () => {
    const fn = stubApi({
      tenantSettings: { npm_advisory_quarantine_enabled: true },
    });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /npm advisories/ });
    const r = row("npm: advisory check");
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("Save looser settings?")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: /Cancel/ }));
    expect(
      await screen.findByText("Not saved. Your changes are still here."),
    ).toBeTruthy();
    expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(0);

    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const again = await screen.findByRole("alertdialog");
    await user.click(
      within(again).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      npm_advisory_quarantine_enabled: false,
    });
  });

  it("resets an override at once with an Undo that restores it", async () => {
    const fn = stubApi({
      tenantSettings: { disabled_ecosystems: ["go"], keep: 1 },
    });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /npm advisories/ });
    await user.click(
      within(row("Go access")).getByRole("button", { name: /Reset/ }),
    );
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toEqual([{ keep: 1 }]),
    );
    await user.click(await screen.findByRole("button", { name: "Undo" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")[1]).toEqual({
        disabled_ecosystems: ["go"],
        keep: 1,
      }),
    );
  });

  it("shows the server's message when a save is rejected, and keeps the draft", async () => {
    stubApi({ putStatus: 422 });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /npm advisories/ });
    const r = row("PyPI access");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText(
        /must be at least high: your organization requires it/,
      ),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("is read-only for a role without settings:write", async () => {
    stubApi();
    renderPolicies(viewer);
    await screen.findByRole("heading", { name: /npm advisories/ });
    expect(screen.queryByRole("radio", { name: "Organization" })).toBeNull();
    const override = within(row("npm access")).getByRole("button", {
      name: /Override/,
    });
    expect(override.getAttribute("aria-disabled")).toBe("true");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("lets a role with settings:write but not org_tenants:read edit, from the server's own map", async () => {
    const fn = stubApi({
      ownField: true,
      orgSettings: { npm_advisory_quarantine_severity: "moderate" },
      tenantSettings: { keep: 1 },
    });
    const { user } = renderPolicies({
      ...admin,
      permissions: ["governance:read", "settings:read", "settings:write"],
    });
    await screen.findByRole("heading", { name: /npm advisories/ });
    expect(
      fn.mock.calls.some(
        ([u]) => String(u) === "/api/v1/tenants/t1/settings?include=own",
      ),
    ).toBe(true);
    expect(
      fn.mock.calls.some(
        ([u]) =>
          new URL(String(u), "http://x").pathname ===
          "/api/v1/organizations/o1/tenants",
      ),
    ).toBe(false);
    const r = row("npm: advisory check");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    // Only the tenant's own keys plus the edit: nothing inherited from the organization is copied in.
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      keep: 1,
      npm_advisory_quarantine_enabled: true,
      npm_advisory_quarantine_severity: "high",
      npm_advisory_block_severity: "critical",
    });
  });

  it("stays read-only on an older server when the raw map is not readable (no own field, no org_tenants:read)", async () => {
    stubApi({ tenantSettings: { keep: 1 } });
    renderPolicies({
      ...admin,
      permissions: ["governance:read", "settings:read", "settings:write"],
    });
    await screen.findByRole("heading", { name: /npm advisories/ });
    expect(screen.getAllByText(/can't be read/).length).toBeGreaterThan(0);
    expect(
      within(row("npm access"))
        .getByRole("button", { name: /Override/ })
        .getAttribute("aria-disabled"),
    ).toBe("true");
  });

  it("explains a missing settings:read instead of loading", async () => {
    const fn = stubApi();
    renderPolicies({ ...viewer, permissions: ["governance:read"] });
    expect(
      await screen.findByText("You can't view these settings"),
    ).toBeTruthy();
    expect(fn).not.toHaveBeenCalledWith(
      expect.stringContaining("/settings"),
      expect.anything(),
    );
  });

  it("shows an error with a retry when the tenant list fails", async () => {
    stubApi({ tenantsStatus: 500 });
    renderPolicies();
    expect(
      await screen.findByText(/Couldn't load settings/, undefined, {
        timeout: 4000,
      }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("locks the vulnerability groups when the plan lacks the entitlement", async () => {
    stubApi({ advisoryEntitled: false });
    renderPolicies();
    expect(
      await screen.findByText("Advisory checks aren't in your plan"),
    ).toBeTruthy();
    expect(
      screen.queryByRole("heading", { name: /npm advisories/ }),
    ).toBeNull();
    expect(
      screen.getByRole("heading", { name: "Ecosystem access" }),
    ).toBeTruthy();
  });

  it("has no axe violations", async () => {
    stubApi({ orgSettings: { disabled_ecosystems: ["pypi"] } });
    const { container } = renderPolicies();
    await screen.findByRole("heading", { name: /npm advisories/ });
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Policies (organization level)", () => {
  it("offers the scope switch and puts the level in the URL", async () => {
    stubApi();
    const onSearch = vi.fn();
    const { user } = renderPolicies(admin, {}, onSearch);
    await screen.findByRole("heading", { name: /npm advisories/ });
    await user.click(screen.getByRole("radio", { name: "Organization" }));
    expect(onSearch).toHaveBeenCalledWith({ level: "organization" });
  });

  it("counts the tenants that set their own value, and confirms by organization name before saving", async () => {
    const fn = stubApi({
      otherTenantSettings: { disabled_ecosystems: ["go"] },
    });
    const { user } = renderPolicies(admin, { level: "organization" });
    await screen.findByRole("heading", { name: "Ecosystem access" });
    const r = row("Go access");
    expect(
      within(r).getByText(/Applies to 2 tenants, 1 override/),
    ).toBeTruthy();
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText("Save organization settings?"),
    ).toBeTruthy();
    expect(within(dialog).getByText(/apply to 2 tenants/)).toBeTruthy();
    await user.type(within(dialog).getByRole("textbox"), "Acme");
    await user.click(
      within(dialog).getByRole("button", { name: "Save for all tenants" }),
    );
    // Only the changed key is sent, as a PATCH: a save never overwrites what Settings saved.
    await waitFor(() => expect(orgPatches(fn)).toHaveLength(1));
    expect(orgPatches(fn)[0]).toEqual({ disabled_ecosystems: ["go"] });
    expect(puts(fn, "/api/v1/organizations/o1/settings")).toHaveLength(0);
  });

  it("falls back to the tenant level without org permissions", async () => {
    stubApi();
    renderPolicies(viewer, { level: "organization" });
    await screen.findByRole("heading", { name: /npm advisories/ });
    expect(screen.queryByRole("radio", { name: /Organization/ })).toBeNull();
  });
});

describe("Policies (minimum release age)", () => {
  const orgPolicy: SettingsMap = {
    min_age_days: 7,
    min_age_overrides: { npm: 30 },
    min_age_unknown_action: "block",
  };
  const tenantPuts = (fn: ReturnType<typeof stubApi>) =>
    puts(fn, "/api/v1/tenants/t1/settings");
  const ready = () =>
    screen.findByRole("heading", { name: "Minimum release age" });

  it("shows the group with the organization's values under each row, and its floor", async () => {
    stubApi({ orgSettings: orgPolicy });
    renderPolicies();
    await ready();
    const days = row("Minimum age");
    expect(days.getAttribute("data-setting-kind")).toBe("inherited");
    expect(
      within(days).getByText(/Your organization requires at least 7 days/),
    ).toBeTruthy();
    expect(within(days).getByText(/aren't covered/)).toBeTruthy();
    expect(
      within(days).getByText(/package listings, so tools pick an older one/),
    ).toBeTruthy();
    expect(
      row("Longer wait per ecosystem").querySelector(
        '[data-slot="settings-inheritance-org-value"]',
      )?.textContent,
    ).toMatch(/npm: 30 days/);
    expect(row("Unknown age").getAttribute("data-setting-kind")).toBe("locked");
    expect(
      within(row("Unknown age")).getByText(/Go and Composer report a time/),
    ).toBeTruthy();
    expect(row("Security fix bypass").getAttribute("data-setting-kind")).toBe(
      "inherited",
    );
  });

  it("saves a longer wait for the tenant without a confirmation and without copying the organization's values", async () => {
    const fn = stubApi({ orgSettings: orgPolicy, tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const r = row("Minimum age");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    const input = within(r).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "14");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({ keep: 1, min_age_days: 14 });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("refuses days below the organization's floor and sends nothing", async () => {
    const fn = stubApi({ orgSettings: orgPolicy });
    const { user } = renderPolicies();
    await ready();
    const r = row("Minimum age");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    const input = within(r).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "3");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText(
        "The minimum age can't be less than the organization's 7 days.",
      ),
    ).toBeTruthy();
    expect(tenantPuts(fn)).toHaveLength(0);
  });

  it("asks before the wait is shortened, and sends the shorter value on confirm", async () => {
    const fn = stubApi({ tenantSettings: { min_age_days: 14, keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const input = within(row("Minimum age")).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "7");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("Save looser settings?")).toBeTruthy();
    expect(tenantPuts(fn)).toHaveLength(0);
    await user.click(
      within(dialog).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({ min_age_days: 7, keep: 1 });
  });

  it("asks before the policy is turned off", async () => {
    const fn = stubApi({ tenantSettings: { min_age_days: 14 } });
    const { user } = renderPolicies();
    await ready();
    await user.clear(within(row("Minimum age")).getByRole("textbox"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({});
  });

  it("edits an ecosystem's own days, and asks before one is removed", async () => {
    const fn = stubApi({
      orgSettings: orgPolicy,
      tenantSettings: { min_age_overrides: { pypi: 10 }, keep: 1 },
    });
    const { user } = renderPolicies();
    await ready();
    const r = row("Longer wait per ecosystem");
    expect(r.getAttribute("data-setting-kind")).toBe("overridden");
    // The organization's own npm row is listed, and can't be removed.
    expect(
      within(r).getByRole("textbox", { name: "Days for npm" }),
    ).toBeTruthy();
    const pypi = within(r).getByRole("textbox", { name: "Days for PyPI" });
    await user.clear(pypi);
    await user.type(pypi, "20");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({
      min_age_overrides: { pypi: 20 },
      keep: 1,
    });

    await user.click(within(r).getByRole("button", { name: "Remove PyPI" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(2));
    expect(tenantPuts(fn)[1]).toEqual({ keep: 1 });
  });

  it("asks before unknown ages are allowed or the security fix bypass is turned on", async () => {
    const fn = stubApi({ tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const u = row("Unknown age");
    await user.click(within(u).getByRole("button", { name: /Override/ }));
    await user.click(within(u).getByRole("radio", { name: "Allow" }));
    const b = row("Security fix bypass");
    await user.click(within(b).getByRole("button", { name: /Override/ }));
    await user.click(within(b).getByRole("radio", { name: "Automatic" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({
      keep: 1,
      min_age_unknown_action: "allow",
      min_age_security_fix_bypass: "auto",
    });
  });

  it("shows the server's per-field messages when a write is rejected", async () => {
    stubApi({
      putStatus: 422,
      putDetails: [
        {
          field: "min_age_days",
          message: "must be at least 7 days, your organization requires it",
        },
        {
          field: "min_age_overrides.npm",
          message: "must be at least 30 days, your organization requires it",
        },
      ],
    });
    const { user } = renderPolicies();
    await ready();
    const r = row("Minimum age");
    await user.click(within(r).getByRole("button", { name: /Override/ }));
    const input = within(r).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "30");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText(/must be at least 7 days/)).toBeTruthy();
    expect(screen.getByText(/must be at least 30 days/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("is locked, not hidden, without the entitlement", async () => {
    stubApi({ minAgeEntitled: false });
    renderPolicies();
    expect(
      await screen.findByText("Minimum release age isn't in your plan"),
    ).toBeTruthy();
    expect(
      screen.queryByRole("heading", { name: "Minimum release age" }),
    ).toBeNull();
    expect(
      screen.getByRole("heading", { name: /npm advisories/ }),
    ).toBeTruthy();
  });

  it("is read-only for a role without settings:write", async () => {
    stubApi();
    renderPolicies(viewer);
    await ready();
    expect(
      within(row("Minimum age"))
        .getByRole("button", { name: /Override/ })
        .getAttribute("aria-disabled"),
    ).toBe("true");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("sets the organization's values, with the typed confirmation, and drops an empty list", async () => {
    const fn = stubApi({
      orgSettings: { min_age_overrides: { npm: 30 }, keep: 1 },
      otherTenantSettings: { min_age_days: 3 },
    });
    const { user } = renderPolicies(admin, { level: "organization" });
    await ready();
    const r = row("Minimum age");
    expect(
      within(r).getByText(/Applies to 2 tenants, 1 override/),
    ).toBeTruthy();
    await user.type(within(r).getByRole("textbox"), "14");
    await user.click(
      within(row("Longer wait per ecosystem")).getByRole("button", {
        name: "Remove npm",
      }),
    );
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Acme");
    await user.click(
      within(dialog).getByRole("button", { name: "Save for all tenants" }),
    );
    await waitFor(() => expect(orgPatches(fn)).toHaveLength(1));
    // The emptied overrides list is removed (null); `keep` is not sent at all.
    expect(orgPatches(fn)[0]).toEqual({
      min_age_days: 14,
      min_age_overrides: null,
    });
  });
});

describe("Policies (pseudo-locale)", () => {
  // Fixture names, plus text that the settings-inheritance component draws with its own messages.
  const allow = [
    /^platform-team$/,
    /^Acme$/,
    /^Tenant platform-team$/,
    /^Compare with Organization$/,
    /^Inherited from Organization$/,
    /^Override$/,
    /^Applies to \d+ tenants?, \d+ overrides?$/,
    // Product names in the menu that adds an ecosystem to the minimum age list.
    /^(PyPI|Maven|NuGet|Go|Cargo|RubyGems|Composer)$/,
  ];
  const settled = (container: HTMLElement) =>
    waitFor(() =>
      expect(container.querySelector("[data-setting]")).not.toBeNull(),
    );

  it("has no untranslated text at tenant level", async () => {
    stubApi({ orgSettings: { npm_advisory_quarantine_severity: "moderate" } });
    const { container } = renderPolicies(admin, {}, undefined, "en-XA");
    await settled(container);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text at organization level", async () => {
    stubApi();
    const { container } = renderPolicies(
      admin,
      { level: "organization" },
      undefined,
      "en-XA",
    );
    await settled(container);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the locked, read-only and no-permission states", async () => {
    stubApi({ advisoryEntitled: false });
    const locked = renderPolicies(viewer, {}, undefined, "en-XA");
    await settled(locked.container);
    expect(untranslatedText(locked.container, { allow })).toEqual([]);
    locked.unmount();

    const denied = renderPolicies(
      { ...viewer, permissions: ["governance:read"] },
      {},
      undefined,
      "en-XA",
    );
    await waitFor(() =>
      expect(denied.container.querySelector('[data-slot="policies"] h2')),
    );
    expect(untranslatedText(denied.container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the looser settings confirmation", async () => {
    stubApi({ tenantSettings: { npm_advisory_quarantine_enabled: true } });
    const { container, user } = renderPolicies(admin, {}, undefined, "en-XA");
    await settled(container);
    const toggle = container.querySelector(
      '[data-setting="npm.enabled"] [role="switch"]',
    );
    expect(toggle).not.toBeNull();
    await user.click(toggle!);
    // The button name is pseudo-localized here, so read it from the active catalog.
    await user.click(
      screen.getByRole("button", {
        name: i18n._("settings-inheritance.save-label"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });
});
