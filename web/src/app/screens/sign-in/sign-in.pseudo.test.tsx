import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { SignIn } from "./sign-in";
import { SIGN_IN_ERROR_CODES } from "./sign-in.messages";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubProviders(providers: unknown[] | number) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/oauth/providers")
        return typeof providers === "number"
          ? json({}, providers)
          : json({ data: providers });
      return json({}, 404);
    }),
  );
}

function renderPage(error?: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <SignIn next="/dashboard/" error={error} />
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

// The product's web address and the ecosystem names are fixed product names, not copy.
const allow = [
  /^kurra\.dev$/,
  /^(Alpine \(apk\)|Cargo|Composer|Docker|Go|Helm|Homebrew|Maven|NuGet|PyPI|RubyGems|Terraform)$/,
];

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});

describe("sign-in page under the pseudo-locale", () => {
  it("the page with the single sign-on button", async () => {
    stubProviders([
      {
        id: "sso",
        login_url: "/sso/0b6f3c1e-2a4d-4c8e-9f1a-7d2e5b8c9a01/login",
      },
    ]);
    const { container } = renderPage();
    await screen.findByRole("link");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("the page with the GitHub button: every word comes from the catalog", async () => {
    stubProviders([{ id: "github" }]);
    const { container } = renderPage();
    await screen.findByRole("link");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("no method configured", async () => {
    stubProviders([]);
    const { container } = renderPage();
    await screen.findByRole("heading", { level: 1 });
    await vi.waitFor(() =>
      expect(
        container.querySelector("[data-slot=inline-alert]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("the check failing", async () => {
    stubProviders(500);
    const { container } = renderPage();
    await screen.findByRole("button");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it.each(SIGN_IN_ERROR_CODES)("the %s failure message", async (code) => {
    stubProviders([{ id: "github" }]);
    const { container } = renderPage(code);
    await screen.findByRole("link");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
