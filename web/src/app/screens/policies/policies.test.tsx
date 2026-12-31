import { i18n } from "@lingui/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import {
  COVERAGE_ECOSYSTEMS,
  coverageNeedsShown,
} from "../../lib/control-coverage";
import type { Me } from "../../lib/types";
import type { SettingsMap } from "../../lib/types-policies";
import { NEED_GLYPH } from "./coverage-need-glyph";
import { Policies } from "./policies";
import type { PolicyLevel } from "./policies-state";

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
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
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
  sbomEntitled?: boolean;
  verificationEntitled?: boolean;
  /** The server's per-field messages for a rejected write. */
  putDetails?: { field: string; message: string }[];
  tenantsStatus?: number;
  putStatus?: number;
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
        advisory_block: world.advisoryEntitled ?? true,
        sbom: world.sbomEntitled ?? true,
        registry_signatures: world.verificationEntitled ?? true,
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
      if (new URL(input, "http://x").searchParams.get("include") === "own")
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
  level: PolicyLevel = "tenant",
  locale?: string,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <Policies level={level} />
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
  it("renders the single advisory group and the organization's values", async () => {
    stubApi({
      orgSettings: { advisory_block_severity: "moderate" },
      tenantSettings: { disabled_ecosystems: ["go"] },
    });
    renderPolicies();
    expect(
      await screen.findByRole("heading", { name: /Security advisories/ }),
    ).toBeTruthy();
    expect(
      screen.getAllByRole("heading", { name: /advisories/i }),
    ).toHaveLength(1);
    expect(
      screen.getByRole("heading", { name: "Ecosystem access" }),
    ).toBeTruthy();
    expect(row("Go access").getAttribute("data-setting-kind")).toBe(
      "overridden",
    );
    expect(row("npm access").getAttribute("data-setting-kind")).toBe(
      "inherited",
    );
    expect(row("Go access").getAttribute("data-standing")).toBe("stricter");
    expect(
      within(row("Block at or above severity")).getByText(
        "Organization minimum: Moderate",
      ),
    ).toBeTruthy();
    expect(
      within(row("npm access")).getByText("Organization: Allowed"),
    ).toBeTruthy();
    expect(within(row("Go access")).getByText("Stricter here")).toBeTruthy();
  });

  it("warns about a stored value the organization's minimum overrules, and drops it on the next save", async () => {
    const fn = stubApi({
      orgSettings: { advisory_block_severity: "high" },
      tenantSettings: { advisory_block_severity: "low", keep: 1 },
    });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    const sev = row("Block at or above severity");
    expect(sev.getAttribute("data-standing")).toBe("ignored");
    expect(
      within(sev).getByText("This tenant's Low is ignored; High applies."),
    ).toBeTruthy();
    await user.click(within(row("PyPI access")).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      keep: 1,
      disabled_ecosystems: ["pypi"],
    });
  });

  it("saves a stricter value with the threshold written, without a confirmation (it tightens)", async () => {
    const fn = stubApi({ tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    const r = row("Block on advisories");
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      keep: 1,
      advisory_block_enabled: true,
      advisory_block_severity: "high",
    });
    expect(await screen.findByText("Settings saved")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("asks before a weaker policy is saved; cancel keeps the draft and sends nothing, confirm sends it", async () => {
    const fn = stubApi({
      tenantSettings: { advisory_block_enabled: true },
    });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    const r = row("Block on advisories");
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("Save looser settings?")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: /Cancel/ }));
    expect(
      await screen.findByText("Not saved. Your changes are still here."),
    ).toBeTruthy();
    expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(0);
    // The cancelled dialog is still closing and the form still settling; a
    // click before either is done opens nothing.
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Save changes" }),
      ).not.toHaveAttribute("aria-busy"),
    );

    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const again = await screen.findByRole("alertdialog");
    await user.click(
      within(again).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      advisory_block_enabled: false,
    });
  });

  it("goes back to the organization minimum at once, with an Undo that restores the tenant's value", async () => {
    const fn = stubApi({
      tenantSettings: { disabled_ecosystems: ["go"], keep: 1 },
    });
    const { user } = renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    await user.click(
      within(row("Go access")).getByRole("button", {
        name: "Use organization minimum",
      }),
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
    await screen.findByRole("heading", { name: /Security advisories/ });
    const r = row("PyPI access");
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
    await screen.findByRole("heading", { name: /Security advisories/ });
    expect(screen.queryByRole("radio", { name: "Organization" })).toBeNull();
    const npm = within(row("npm access")).getByRole("switch");
    expect(npm.getAttribute("aria-disabled")).toBe("true");
    expect(screen.queryByRole("button", { name: /Override/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("lets a role with settings:write but not org_tenants:read edit, from the server's own map", async () => {
    const fn = stubApi({
      orgSettings: { advisory_block_severity: "moderate" },
      tenantSettings: { keep: 1 },
    });
    const { user } = renderPolicies({
      ...admin,
      permissions: ["governance:read", "settings:read", "settings:write"],
    });
    await screen.findByRole("heading", { name: /Security advisories/ });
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
    const r = row("Block on advisories");
    await user.click(within(r).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(puts(fn, "/api/v1/tenants/t1/settings")).toHaveLength(1),
    );
    // Only the tenant's own keys plus the edit: nothing inherited from the organization is copied in.
    expect(puts(fn, "/api/v1/tenants/t1/settings")[0]).toEqual({
      keep: 1,
      advisory_block_enabled: true,
      advisory_block_severity: "high",
    });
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

  it("shows only this tenant's policy: no level switch and no tenant list", async () => {
    const fn = stubApi();
    renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    expect(screen.queryByRole("radio", { name: "Organization" })).toBeNull();
    expect(fn).not.toHaveBeenCalledWith(
      expect.stringContaining("/organizations/o1/tenants"),
      expect.anything(),
    );
  });

  it("locks the vulnerability groups when the plan lacks the entitlement", async () => {
    stubApi({ advisoryEntitled: false });
    renderPolicies();
    expect(
      await screen.findByText("Advisory checks aren't in your plan"),
    ).toBeTruthy();
    expect(
      screen.queryByRole("heading", { name: /Security advisories/ }),
    ).toBeNull();
    expect(
      screen.getByRole("heading", { name: "Ecosystem access" }),
    ).toBeTruthy();
  });

  it("has no axe violations", async () => {
    stubApi({ orgSettings: { disabled_ecosystems: ["pypi"] } });
    const { container } = renderPolicies();
    await screen.findByRole("heading", { name: /Security advisories/ });
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Policies (organization level)", () => {
  it("shows an error with a retry when the tenant list fails", async () => {
    stubApi({ tenantsStatus: 500 });
    renderPolicies(admin, "organization");
    expect(
      await screen.findByText(/Couldn't load settings/, undefined, {
        timeout: 4000,
      }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
  });

  it("counts the tenants that set their own value, and confirms by organization name before saving", async () => {
    const fn = stubApi({
      otherTenantSettings: { disabled_ecosystems: ["go"] },
    });
    const { user } = renderPolicies(admin, "organization");
    await screen.findByRole("heading", { name: "Ecosystem access" });
    const r = row("Go access");
    expect(
      within(r).getByText(/Applies to 2 tenants, 1 sets its own value/),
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

  it("explains missing organization access instead of loading", async () => {
    const fn = stubApi();
    renderPolicies(viewer, "organization");
    expect(
      await screen.findByText("You need access to view organization policies"),
    ).toBeTruthy();
    expect(fn).not.toHaveBeenCalledWith(
      expect.stringContaining("/settings"),
      expect.anything(),
    );
  });
});

describe("Policies (section list)", () => {
  const rail = () => screen.queryByRole("navigation", { name: "On this page" });

  it.each<PolicyLevel>(["tenant", "organization"])(
    "links every group and the coverage table at %s level, each to its heading",
    async (level) => {
      stubApi();
      renderPolicies(admin, level);
      await screen.findByRole("heading", { name: "Ecosystem access" });
      const links = within(rail()!).getAllByRole("link");
      expect(links.map((l) => l.textContent)).toEqual([
        "Security advisories",
        "New and lookalike packages",
        "Upstream verification",
        "Build attestation",
        "Ecosystem access",
        "Which ecosystems each control covers",
      ]);
      for (const link of links) {
        const target = document.getElementById(
          link.getAttribute("href")!.slice(1),
        );
        expect(target?.tagName).toBe("H2");
        expect(target?.textContent).toBe(link.textContent);
        expect(target?.getAttribute("tabindex")).toBe("-1");
      }
    },
  );

  it("leaves the list out when the plan leaves fewer than four sections", async () => {
    stubApi({
      advisoryEntitled: false,
      verificationEntitled: false,
    });
    renderPolicies();
    await screen.findByRole("heading", { name: "Ecosystem access" });
    expect(rail()).toBeNull();
  });
});

describe("Policies (container images)", () => {
  const tenantPuts = (fn: ReturnType<typeof stubApi>) =>
    puts(fn, "/api/v1/tenants/t1/settings");
  const ready = () => screen.findByText("Container images", { exact: true });

  it("defaults to Report and saves the tenant's own mode and severity switch", async () => {
    const fn = stubApi({ tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const mode = row("Container images");
    expect(mode.getAttribute("data-setting-kind")).toBe("inherited");
    expect(within(mode).getByText("Report")).toBeTruthy();
    expect(
      within(mode).getByText(/The first pull is never blocked/),
    ).toBeTruthy();

    await user.click(within(mode).getByRole("radio", { name: "Block" }));
    const unknown = row("Block images on advisories with no severity");
    await user.click(within(unknown).getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({
      keep: 1,
      advisory_image_mode: "block",
      advisory_image_block_unknown_severity: true,
    });
  });

  it("locks the mode the organization sets", async () => {
    stubApi({ orgSettings: { advisory_image_mode: "off" } });
    renderPolicies();
    await ready();
    const mode = row("Container images");
    expect(mode.getAttribute("data-setting-kind")).toBe("locked");
    expect(within(mode).getAllByText("Off").length).toBeGreaterThan(0);
  });

  it("leaves the rows out without SBOMs, which images are checked from", async () => {
    stubApi({ sbomEntitled: false });
    renderPolicies();
    await screen.findByRole("heading", { name: "New and lookalike packages" });
    expect(screen.queryByText("Container images", { exact: true })).toBeNull();
  });
});

describe("Policies (name reputation)", () => {
  const tenantPuts = (fn: ReturnType<typeof stubApi>) =>
    puts(fn, "/api/v1/tenants/t1/settings");
  const ready = () =>
    screen.findByRole("heading", { name: "New and lookalike packages" });

  it("defaults to Warn and saves Block without a confirmation", async () => {
    const fn = stubApi({ tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const r = row("Lookalike names");
    expect(r.getAttribute("data-setting-kind")).toBe("inherited");
    await user.click(within(r).getByRole("radio", { name: "Block" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({ keep: 1, reputation_action: "block" });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("locks the organization's Block for the tenant", async () => {
    stubApi({ orgSettings: { reputation_action: "block" } });
    renderPolicies();
    await ready();
    expect(row("Lookalike names").getAttribute("data-setting-kind")).toBe(
      "locked",
    );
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
    screen.findByRole("heading", { name: "New and lookalike packages" });

  it("shows the group with the organization's values under each row, and its floor", async () => {
    stubApi({ orgSettings: orgPolicy });
    renderPolicies();
    await ready();
    const days = row("Minimum age");
    expect(days.getAttribute("data-setting-kind")).toBe("inherited");
    expect(within(days).getByText("Organization minimum: 7 days")).toBeTruthy();
    // The ecosystems the sentence names are the ones the server's coverage table does not cover.
    const help = within(days).getByText(/Not covered: /).textContent ?? "";
    const uncovered =
      /Not covered: (.*)\. Their registries/.exec(help)?.[1] ?? "";
    expect(uncovered).not.toBe("");
    expect(uncovered).toContain("Docker");
    // Terraform and the distributions are covered, and Helm in part (classic
    // repositories).
    for (const name of [
      "npm",
      "PyPI",
      "Maven",
      "Cargo",
      "Terraform",
      "Helm",
      "apt",
      "RPM",
      "Alpine",
    ]) {
      expect(uncovered).not.toContain(name);
    }
    expect(within(days).getByText(/npm and PyPI tools skip them/)).toBeTruthy();
    expect(
      row("Longer wait per ecosystem").querySelector(
        '[data-slot="settings-inheritance-org-value"]',
      )?.textContent,
    ).toMatch(/npm: 30 days/);
    expect(row("Unknown age").getAttribute("data-setting-kind")).toBe("locked");
    expect(
      within(row("Unknown age")).getByText(/Go and Composer report a time/),
    ).toBeTruthy();
    // Requiring an age does not lock the bypass: it defaults to automatic.
    expect(row("Security fix bypass").getAttribute("data-setting-kind")).toBe(
      "inherited",
    );
  });

  it("saves a longer wait for the tenant without a confirmation and without copying the organization's values", async () => {
    const fn = stubApi({ orgSettings: orgPolicy, tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const r = row("Minimum age");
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
    const fn = stubApi({
      tenantSettings: { keep: 1, min_age_security_fix_bypass: "off" },
    });
    const { user } = renderPolicies();
    await ready();
    const u = row("Unknown age");
    await user.click(within(u).getByRole("radio", { name: "Allow" }));
    const b = row("Security fix bypass");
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
    const input = within(r).getByRole("textbox");
    await user.clear(input);
    await user.type(input, "30");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText(/must be at least 7 days/)).toBeTruthy();
    expect(screen.getByText(/must be at least 30 days/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("is read-only for a role without settings:write", async () => {
    stubApi();
    renderPolicies(viewer);
    await ready();
    expect(
      within(row("Minimum age")).getByRole("textbox").hasAttribute("readonly"),
    ).toBe(true);
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("sets the organization's values, with the typed confirmation, and drops an empty list", async () => {
    const fn = stubApi({
      orgSettings: { min_age_overrides: { npm: 30 }, keep: 1 },
      otherTenantSettings: { min_age_days: 3 },
    });
    const { user } = renderPolicies(admin, "organization");
    await ready();
    const r = row("Minimum age");
    expect(
      within(r).getByText(/Applies to 2 tenants, 1 sets its own value/),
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

describe("Policies (upstream verification and build attestation)", () => {
  const ready = () =>
    screen.findByRole("heading", { name: "Build attestation" });
  const orgPolicy = {
    signature_policy: "warn",
    attestation_policy: "require",
    attestation_scope: ["@org/*"],
    attestation_publishers: ["https://github.com/org/*"],
    attestation_policy_overrides: { npm: "require" },
  };
  const tenantPuts = (fn: ReturnType<typeof stubApi>) =>
    puts(fn, "/api/v1/tenants/t1/settings");

  it("shows both groups with the organization's values and its floor", async () => {
    stubApi({ orgSettings: orgPolicy });
    renderPolicies();
    await ready();
    expect(
      screen.getByRole("heading", { name: "Upstream verification" }),
    ).toBeTruthy();
    expect(row("Verification policy").getAttribute("data-setting-kind")).toBe(
      "inherited",
    );
    expect(
      within(row("Attestation policy")).getByText(
        "Organization minimum: Require",
      ),
    ).toBeTruthy();
    expect(
      within(row("Packages that need an attestation")).getByText(
        "Organization requires attestations for: @org/*",
      ),
    ).toBeTruthy();
    expect(
      within(row("Allowed publishers")).getByText(
        "Organization allows: https://github.com/org/*",
      ),
    ).toBeTruthy();
  });

  it("does not let a tenant pick a mode below the organization's", async () => {
    stubApi({ orgSettings: orgPolicy });
    renderPolicies();
    await ready();
    const r = row("Attestation policy");
    for (const lower of ["Off", "Warn"])
      expect(
        within(r)
          .getByRole("radio", { name: lower })
          .getAttribute("aria-disabled"),
      ).toBe("true");
    expect(
      within(r)
        .getByRole("radio", { name: "Require" })
        .getAttribute("aria-disabled"),
    ).not.toBe("true");
  });

  it("saves a mode and a scope pattern without copying the organization's values, and without a confirmation", async () => {
    const fn = stubApi({ orgSettings: orgPolicy, tenantSettings: { keep: 1 } });
    const { user } = renderPolicies();
    await ready();
    const mode = row("Verification policy");
    await user.click(within(mode).getByRole("radio", { name: "Require" }));

    const scope = row("Packages that need an attestation");
    await user.type(
      within(scope).getByRole("textbox", { name: "New pattern" }),
      "@team/*",
    );
    await user.click(within(scope).getByRole("button", { name: "Add" }));
    // The organization's pattern is listed, and can't be taken out.
    expect(
      within(scope)
        .getByRole("button", { name: "Remove @org/*" })
        .getAttribute("aria-disabled"),
    ).toBe("true");

    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({
      keep: 1,
      signature_policy: "require",
      attestation_scope: ["@team/*"],
    });
  });

  it("adds and removes a pattern, refusing an empty, repeated or oversized one", async () => {
    const fn = stubApi({
      tenantSettings: { attestation_publishers: ["a/*", "b/*"] },
    });
    const { user } = renderPolicies();
    await ready();
    const r = row("Allowed publishers");
    const field = within(r).getByRole("textbox", { name: "New pattern" });
    expect(
      within(r).getByRole("button", { name: "Add" }).hasAttribute("disabled"),
    ).toBe(true);

    await user.type(field, "a/*");
    await user.click(within(r).getByRole("button", { name: "Add" }));
    expect(
      await within(r).findByText("That pattern is already in the list."),
    ).toBeTruthy();

    await user.clear(field);
    await user.type(field, "x".repeat(257));
    await user.click(within(r).getByRole("button", { name: "Add" }));
    expect(
      await within(r).findByText("A pattern can have at most 256 characters."),
    ).toBeTruthy();

    await user.click(within(r).getByRole("button", { name: "Remove b/*" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({ attestation_publishers: ["a/*"] });
  });

  it("asks before the mode is lowered", async () => {
    const fn = stubApi({ tenantSettings: { signature_policy: "require" } });
    const { user } = renderPolicies();
    await ready();
    await user.click(
      within(row("Verification policy")).getByRole("radio", { name: "Warn" }),
    );
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("Save looser settings?")).toBeTruthy();
    expect(tenantPuts(fn)).toHaveLength(0);
    await user.click(
      within(dialog).getByRole("button", { name: "Save looser settings" }),
    );
    await waitFor(() => expect(tenantPuts(fn)).toHaveLength(1));
    expect(tenantPuts(fn)[0]).toEqual({ signature_policy: "warn" });
  });

  it("shows the server's message when a write is rejected and keeps the draft", async () => {
    stubApi({
      putStatus: 422,
      putDetails: [
        { field: "attestation_policy", message: "must be at least require" },
      ],
    });
    const { user } = renderPolicies();
    await ready();
    const mode = row("Attestation policy");
    await user.click(within(mode).getByRole("radio", { name: "Warn" }));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText(/must be at least require/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("sets the organization's mode and lists with the typed confirmation, dropping what is emptied", async () => {
    const fn = stubApi({
      orgSettings: {
        attestation_scope: ["@org/*"],
        signature_policy: "warn",
        keep: 1,
      },
      otherTenantSettings: { attestation_policy: "warn" },
    });
    const { user } = renderPolicies(admin, "organization");
    await ready();
    expect(
      within(row("Attestation policy")).getByText(
        /Applies to 2 tenants, 1 sets its own value/,
      ),
    ).toBeTruthy();
    await user.click(
      within(row("Attestation policy")).getByRole("radio", { name: "Require" }),
    );
    await user.click(
      within(row("Packages that need an attestation")).getByRole("button", {
        name: "Remove @org/*",
      }),
    );
    await user.click(
      within(row("Verification policy")).getByRole("radio", { name: "Off" }),
    );
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Acme");
    await user.click(
      within(dialog).getByRole("button", { name: "Save for all tenants" }),
    );
    await waitFor(() => expect(orgPatches(fn)).toHaveLength(1));
    expect(orgPatches(fn)[0]).toEqual({
      attestation_policy: "require",
      attestation_scope: null,
      signature_policy: null,
    });
  });

  it("is locked, not hidden, without the entitlement", async () => {
    stubApi({ verificationEntitled: false });
    renderPolicies();
    expect(
      await screen.findByText(
        "Upstream verification policies aren't in your plan",
      ),
    ).toBeTruthy();
    expect(
      screen.queryByRole("heading", { name: "Build attestation" }),
    ).toBeNull();
    expect(
      screen.getByRole("heading", { name: "New and lookalike packages" }),
    ).toBeTruthy();
  });
});

describe("Policies (control coverage)", () => {
  const cellsOf = (tableRow: HTMLElement) =>
    within(tableRow)
      .getAllByRole("cell")
      .map((c) => c.textContent);

  const coverageTable = async () => {
    stubApi();
    renderPolicies();
    await screen.findByRole("heading", {
      name: "Which ecosystems each control covers",
    });
    return screen.getByRole("table", { name: "Control coverage by ecosystem" });
  };

  it("lists every ecosystem against every control, from the server's table", async () => {
    const table = await coverageTable();
    const header = within(table)
      .getAllByRole("columnheader")
      .map((h) => h.textContent);
    expect(header).toEqual(
      expect.arrayContaining([
        "Ecosystem",
        "Name reputation",
        "Minimum release age",
        "Advisory blocking",
        "License policy",
        "Registry signature",
        "Build attestation",
        "Digest check",
      ]),
    );
    // One row per ecosystem, besides the header.
    expect(within(table).getAllByRole("row")).toHaveLength(
      COVERAGE_ECOSYSTEMS.length + 1,
    );
  });

  it("says which controls cover an ecosystem, and which do not", async () => {
    const table = await coverageTable();
    const rowOf = (name: string) =>
      within(table)
        .getAllByRole("row")
        .find((r) => within(r).queryByText(name, { exact: true }) !== null)!;

    // npm has every control. Terraform has name reputation, the minimum age and the
    // registry signature, and none of the other four, none of which the ecosystem offers.
    expect(cellsOf(rowOf("npm")).join(" ")).not.toContain("Not offered");
    expect(cellsOf(rowOf("npm")).join(" ")).not.toContain("Gap");
    const terraformCells = cellsOf(rowOf("Terraform"));
    expect(terraformCells.join(" ").match(/Not offered/g)).toHaveLength(4);
    expect(terraformCells.join(" ")).not.toContain("Gap");
    expect(
      terraformCells.join(" ").match(/Covered(?! in part)(?!\w)/g),
    ).toHaveLength(3);
  });

  it("tells a gap from a mechanism the ecosystem does not have", async () => {
    const table = await coverageTable();
    const rowOf = (name: string) =>
      within(table)
        .getAllByRole("row")
        .find((r) => within(r).queryByText(name, { exact: true }) !== null)!;

    // A chart's images could be found and matched against advisories, and kurra does not do it
    // yet: a gap. NuGet's protocol carries no build attestation: nothing to use.
    expect(cellsOf(rowOf("Helm")).join(" ")).toContain(
      "Gap: the ecosystem has this and Kurra does not use it",
    );
    expect(cellsOf(rowOf("NuGet")).join(" ")).toContain(
      "Not offered: the ecosystem has no such mechanism",
    );
    // A gap is explained under the table with the server's own words.
    expect(screen.getByText(/its risk is the images it deploys/)).toBeTruthy();
  });

  it("shows what a check needs as a glyph under its tick, and explains each glyph once", async () => {
    const table = await coverageTable();
    const rowOf = (name: string) =>
      within(table)
        .getAllByRole("row")
        .find((r) => within(r).queryByText(name, { exact: true }) !== null)!;
    const glyphs = (row: HTMLElement) =>
      Array.from(row.querySelectorAll('svg[data-slot="icon"]')).map(
        (s) => s.getAttribute("class") ?? "",
      );

    // Maven's signature is judged against keys the tenant registers (a key); npm's attestation exists only on the public
    // registry (a globe); Terraform's checks need nothing.
    expect(glyphs(rowOf("Maven")).some((c) => c.includes("lucide-key"))).toBe(
      true,
    );
    expect(glyphs(rowOf("npm")).some((c) => c.includes("lucide-globe"))).toBe(
      true,
    );
    const terraform = glyphs(rowOf("Terraform")).join(" ");
    expect(terraform).not.toContain("lucide-key");
    expect(terraform).not.toContain("lucide-globe");

    // A glyph is not a word: no label stands in for it, and the sentence for assistive technology is in the cell.
    const maven = cellsOf(rowOf("Maven")).join(" ");
    expect(maven).not.toMatch(/\bKeys\b/);
    expect(maven).toContain("Needs public keys registered on the registry");

    // A need is its own line in a column under the tick, so "In part" and a need never run together into one phrase.
    expect(
      rowOf("Helm").querySelector(
        '[class*="flex-col"] > span > svg[class*="lucide-key"]',
      ),
    ).not.toBeNull();

    // The legend gives each glyph its meaning, for the needs the table shows and not the one it never lists (the enterprise
    // build is a need of hosted checks).
    const legend = screen
      .getAllByRole("listitem")
      .filter((li) => li.querySelector('svg[data-slot="icon"]') !== null);
    const keyLine = legend.find((li) =>
      li.textContent?.startsWith("Needs public keys registered"),
    );
    const globeLine = legend.find((li) =>
      li.textContent?.startsWith("Runs only when the upstream"),
    );
    expect(keyLine?.querySelector("svg")?.getAttribute("class")).toContain(
      "lucide-key",
    );
    expect(globeLine?.querySelector("svg")?.getAttribute("class")).toContain(
      "lucide-globe",
    );
    expect(screen.queryByText(/^Part of the enterprise build/)).toBeNull();
  });

  it("has a glyph for every need the table shows", () => {
    for (const need of coverageNeedsShown())
      expect(NEED_GLYPH[need]).toBeDefined();
  });

  it("explains an ecosystem that is covered only in part", async () => {
    await coverageTable();
    expect(screen.getByText(/OCI charts only/)).toBeTruthy();
    expect(screen.getAllByText("Covered in part").length).toBeGreaterThan(0);
  });

  it("says in the settings help where a policy does nothing", async () => {
    stubApi();
    renderPolicies();
    await screen.findByRole("heading", {
      name: "Which ecosystems each control covers",
    });
    // The signature policy does nothing for PyPI, which publishes attestations only.
    const sig = row("Stricter for an ecosystem");
    expect(sig.textContent).toMatch(/does nothing for .*PyPI/);
  });

  it("names a stored setting for an ecosystem its policy does not cover", async () => {
    // Docker has no publish time and PyPI no signature, so neither entry does anything. The page's rows never offer
    // them, so the help text is where they show.
    stubApi({
      tenantSettings: {
        min_age_overrides: { pypi: 10, docker: 9 },
        signature_policy_overrides: { pypi: "require" },
      },
    });
    renderPolicies();
    await screen.findByRole("heading", {
      name: "Which ecosystems each control covers",
    });
    expect(row("Longer wait per ecosystem").textContent).toMatch(
      /There's also a value here for Docker, which this policy doesn't apply to\./,
    );
    expect(row("Stricter for an ecosystem").textContent).toMatch(
      /There's also a value here for PyPI, which this policy doesn't apply to/,
    );
  });

  it("says nothing when every stored entry is for a covered ecosystem", async () => {
    stubApi({ tenantSettings: { min_age_overrides: { pypi: 10 } } });
    renderPolicies();
    await screen.findByRole("heading", {
      name: "Which ecosystems each control covers",
    });
    expect(row("Longer wait per ecosystem").textContent).not.toMatch(
      /Also stored/,
    );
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
    /^Applies to \d+ tenants?, \d+ sets? (its|their) own value$/,
    // Product names in the menu that adds an ecosystem to the minimum age list.
    /^(PyPI|Maven|NuGet|Go|Cargo|RubyGems|Composer)$/,
    // Product names in the menus that add an ecosystem to the verification and attestation lists, and in the
    // coverage table.
    /^(Alpine \(apk\)|Docker|Helm|Homebrew|Terraform)$/,
  ];
  const settled = (container: HTMLElement) =>
    waitFor(
      () => expect(container.querySelector("[data-setting]")).not.toBeNull(),
      { timeout: 5000 },
    );

  it("has no untranslated text at tenant level", async () => {
    stubApi({ orgSettings: { advisory_block_severity: "moderate" } });
    const { container } = renderPolicies(admin, "tenant", "en-XA");
    await settled(container);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text at organization level", async () => {
    stubApi();
    const { container } = renderPolicies(admin, "organization", "en-XA");
    await settled(container);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the locked, read-only and no-permission states", async () => {
    stubApi({ advisoryEntitled: false });
    const locked = renderPolicies(viewer, "tenant", "en-XA");
    await settled(locked.container);
    expect(untranslatedText(locked.container, { allow })).toEqual([]);
    locked.unmount();

    for (const level of ["tenant", "organization"] as const) {
      const denied = renderPolicies(
        { ...viewer, permissions: ["governance:read"] },
        level,
        "en-XA",
      );
      await waitFor(() =>
        expect(denied.container.querySelector('[data-slot="policies"] h2')),
      );
      expect(untranslatedText(denied.container, { allow })).toEqual([]);
      denied.unmount();
    }
  });

  it("has no untranslated text in the looser settings confirmation", async () => {
    stubApi({ tenantSettings: { advisory_block_enabled: true } });
    const { container, user } = renderPolicies(admin, "tenant", "en-XA");
    await settled(container);
    const toggle = container.querySelector(
      '[data-setting="advisory.enabled"] [role="switch"]',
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
