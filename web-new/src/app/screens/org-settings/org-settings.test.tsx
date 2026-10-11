import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { msg } from "@lingui/core/macro";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { Edition } from "../../lib/types-shell";
import { OrgSettings } from "./org-settings";
import type { OrgSettingsSection } from "./section-access";
import type { NavigationBlockerState } from "./section-access";

const AT = "2026-03-14T10:00:00Z";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) => json({ error: { code, message, details } }, status);

const VIEWER_KEYS = [
  "organizations:read",
  "org_tenants:read",
  "org_settings:read",
  "entitlements:read",
];
const OWNER_KEYS = [
  ...VIEWER_KEYS,
  "organizations:write",
  "org_settings:write",
  "org_tenants:write",
  "org_memberships:read",
  "org_memberships:write",
];

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["users:read", ...OWNER_KEYS],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};
const viewer: Me = { ...owner, permissions: VIEWER_KEYS };
const tenantAdmin: Me = { ...owner, permissions: ["users:read", "roles:read"] };

interface World {
  settings?: Record<string, unknown>;
  entitlements?: Record<string, unknown>;
  recordStatus?: number;
  /** The status and body PATCH answers with instead of the merge. */
  patchFailure?: Response;
  renameFailure?: Response;
  /** PATCH answers 405: a server without it. */
  noPatch?: boolean;
}

function stub(world: World = {}) {
  const state = { settings: world.settings ?? {}, name: "Acme" };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const p = new URL(input, "http://x").pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({
        max_upstreams: 0,
        workload_identity: true,
        edition: "enterprise",
        ...world.entitlements,
      });
    if (p === "/api/v1/organizations/o1") {
      if (method === "PUT") {
        if (world.renameFailure) return world.renameFailure.clone();
        state.name = JSON.parse(String(init?.body)).name;
        return json({
          id: "o1",
          name: state.name,
          max_tenants: 0,
          max_members: 0,
          created_at: AT,
        });
      }
      if (world.recordStatus)
        return failure(world.recordStatus, "internal_error", "boom");
      return json({
        id: "o1",
        name: state.name,
        max_tenants: 0,
        max_members: 0,
        created_at: AT,
      });
    }
    if (p === "/api/v1/organizations/o1/settings") {
      if (method === "PATCH") {
        if (world.noPatch) return failure(405, "method_not_allowed", "no");
        if (world.patchFailure) return world.patchFailure.clone();
        const merged: Record<string, unknown> = { ...state.settings };
        for (const [k, v] of Object.entries(
          JSON.parse(String(init?.body)).settings,
        ))
          if (v === null) delete merged[k];
          else merged[k] = v;
        state.settings = merged;
        return json(merged);
      }
      if (method === "PUT") {
        state.settings = JSON.parse(String(init?.body)).settings;
        return new Response(null, { status: 204 });
      }
      return json(state.settings);
    }
    return failure(404, "not_found", "no");
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const bodies = (fn: ReturnType<typeof stub>, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname === path &&
        (init as RequestInit | undefined)?.method === method,
    )
    .map(([, init]) => JSON.parse(String((init as RequestInit).body)));

function renderPage(
  who: Me = owner,
  props: {
    sections?: readonly OrgSettingsSection[];
    navigationBlocker?: NavigationBlockerState;
  } = {},
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <OrgSettings {...props} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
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
});
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

// A failed read retries once (a 5xx may pass), after the query client's retry delay.
const slow = { timeout: 5000 };
const nameField = () =>
  screen.findByRole("textbox", { name: "Organization name" });
const ceilingField = () =>
  screen.findByRole("textbox", { name: "Token lifetime ceiling" });
const ttlField = () =>
  screen.findByRole("textbox", { name: "Workload identity token lifetime" });

