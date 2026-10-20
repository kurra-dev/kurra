import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { Onboarding } from "./onboarding";

// Fixture data.
const allow = [/^(octo|Octo Cat|Platform|admin|ada@acme\.test|Production)$/];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubApi(
  info: unknown,
  accept: () => Response = () => json({ ok: true }),
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const p = new URL(input, "http://x").pathname;
      const method = init?.method ?? "GET";
      if (p === "/oauth/github/onboarding" && method === "GET")
        return info === null
          ? json({ error: { code: "bad_request", message: "bad" } }, 400)
          : json(info);
      if (p === "/oauth/github/onboarding/accept-invite") return accept();
      return json({}, 404);
    }),
  );
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Onboarding token="tok" />
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

const info = {
  login: "octo",
  name: "Octo Cat",
  avatar_url: "",
  has_existing_membership: false,
};
const invite = {
  id: "inv1",
  tenant_name: "Platform",
  role: "admin",
  invited_by_email: "ada@acme.test",
  expires_at: "2099-01-01T00:00:00Z",
};

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});
const slow = { timeout: 15_000 };

// Buttons are found by their data-action: the pseudo-locale's accented labels are not worth matching.
const action = (name: string) =>
  waitFor(() => {
    const el = document.querySelector<HTMLElement>(`[data-action=${name}]`);
    if (!el) throw new Error(`no ${name}`);
    return el;
  }, slow);

describe("Onboarding under the pseudo-locale", () => {
  it("has no untranslated text in the invitation and the create form", async () => {
    stubApi({ ...info, pending_invite: invite });
    const { container, user } = renderPage();
    await action("accept-invite");
    expect(untranslatedText(container, { allow })).toEqual([]);
    await user.click(await action("create-instead"));
    await action("create-organization");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the create form and its note", async () => {
    stubApi(info);
    const { container } = renderPage();
    await action("create-organization");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text on an invite-only deployment", async () => {
    stubApi({ ...info, can_create_organization: false });
    const { container } = renderPage();
    await screen.findByRole("heading", { level: 1 }, slow);
    expect(
      container.querySelector("[data-slot=onboarding-no-invite]"),
    ).not.toBeNull();
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for an unusable link", async () => {
    stubApi(null);
    const { container } = renderPage();
    await screen.findByRole("heading", {}, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for a failed accept", async () => {
    stubApi({ ...info, pending_invite: invite }, () =>
      json({ error: { code: "not_found", message: "gone" } }, 404),
    );
    const { container, user } = renderPage();
    await user.click(await action("accept-invite"));
    await waitFor(
      () =>
        expect(
          container.querySelector("[data-slot=inline-alert]"),
        ).not.toBeNull(),
      slow,
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
