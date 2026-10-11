import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { SelectOrganization } from "./select-organization";

// Fixture data.
const allow = [/^(octo|Octo Cat|Acme Corp|Zeta Labs|owner|viewer|AC|ZL)$/];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const info = {
  login: "octo",
  name: "Octo Cat",
  avatar_url: "",
  organizations: [
    { id: "o1", name: "Acme Corp", role: "owner", tenant_count: 3 },
    { id: "o2", name: "Zeta Labs", role: "viewer", tenant_count: 1 },
  ],
};

function stubApi(
  lookup: () => Response,
  choose: () => Response = () => json({ ok: true }),
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const p = new URL(input, "http://x").pathname;
      const method = init?.method ?? "GET";
      if (p === "/oauth/github/select-organization" && method === "GET")
        return lookup();
      if (p === "/oauth/github/select-organization") return choose();
      return json({}, 404);
    }),
  );
}

function renderPage(token = "tok") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <SelectOrganization token={token} />
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});
const slow = { timeout: 15_000 };

describe("Select organization under the pseudo-locale", () => {
  it("has no untranslated text in the list", async () => {
    stubApi(() => json(info));
    const { container } = renderPage();
    await waitFor(() => {
      if (!container.querySelector("[data-action=choose-organization]"))
        throw new Error("no list");
    }, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for an empty list", async () => {
    stubApi(() => json({ ...info, organizations: [] }));
    const { container } = renderPage();
    await waitFor(() => {
      if (!container.querySelector("[data-action=create-organization]"))
        throw new Error("no page");
    }, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for an unusable link", async () => {
    stubApi(() =>
      json({ error: { code: "bad_request", message: "bad" } }, 400),
    );
    const { container } = renderPage();
    await screen.findByRole("heading", {}, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text for a failed choice", async () => {
    stubApi(
      () => json(info),
      () => json({ error: { code: "internal_error", message: "boom" } }, 500),
    );
    const { container, user } = renderPage();
    await waitFor(() => {
      if (!container.querySelector("[data-action=choose-organization]"))
        throw new Error("no list");
    }, slow);
    await user.click(
      container.querySelector("[data-action=choose-organization]")!,
    );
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
