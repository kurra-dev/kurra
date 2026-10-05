import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { InvitationsSection } from "./invitations";

// Fixture data and shared components with their own catalogs.
const allow = [/^(Platform in Globex|admin|ada@globex\.test|Platform|Globex)$/];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubApi(list: unknown[], failList = false) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const p = new URL(input, "http://x").pathname;
      const method = init?.method ?? "GET";
      if (p === "/api/v1/me/invites" && method === "GET")
        return failList
          ? json({ error: { code: "internal_error", message: "x" } }, 500)
          : json({ data: list });
      if (p === "/api/v1/me/invites/i1/accept")
        return json({
          tenant_id: "t9",
          tenant_name: "Platform",
          organization_id: "o9",
          organization_name: "Globex",
          role: "admin",
        });
      return json({}, 404);
    }),
  );
}

const invite = {
  id: "i1",
  tenant_id: "t9",
  tenant_name: "Platform",
  organization_id: "o9",
  organization_name: "Globex",
  role: "admin",
  invited_by_email: "ada@globex.test",
  expires_at: "2099-01-01T00:00:00Z",
  created_at: "2026-09-01T10:00:00Z",
};

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <InvitationsSection zone="UTC" />
    </QueryClientProvider>,
    { toast: true, locale: "en-XA" },
  );
}

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});
const slow = { timeout: 15_000 };
const first = (selector: string) =>
  waitFor(() => {
    const el = document.querySelector<HTMLElement>(selector);
    if (!el) throw new Error(selector);
    return el;
  }, slow);

describe("Invitations under the pseudo-locale", () => {
  it("has no untranslated text in the list, the joined notice and the decline confirmation", async () => {
    stubApi([invite]);
    const { container, user } = renderSection();
    await first("[data-action=decline-invite]");
    expect(untranslatedText(container, { allow })).toEqual([]);

    await user.click(await first("[data-action=decline-invite]"));
    const dialog = await screen.findByRole("alertdialog", {}, slow);
    expect(untranslatedText(dialog, { allow })).toEqual([]);
    await user.keyboard("{Escape}");

    await user.click(await first("[data-action=accept-invite]"));
    await first("[data-action=switch-tenant]");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for the empty and error states", async () => {
    stubApi([]);
    const empty = renderSection();
    await first("[data-slot=empty-state]");
    expect(untranslatedText(empty.container, { allow })).toEqual([]);
    empty.unmount();

    stubApi([], true);
    const failed = renderSection();
    await waitFor(
      () =>
        expect(failed.container.querySelector("[role=alert]")).not.toBeNull(),
      slow,
    );
    expect(untranslatedText(failed.container, { allow })).toEqual([]);
  });
});
