import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { AuthProvider } from "../../lib/auth";
import { resetMultiFilterDetection } from "../../lib/queries/activity";
import type { Me } from "../../lib/types";
import { Activity } from "./activity";

const me: Me = {
  user_id: "u1",
  role: "owner",
  permissions: ["org_audit:read", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

// Fixture data, not copy: names, ids and recorded details that the page shows as they are.
const allow = [
  /^ada@acme\.test$/,
  /^platform-team$/,
  /^resource-\d+$/,
  /^detail \d+$/,
  /^[a-z]{1,2}\d$/,
  /^org_audit:read$/,
];

function stub(opts: { events?: boolean; fail?: boolean } = {}) {
  const now = Date.now();
  const events =
    opts.events === false
      ? []
      : [0, 1].map((i) => ({
          actor: "ua1",
          action: i ? "tenant.member.grant" : "registry.create",
          artifact: `resource-${i}`,
          detail: `detail ${i}`,
          tenant_id: "t1",
          organization_id: "o1",
          created_at: new Date(now - (i + 1) * 5 * 60_000).toISOString(),
        }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/activity")) {
        if (opts.fail)
          return json(
            { error: { code: "internal_error", message: "boom" } },
            500,
          );
        return json({
          data: events,
          meta: {
            has_more: false,
            available_actions: ["registry.create", "tenant.member.grant"],
            multi_filter: true,
          },
        });
      }
      if (p.endsWith("/members"))
        return json({
          data: [
            {
              email: "ada@acme.test",
              tenants: [
                {
                  tenant_id: "t1",
                  tenant_name: "platform-team",
                  user_id: "ua1",
                  role: "admin",
                },
              ],
            },
          ],
        });
      if (p.endsWith("/tenants"))
        return json({
          data: [
            {
              id: "t1",
              organization_id: "o1",
              name: "platform-team",
              slug: "p",
              max_upstreams: 1,
              created_at: "",
            },
          ],
        });
      if (p.endsWith("/entitlements")) return json({ audit_export: true });
      return json({}, 404);
    }),
  );
}

function renderPseudo(meOverride: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={meOverride}>
        <Activity search={{}} onSearchChange={() => undefined} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA", toast: true },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  resetMultiFilterDetection();
});

describe("activity under the pseudo-locale", () => {
  it("translates the page, a row detail and the export dialog", async () => {
    stub();
    const { container, user } = renderPseudo();
    await screen.findByText("resource-0");
    expect(untranslatedText(container, { allow })).toEqual([]);

    const toggle = screen
      .getAllByRole("button", { name: /\S/ })
      .find((b) => b.getAttribute("aria-expanded") === "false");
    expect(toggle).toBeDefined();
    await user.click(toggle!);
    expect(untranslatedText(container, { allow })).toEqual([]);

    const exportButton = container.querySelector(
      "[data-action-id=export] button",
    );
    expect(exportButton).not.toBeNull();
    await user.click(exportButton!);
    const dialog = await screen.findByRole("dialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
    expect(within(dialog).getAllByRole("radio").length).toBe(4);
  });

  it("translates the empty and the error states", async () => {
    stub({ events: false });
    const empty = renderPseudo();
    await waitFor(() =>
      expect(
        empty.container.querySelector("[data-slot=empty-state-title]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(empty.container, { allow })).toEqual([]);
    empty.unmount();

    stub({ fail: true });
    const failed = renderPseudo();
    await waitFor(
      () =>
        expect(
          failed.container.querySelector("[data-slot=table-error]"),
        ).not.toBeNull(),
      { timeout: 4000 },
    );
    expect(untranslatedText(failed.container, { allow })).toEqual([]);
    failed.unmount();
  });

  it("translates the locked state", async () => {
    stub();
    const { container } = renderPseudo({ ...me, permissions: [] });
    await screen.findByRole("heading", { level: 2 });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
