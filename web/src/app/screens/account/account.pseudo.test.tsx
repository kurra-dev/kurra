import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Account } from "./account";
import type { AccountSearch } from "./account-state";

const me: Me = {
  user_id: "u1",
  role: "publisher",
  permissions: [
    "artifacts:read",
    "npm:pull",
    "npm:publish",
    "tokens:self",
    "tokens:write",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: "owner",
  login: "ada",
  name: "Ada Lovelace",
  token_lifetime: { default_days: 30, max_days: 90 },
};

// Fixture data, and text owned by components that have their own catalogs or are not yet migrated.
const allow = [
  /^(Ada Lovelace|ada|u1|publisher|Acme|platform-team|token-1|new-token)$/,
  // Placeholders are browser and system names, which stay as they are; the joining word is translated.
  /^(Chrome|Firefox) \S+ (macOS|Windows)$/,
  /^203\.0\.113\.7$/,
  /^Pacific\/Auckland$/,
  // Event data: the resource is recorded text, and a code with no label shows as the recorded code.
  /^(upstream\.create|resource-0)$/,
  // Time zone names and UTC timestamps are formatted data.
  /^Browser time zone: .*$/,
  // The secret reveal step has its own catalog.
  /^(Reveal|Hide|Copy|Done|Reveal token|Token|Close|Token, masked)$/,
  // The period filter belongs to the Activity page and is shared with it.
  /^Period: .*$/,
  /^Last 24 hours$/,
  // The create dialog's own footer.
  /^Cancel$/,
  /^I have copied this token and stored it securely$/,
  /^Confirm that you copied the token to finish\.$/,
  // Permission keys and their catalog sentences, and registry names, come from the server.
  /^(artifacts:read|npm:pull|npm:publish|tokens:write)$/,
  /^About (artifacts:read|npm:pull|npm:publish|tokens:write)\.$/,
  /^(npm main|PyPI main|npm|PyPI)$/,
];

const CATALOG = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["tokens:write", "write", "tenant"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: `About ${key}.`,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const scope = {
  permissions: ["npm:pull"],
  registry_scope: "all",
  registry_ids: [],
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubApi() {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const p = new URL(input, "http://x").pathname;
      const method = init?.method ?? "GET";
      if (p === "/api/v1/me/tokens" && method === "GET")
        return json({
          data: [
            {
              id: "1",
              tenant_id: "t1",
              tenant_name: "platform-team",
              name: "token-1",
              role: "viewer",
              created_at: "2026-09-01T10:00:00Z",
              expires_at: "2020-01-01T00:00:00Z",
              scope,
            },
          ],
        });
      if (p === "/api/v1/me/tokens" && method === "POST")
        return json(
          {
            id: "2",
            tenant_id: "t1",
            tenant_name: "platform-team",
            name: "new-token",
            role: "viewer",
            plaintext: "kurra_0123456789abcdef",
            created_at: "2026-09-01T10:00:00Z",
            expires_at: "2026-12-01T00:00:00Z",
            scope,
          },
          201,
        );
      if (p === "/api/v1/permissions") return json({ data: CATALOG });
      if (p === "/api/v1/tenants/t1/registries")
        return json({
          data:
            new URL(input, "http://x").searchParams.get("kind") === "mirror"
              ? [
                  {
                    id: "reg-a",
                    tenant_id: "t1",
                    display_name: "npm main",
                    ecosystem: "npm",
                    kind: "mirror",
                    addressing: "path",
                    slug: "npm-main",
                    settings: {},
                    retention_days: 30,
                    state: "active",
                    created_at: "2026-09-01T10:00:00Z",
                    updated_at: "2026-09-01T10:00:00Z",
                  },
                ]
              : [],
          meta: { has_more: false },
        });
      if (p === "/api/v1/me/sessions")
        return json({
          data: [
            {
              id: "s1",
              user_agent:
                "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
              ip: "203.0.113.7",
              created_at: "2026-09-20T10:00:00Z",
              last_seen_at: "2026-09-29T10:00:00Z",
              is_current: true,
            },
            {
              id: "s2",
              user_agent:
                "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0",
              ip: "203.0.113.7",
              created_at: "2026-09-20T10:00:00Z",
              last_seen_at: "2026-09-29T10:00:00Z",
              is_current: false,
            },
          ],
        });
      if (p === "/api/v1/me/invites") return json({ data: [] });
      if (p === "/api/v1/me/activity")
        return json({
          data: [
            {
              action: "upstream.create",
              artifact: "resource-0",
              tenant_name: "platform-team",
              created_at: new Date().toISOString(),
            },
          ],
          meta: {
            has_more: false,
            available_actions: ["token.create", "upstream.create"],
          },
        });
      return json({}, 404);
    }),
  );
}