describe("Organization settings sections", () => {
  it("draws General and Operational limits, each in the section list, for an owner", async () => {
    stub();
    renderPage();
    await nameField();
    const rail = screen.getByRole("navigation", { name: "On this page" });
    expect(
      within(rail)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["General", "Operational limits"]);
    expect(
      screen.getByRole("heading", { level: 2, name: "General" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 2, name: "Operational limits" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/can read these settings/)).toBeNull();
  });

  it("shows a person without org_settings:read the no-access state and requests nothing", async () => {
    const fn = stub();
    renderPage(tenantAdmin);
    expect(
      await screen.findByRole("heading", {
        name: "You can't open organization settings",
      }),
    ).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });

  it("leaves out a section the person has no permission for and keeps the rest", async () => {
    stub();
    const hidden: OrgSettingsSection = {
      id: "secret",
      label: msg({ id: "test.secret", message: "Secret section" }),
      description: msg({ id: "test.secret-d", message: "Hidden." }),
      requires: { permission: "sso_connections:read" },
      component: () => <p>secret body</p>,
    };
    renderPage(owner, { sections: [hidden] });
    await screen.findByText(/can't|settings/i);
    expect(screen.queryByText("Secret section")).toBeNull();
    expect(screen.queryByText("secret body")).toBeNull();
  });

  it("draws a plan-locked section as the locked state naming the feature", async () => {
    stub({ entitlements: { sso: false } });
    const locked: OrgSettingsSection = {
      id: "sso",
      label: msg({ id: "test.sso", message: "Single sign-on" }),
      description: msg({ id: "test.sso-d", message: "Sign in with your IdP." }),
      requires: { entitlement: "sso" },
      component: () => <p>sso body</p>,
    };
    renderPage(owner, { sections: [locked] });
    expect(
      await screen.findByText("Single sign-on isn't in your plan"),
    ).toBeInTheDocument();
    expect(screen.queryByText("sso body")).toBeNull();
    expect(screen.getByRole("link", { name: "Contact sales" })).toHaveAttribute(
      "href",
      expect.stringContaining("mailto:sales@kurra.dev"),
    );
    // Still in the section list.
    expect(
      within(
        screen.getByRole("navigation", { name: "On this page" }),
      ).getByRole("link", { name: "Single sign-on" }),
    ).toBeInTheDocument();
  });

  it("draws a licensed section with its body", async () => {
    stub({ entitlements: { sso: true } });
    const ok: OrgSettingsSection = {
      id: "sso",
      label: msg({ id: "test.sso", message: "Single sign-on" }),
      description: msg({ id: "test.sso-d", message: "Sign in with your IdP." }),
      requires: { entitlement: "sso" },
      component: () => <p>sso body</p>,
    };
    renderPage(owner, { sections: [ok] });
    expect(await screen.findByText("sso body")).toBeInTheDocument();
  });

  it.each<[Edition, string]>([
    ["saas", "kurra's hosted service"],
    ["oss", "the open-source edition"],
  ])(
    "replaces a section the %s edition cannot offer with a note, and no section",
    async (edition, name) => {
      stub({ entitlements: { edition, private_network_allowlist: false } });
      const allowlist: OrgSettingsSection = {
        id: "network-allowlist",
        label: msg({ id: "test.allow", message: "Network allowlist" }),
        description: msg({ id: "test.allow-d", message: "Private hosts." }),
        requires: {
          entitlement: "private_network_allowlist",
          edition: ["enterprise"],
        },
        component: () => <p>allowlist body</p>,
      };
      renderPage(owner, { sections: [allowlist] });
      expect(
        await screen.findByText(
          `Network allowlist isn't available on ${name}.`,
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText("allowlist body")).toBeNull();
      expect(
        screen.queryByText("Network allowlist isn't in your plan"),
      ).toBeNull();
      expect(
        screen.queryByRole("heading", { name: "Network allowlist" }),
      ).toBeNull();
    },
  );

  it("draws everything when the edition is unknown (an older server)", async () => {
    stub({
      entitlements: { edition: undefined, private_network_allowlist: true },
    });
    const allowlist: OrgSettingsSection = {
      id: "network-allowlist",
      label: msg({ id: "test.allow", message: "Network allowlist" }),
      description: msg({ id: "test.allow-d", message: "Private hosts." }),
      requires: {
        entitlement: "private_network_allowlist",
        edition: ["enterprise"],
      },
      component: () => <p>allowlist body</p>,
    };
    renderPage(owner, { sections: [allowlist] });
    expect(await screen.findByText("allowlist body")).toBeInTheDocument();
  });

  it("says once at the top that the page is read-only for a viewer", async () => {
    stub();
    renderPage(viewer);
    await screen.findByText(/can read these settings but not change them/);
  });

  it("lets a router-blocked navigation through when nothing is unsaved", async () => {
    stub();
    const proceed = vi.fn();
    renderPage(owner, { navigationBlocker: { state: "blocked", proceed } });
    await waitFor(() => expect(proceed).toHaveBeenCalled());
  });

  it("has no accessibility violations", async () => {
    stub();
    const { container } = renderPage();
    await nameField();
    await ceilingField();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("General", () => {
  it("shows the name, the id with a copy control and the created date", async () => {
    stub();
    renderPage();
    expect(await nameField()).toHaveValue("Acme");
    expect(screen.getByText("o1")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Copy organization ID" }),
    ).toBeInTheDocument();
    expect(
      (await screen.findAllByText(/14.*2026|2026.*14/)).length,
    ).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("renames with a trimmed name, announces it and clears the unsaved state", async () => {
    const fn = stub();
    const { user } = renderPage();
    const field = await nameField();
    await user.clear(field);
    await user.type(field, "  Acme Corp  ");
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(bodies(fn, "PUT", "/api/v1/organizations/o1")).toEqual([
        { name: "Acme Corp" },
      ]),
    );
    expect(
      await screen.findByText("Organization renamed to Acme Corp"),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByText("Unsaved changes")).toBeNull(),
    );
  });

  it("refuses an empty name before sending anything", async () => {
    const fn = stub();
    const { user } = renderPage();
    const field = await nameField();
    await user.clear(field);
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText("Enter a name for the organization."),
    ).toBeInTheDocument();
    expect(bodies(fn, "PUT", "/api/v1/organizations/o1")).toEqual([]);
    expect(field).toHaveAttribute("aria-invalid", "true");
  });

  it("refuses a name over 80 characters", async () => {
    const fn = stub();
    const { user } = renderPage();
    const field = await nameField();
    await user.clear(field);
    await user.click(field);
    await user.paste("x".repeat(81));
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText("Use 80 characters or fewer."),
    ).toBeInTheDocument();
    expect(bodies(fn, "PUT", "/api/v1/organizations/o1")).toEqual([]);
  });

  it("puts a server 422 on the name field", async () => {
    stub({
      renameFailure: failure(422, "validation_error", "invalid", [
        { field: "name", message: "must be at most 80 characters" },
      ]),
    });
    const { user } = renderPage();
    const field = await nameField();
    await user.type(field, "!");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText("must be at most 80 characters"),
    ).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
  });

  it("shows another failure above the buttons and keeps what was typed", async () => {
    stub({ renameFailure: failure(500, "internal_error", "boom") });
    const { user } = renderPage();
    const field = await nameField();
    await user.type(field, "!");
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    expect(
      await screen.findByText(/Couldn't rename the organization\./),
    ).toBeInTheDocument();
    expect(field).toHaveValue("Acme!");
  });

  it("discards the typed name", async () => {
    stub();
    const { user } = renderPage();
    const field = await nameField();
    await user.type(field, "!");
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(field).toHaveValue("Acme");
    expect(screen.queryByText("Unsaved changes")).toBeNull();
  });

  it("is read-only with the reason for a person without organizations:write", async () => {
    stub();
    renderPage(viewer);
    const field = await nameField();
    expect(field).toHaveAttribute("readonly");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("still shows the id when the record fails to load", async () => {
    stub({ recordStatus: 500 });
    renderPage();
    expect(
      await screen.findByText(
        /Couldn't load the organization's details\./,
        undefined,
        slow,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("o1")).toBeInTheDocument();
  });

  it("asks before leaving with an unsaved name: Keep editing stays, Discard leaves", async () => {
    stub();
    const proceed = vi.fn();
    const reset = vi.fn();
    function Harness() {
      const [blocked, setBlocked] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setBlocked(true)}>
            leave
          </button>
          <OrgSettings
            navigationBlocker={{
              state: blocked ? "blocked" : "unblocked",
              proceed: () => {
                proceed();
                setBlocked(false);
              },
              reset: () => {
                reset();
                setBlocked(false);
              },
            }}
          />
        </>
      );
    }
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const { user } = renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={owner}>
          <Harness />
        </AuthProvider>
      </QueryClientProvider>,
    );
    const field = await nameField();
    await user.type(field, "!");
    await user.click(screen.getByRole("button", { name: "leave" }));
    const guard = await screen.findByRole("group", {
      name: "Discard changes?",
    });
    expect(proceed).not.toHaveBeenCalled();
    await user.click(
      within(guard).getByRole("button", { name: "Keep editing" }),
    );
    await waitFor(() => expect(reset).toHaveBeenCalledTimes(1));
    expect(field).toHaveValue("Acme!");

    await user.click(screen.getByRole("button", { name: "leave" }));
    const again = await screen.findByRole("group", {
      name: "Discard changes?",
    });
    await user.click(
      within(again).getByRole("button", { name: "Discard changes" }),
    );
    await waitFor(() => expect(proceed).toHaveBeenCalledTimes(1));
  });
});

describe("Operational limits", () => {
  it("shows the saved values, the range and what happens when empty", async () => {
    stub({
      settings: {
        token_max_lifetime_days: 30,
        workload_identity_token_ttl_seconds: 600,
      },
    });
    renderPage();
    expect(await ceilingField()).toHaveValue("30");
    expect(await ttlField()).toHaveValue("600");
    expect(screen.getByText(/Empty means no ceiling/)).toBeInTheDocument();
    expect(
      screen.getByText(/60 to 3600\. Empty means 900 seconds/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/shorter ceiling of its own, never a longer one/),
    ).toBeInTheDocument();
  });

  it("saves only the keys that changed, as a PATCH", async () => {
    const fn = stub({
      settings: { disabled_ecosystems: ["npm"], token_max_lifetime_days: 30 },
    });
    const { user } = renderPage();
    const field = await ttlField();
    await user.type(field, "600");
    await user.click(
      within(
        screen.getByRole("region", { name: "Operational limits" }),
      ).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PATCH", "/api/v1/organizations/o1/settings")).toEqual([
        { settings: { workload_identity_token_ttl_seconds: 600 } },
      ]),
    );
    expect(bodies(fn, "PUT", "/api/v1/organizations/o1/settings")).toEqual([]);
    expect(
      await screen.findByText("Operational limits saved"),
    ).toBeInTheDocument();
  });

  it("removes a key by emptying its field (null in the patch)", async () => {
    const fn = stub({ settings: { token_max_lifetime_days: 30 } });
    const { user } = renderPage();
    const field = await ceilingField();
    await user.clear(field);
    await user.click(
      within(
        screen.getByRole("region", { name: "Operational limits" }),
      ).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PATCH", "/api/v1/organizations/o1/settings")).toEqual([
        { settings: { token_max_lifetime_days: null } },
      ]),
    );
  });

  it("refuses an out-of-range lifetime before sending", async () => {
    const fn = stub();
    const { user } = renderPage();
    await user.type(await ttlField(), "30");
    await user.click(
      within(
        screen.getByRole("region", { name: "Operational limits" }),
      ).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await screen.findByText(
        /Enter a whole number of seconds from 60 to 3600, or leave it empty\./,
      ),
    ).toBeInTheDocument();
    expect(bodies(fn, "PATCH", "/api/v1/organizations/o1/settings")).toEqual(
      [],
    );
  });

  it("puts a server 422 on the field it names", async () => {
    stub({
      patchFailure: failure(422, "validation_error", "invalid", [
        {
          field: "workload_identity_token_ttl_seconds",
          message: "must be a whole number of seconds from 60 to 3600",
        },
      ]),
    });
    const { user } = renderPage();
    await user.type(await ttlField(), "600");
    await user.click(
      within(
        screen.getByRole("region", { name: "Operational limits" }),
      ).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await screen.findByText(
        "must be a whole number of seconds from 60 to 3600",
      ),
    ).toBeInTheDocument();
  });

  it("saves through a read, merge and PUT on a server without PATCH", async () => {
    const fn = stub({ settings: { keep: 1 }, noPatch: true });
    const { user } = renderPage();
    await user.type(await ceilingField(), "45");
    await user.click(
      within(
        screen.getByRole("region", { name: "Operational limits" }),
      ).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PUT", "/api/v1/organizations/o1/settings")).toEqual([
        { settings: { keep: 1, token_max_lifetime_days: 45 } },
      ]),
    );
  });

  it("is read-only with a reason for a viewer, who sees the saved values", async () => {
    stub({ settings: { token_max_lifetime_days: 30 } });
    renderPage(viewer);
    const field = await ceilingField();
    expect(field).toHaveValue("30");
    expect(field).toHaveAttribute("readonly");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("keeps the lifetime row but locked when the plan lacks workload identity", async () => {
    stub({ entitlements: { workload_identity: false } });
    renderPage();
    await ceilingField();
    const row = screen
      .getByText("Workload identity token lifetime")
      .closest("[data-slot='settings-row']");
    expect(row).toHaveAttribute("data-locked");
    expect(
      within(row as HTMLElement).getByText(/Workload identity/, {
        selector: "[data-slot='settings-row-locked']",
      }),
    ).toBeInTheDocument();
    expect(
      within(row as HTMLElement).queryByRole("textbox"),
    ).not.toBeInTheDocument();
  });

  it("shows a load failure with a retry", async () => {
    const fn = stub();
    fn.mockImplementation(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/settings"))
        return failure(500, "internal_error", "boom");
      if (p.endsWith("/entitlements")) return json({ edition: "enterprise" });
      return json({ id: "o1", name: "Acme", created_at: AT });
    });
    renderPage();
    expect(
      await screen.findByText(
        /Couldn't load the operational limits\./,
        undefined,
        slow,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });
});
