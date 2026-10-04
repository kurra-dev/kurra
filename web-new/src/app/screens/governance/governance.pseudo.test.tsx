import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { configure, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { GovernanceOverride } from "../../lib/types-shell";
import { Governance } from "./governance";

configure({ asyncUtilTimeout: 5000 });
vi.setConfig({ testTimeout: 20_000 });

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read", "governance:write"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const OVERRIDES: GovernanceOverride[] = [
  {
    ecosystem: "npm",
    name: "left-pad",
    version: "1.3.0",
    decision: "quarantine",
    reason: "fixture reason",
    set_by: "u-ada",
    set_by_id: "u-ada",
    set_by_name: "ada@example.com",
    set_at: "2026-09-29T11:00:00Z",
  },
  {
    ecosystem: "npm",
    name: "colors",
    decision: "block",
    set_at: "2026-09-29T10:00:00Z",
  },
];

function stub(
  opts: {
    licensed?: boolean;
    overrides?: GovernanceOverride[];
    failList?: boolean;
  } = {},
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = new URL(input, "http://x");
      if (url.pathname.endsWith("/entitlements"))
        return json({ artifact_governance: opts.licensed ?? true });
      if (url.pathname.endsWith("/artifacts/governance")) {
        if (opts.failList)
          return json(
            { error: { code: "internal_error", message: "boom" } },
            500,
          );
        return json({
          data: opts.overrides ?? OVERRIDES,
          meta: { total: 2, has_more: false, batch: true },
        });
      }
      return json({}, 404);
    }),
  );
}

const realFetch = globalThis.fetch;
afterEach(() => vi.stubGlobal("fetch", realFetch));

const ALLOW = [
  "left-pad",
  "colors",
  "1.3.0",
  "npm",
  "ada@example.com",
  "fixture reason",
  /^left-pad 1\.3\.0$/,
  /^colors, /,
  /^(Clear decision on|Block) left-pad 1\.3\.0$/,
  /^Clear decision on colors$/,
  // Owned by the shared activity filters, not this screen.
  "Any",
];

function renderPage(who: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <Governance search={{}} onSearchChange={() => undefined} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true, locale: "en-XA" },
  );
}

describe("pseudo-locale", () => {
  it("renders the list, the row detail and the Clear dialog without untranslated text", async () => {
    stub();
    const { container, user } = renderPage();
    await screen.findByRole("radiogroup");
    await screen.findByText("left-pad");
    const table = screen.getByRole("table", { name: /.+/ });
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);

    const row = screen
      .getByText("left-pad")
      .closest("[role=row]") as HTMLElement;
    // The first button of a row is its expander.
    await user.click(within(row).getAllByRole("button")[0]!);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);

    // Block comes before Clear in the row.
    await user.click(
      within(table)
        .getAllByRole("button", { name: /left-pad 1\.3\.0$/ })
        .at(-1)!,
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });

  it("renders the plan-locked state without untranslated text", async () => {
    stub({ licensed: false });
    const { container } = renderPage();
    await screen.findByRole("link", { name: /.+/ });
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("renders the permission-locked state without untranslated text", async () => {
    stub();
    const { container } = renderPage({ ...me, permissions: [] });
    await screen.findByRole("heading", { level: 2 });
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("renders the empty state and the load error without untranslated text", async () => {
    stub({ overrides: [] });
    const first = renderPage();
    await screen.findByRole("link", { name: /.+/ });
    expect(untranslatedText(first.container, { allow: ALLOW })).toEqual([]);
    first.unmount();

    stub({ failList: true });
    const second = renderPage();
    await screen.findByRole("alert");
    expect(untranslatedText(second.container, { allow: ALLOW })).toEqual([]);
  });
});
