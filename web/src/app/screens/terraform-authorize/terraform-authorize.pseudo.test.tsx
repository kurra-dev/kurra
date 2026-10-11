import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { AuthorizeRequest } from "./request";
import { TerraformAuthorize } from "./terraform-authorize";

// Fixture data and text that is never translated: names, commands, addresses.
const allow = [
  /^(Ada Lovelace|Acme Corp|platform-team|admin|terraform login|tf\.example\.com|localhost:10000)$/,
];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["artifacts:read", "tokens:self"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 1 },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
  name: "Ada Lovelace",
  token_lifetime: { default_days: 30, max_days: 90 },
};
const request: AuthorizeRequest = {
  redirect_uri: "http://localhost:10000/callback",
  state: "s",
  client_id: "kurra-terraform-cli:tf.example.com",
  code_challenge: "c".repeat(43),
  code_challenge_method: "S256",
};

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});

function renderPage(search: Partial<AuthorizeRequest> = {}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/oauth/terraform/authorize" && init?.method === "POST") {
        return json(
          { error: { code: "internal_error", message: "boom" } },
          500,
        );
      }
      if (p.endsWith("/tenants/mine")) {
        return json({
          data: [
            { id: "t1", organization_id: "o1", name: "platform-team" },
            { id: "t2", organization_id: "o1", name: "data-eng" },
          ],
        });
      }
      return json({}, 404);
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <TerraformAuthorize search={{ ...request, ...search }} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

describe("TerraformAuthorize under the pseudo-locale", () => {
  it("has no untranslated text in the consent, with the tenant chooser", async () => {
    const { container } = renderPage();
    await waitFor(() =>
      expect(container.querySelector("[role=combobox]")).not.toBeNull(),
    );
    expect(
      untranslatedText(container, { allow: [...allow, /^data-eng$/] }),
    ).toEqual([]);
  });

  it("has no untranslated text after a failed approval", async () => {
    const { container, user } = renderPage();
    const button = await waitFor(() => {
      const el = document.querySelector<HTMLElement>("[data-action=authorize]");
      if (!el) throw new Error("no authorize");
      return el;
    });
    await user.click(button);
    await waitFor(() =>
      expect(
        container.querySelector("[data-slot=inline-alert]"),
      ).not.toBeNull(),
    );
    expect(
      untranslatedText(container, { allow: [...allow, /^data-eng$/] }),
    ).toEqual([]);
  });

  it.each(["", "client", "pkce", "callback"])(
    "has no untranslated text for an unusable request (%s)",
    async (kind) => {
      const search: Partial<AuthorizeRequest> =
        kind === ""
          ? { state: "" }
          : kind === "client"
            ? { client_id: "x" }
            : kind === "pkce"
              ? { code_challenge_method: "plain" }
              : { redirect_uri: "http://evil.example.com:10000/" };
      const { container } = renderPage(search);
      await screen.findByRole("heading", { level: 1 });
      expect(untranslatedText(container, { allow })).toEqual([]);
    },
  );
});