function AccountHarness({ initial }: { initial: AccountSearch }) {
  const [search, setSearch] = useState<AccountSearch>(initial);
  return (
    <Account search={search} onSearchChange={(patch) => setSearch(patch)} />
  );
}

function renderAccount(initial: AccountSearch = {}, current: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={current}>
        <AccountHarness initial={initial} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true, locale: "en-XA" },
  );
}

const realFetch = globalThis.fetch;
beforeEach(() => {
  toast.clear();
});
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});

describe("Account under the pseudo-locale", () => {
  it("has no untranslated text on the page", async () => {
    stubApi();
    const { container } = renderAccount();
    // The catalog loads asynchronously, so the first render can take a while on a busy machine.
    const slow = { timeout: 15_000 };
    await screen.findByText("token-1", {}, slow);
    await screen.findByText(/^Chrome .* macOS$/, {}, slow);
    await screen.findByText("resource-0", {}, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("translates both roles in the profile, with an organization role and without one", async () => {
    stubApi();
    for (const current of [me, { ...me, org_role: null }]) {
      const { container, unmount } = renderAccount({}, current);
      // The pseudo catalog loads asynchronously; the tree renders once it has.
      const profile = await waitFor(() => {
        const el = container.querySelector("[data-slot=account-profile]");
        expect(el).not.toBeNull();
        return el!;
      });
      // Seven facts: name, username, user ID, organization, organization role, current tenant, tenant role.
      expect(profile.querySelectorAll("dt")).toHaveLength(7);
      expect(untranslatedText(profile, { allow })).toEqual([]);
      unmount();
    }
  });

  it("has no untranslated text on the create token page", async () => {
    stubApi();
    const { container } = renderAccount({ form: "token" });
    const slow = { timeout: 15_000 };
    await screen.findByRole("checkbox", { name: /npm:pull/ }, slow);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text on the create token page with a registry chosen", async () => {
    stubApi();
    const { user, container } = renderAccount({ form: "token" });
    const slow = { timeout: 15_000 };
    await screen.findByRole("checkbox", { name: /npm:pull/ }, slow);
    await user.click(
      document.querySelector<HTMLElement>(
        "[data-field-name=registries] [role=combobox]",
      )!,
    );
    await user.click(await screen.findByRole("option", { name: /npm main/ }));
    await user.keyboard("{Escape}");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the new token dialog", async () => {
    stubApi();
    const { user, container } = renderAccount({ form: "token" });
    const slow = { timeout: 15_000 };
    await screen.findByRole("checkbox", { name: /npm:pull/ }, slow);
    await user.type(
      document.querySelector<HTMLInputElement>("input[name=name]")!,
      "ci",
    );
    await user.click(
      document.querySelector<HTMLElement>("button[type=submit]")!,
    );
    const dialog = await screen.findByRole("dialog", {}, slow);
    expect(untranslatedText(dialog, { allow })).toEqual([]);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the revoke confirmations", async () => {
    stubApi();
    const { user } = renderAccount();
    await screen.findByText("token-1");
    const row = screen.getByText("token-1").closest("[data-slot=table-row]")!;
    // The row's expand control also ends in the token name; Revoke is the last action in the row.
    const revoke = within(row as HTMLElement)
      .getAllByRole("button", { name: /token-1$/ })
      .at(-1)!;
    await user.click(revoke);
    const dialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
    await user.keyboard("{Escape}");

    await screen.findByText(/^Firefox .* Windows$/);
    const others = document.querySelector<HTMLElement>(
      "button[data-action=sign-out-others]",
    )!;
    await user.click(others);
    const sessionsDialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(sessionsDialog, { allow })).toEqual([]);
  });
});
