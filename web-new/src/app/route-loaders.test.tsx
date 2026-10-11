import { QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";
import { renderWithProviders } from "@/test/render";
import { mockResizeObserver } from "@/test/resize-observer";

import { createQueryClient } from "./lib/query-client";
import type { Me } from "./lib/types";
import { createAppRouter } from "./router";

// What the blocked packages page had asked of the API at the moment it first rendered.
const atFirstRender: { listRequests: number | null } = { listRequests: null };
let requests: string[] = [];
const listRequests = () =>
  requests.filter((u) => u.includes("/security/blocked-artifacts?")).length;

vi.mock("./screens/blocked-packages", async (original) => {
  const real = await original<typeof import("./screens/blocked-packages")>();
  return {
    ...real,
    BlockedPackages: (props: Parameters<typeof real.BlockedPackages>[0]) => {
      atFirstRender.listRequests ??= listRequests();
      return <real.BlockedPackages {...props} />;
    },
  };
});

// The same for the package browser.
const browserAtFirstRender: { listRequests: number | null } = {
  listRequests: null,
};
const packageListRequests = () =>
  requests.filter((u) => /\/tenants\/t1\/artifacts\?/.test(u)).length;

vi.mock("./screens/package-browser", async (original) => {
  const real = await original<typeof import("./screens/package-browser")>();
  return {
    ...real,
    PackageBrowser: (props: Parameters<typeof real.PackageBrowser>[0]) => {
      browserAtFirstRender.listRequests ??= packageListRequests();
      return <real.PackageBrowser {...props} />;
    },
  };
});

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 1 },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
  name: "Ada Lovelace",
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubBackend() {
  requests = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      requests.push(input);
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/me") return json(me);
      if (p.endsWith("/tenants/mine")) {
        return json({
          data: [{ id: "t1", organization_id: "o1", name: "platform-team" }],
        });
      }
      if (p === "/api/v1/organizations") {
        return json({ data: [{ id: "o1", name: "Acme Corp" }] });
      }
      if (p === "/api/v1/tenants/t1/artifacts") {
        return json({ data: [], meta: { has_more: false } });
      }
      if (p.endsWith("/security/blocked-artifacts/abc")) {
        return json({
          id: "abc",
          tenant_id: "t1",
          ecosystem: "npm",
          name: "left-pad",
          version: "1.0.0",
          gate: "advisory",
          status: "active",
          reasons: [],
          reference_ids: [],
          first_blocked_at: "2026-10-01T00:00:00Z",
          last_blocked_at: "2026-10-01T00:00:00Z",
          block_count: 1,
          hidden_count: 0,
        });
      }
      if (p.endsWith("/security/blocked-artifacts")) {
        return json({ data: [], meta: { limit: 50, has_more: false } });
      }
      return json({ data: [] });
    }),
  );
}

function renderAt(path: string) {
  // The app's own client: its default freshness is what lets a page find the loader's request instead of repeating it.
  const client = createQueryClient();
  const router = createAppRouter(
    client,
    createMemoryHistory({ initialEntries: [path] }),
  );
  return renderWithProviders(
    <I18nProvider locale="en" syncDocument={false}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nProvider>,
    { providers: false },
  );
}

beforeEach(() => {
  atFirstRender.listRequests = null;
  browserAtFirstRender.listRequests = null;
  window.scrollTo = vi.fn();
  mockResizeObserver();
});
const realFetch = globalThis.fetch;
afterEach(() => {
  // Not vi.unstubAllGlobals(): that would also remove the observers the test setup stubs.
  globalThis.fetch = realFetch;
  vi.restoreAllMocks();
});

describe("route loaders", () => {
  it("blocked packages: the list is requested before the page renders, and the page does not ask again", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked");
    await screen.findByRole("heading", { level: 1, name: "Blocked packages" });
    await waitFor(() => expect(listRequests()).toBeGreaterThan(0));
    // The loader had already asked when the page first rendered.
    expect(atFirstRender.listRequests).toBe(1);
    // Give the page time to ask for itself; it finds the loader's request instead.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(listRequests()).toBe(1);
  });

  it("blocked packages: opening an entry's drawer does not ask for the list again", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked?entry=abc");
    // The open drawer makes the rest of the page inert, so wait on the requests, not on the heading.
    await waitFor(() => expect(listRequests()).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(listRequests()).toBe(1);
  });

  it.each([
    ["the landing page asks whether anything is cached", "/dashboard/packages"],
    ["a search asks for its results", "/dashboard/packages?q=left-pad"],
    [
      "a deep link to a package asks for its ecosystem's list",
      "/dashboard/packages?ecosystem=npm&name=left-pad",
    ],
  ])(
    "package browser: %s before the page renders, once",
    async (_name, path) => {
      stubBackend();
      renderAt(path);
      await waitFor(() => expect(packageListRequests()).toBeGreaterThan(0));
      await waitFor(() =>
        expect(browserAtFirstRender.listRequests).not.toBeNull(),
      );
      expect(browserAtFirstRender.listRequests).toBe(1);
      await new Promise((resolve) => setTimeout(resolve, 150));
      expect(packageListRequests()).toBe(1);
    },
  );

  it("blocked packages: a view that is not the ledger starts no list request", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked?view=exceptions");
    await screen.findByRole("heading", { level: 1, name: "Blocked packages" });
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(listRequests()).toBe(0);
  });
});
