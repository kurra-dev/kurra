import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";
import { renderWithProviders } from "@/test/render";
import { mockResizeObserver } from "@/test/resize-observer";

import { APIError } from "./lib/api";
import type { Me } from "./lib/types";
import { createAppRouter } from "./router";

// One page is made to fail on demand: the credentials screen throws what `renderFailure` holds.
const failure: { error: unknown } = { error: null };
vi.mock("./screens/credentials", async (original) => ({
  ...(await original<typeof import("./screens/credentials")>()),
  Credentials: () => {
    if (failure.error) throw failure.error;
    return <p>credentials page</p>;
  },
}));

const baseMe: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read", "artifacts:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
  name: "Ada Lovelace",
};

type Backend = {
  me: Me | number;
  tenants?: number;
  /** The caller's own tenants (tenants/mine); defaults to platform-team. */
  mine?: { id: string; organization_id: string; name: string }[];
};

// An organization session: an organization role, no tenant.
const orgMe: Me = {
  ...baseMe,
  role: null,
  tenant: null,
  org_role: "owner",
  permissions: ["org_settings:read", "org_tenants:read"],
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function stubBackend({
  me,
  tenants = 200,
  mine = [{ id: "t1", organization_id: "o1", name: "platform-team" }],
}: Backend) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/me") {
        return typeof me === "number" ? json({}, me) : json(me);
      }
      if (p.endsWith("/tenants/mine")) {
        return tenants === 200 ? json({ data: mine }) : json({}, tenants);
      }
      if (p === "/oauth/providers") return json({ data: [{ id: "github" }] });
      return json({ data: [] });
    }),
  );
}

let router: ReturnType<typeof createAppRouter>;

function renderAt(path: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  router = createAppRouter(
    client,
    createMemoryHistory({ initialEntries: [path] }),
  );
  // The route tree mounts the design-system providers itself, so the shared test providers are off.
  return renderWithProviders(
    <I18nProvider locale="en" syncDocument={false}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nProvider>,
    { providers: false },
  );
}

// The menu renders twice (sidebar and drawer), so take the first.
const nav = () =>
  screen.queryAllByRole("navigation", { name: "Primary" })[0] ?? null;
const h1 = (name: string) =>
  screen.findByRole("heading", { level: 1, name }, { timeout: 4000 });

beforeEach(() => {
  failure.error = null;
  window.scrollTo = vi.fn();
  mockResizeObserver();
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("router wiring", () => {
  it("unknown address, signed in: the 404 page inside the frame", async () => {
    stubBackend({ me: baseMe });
    renderAt("/dashboard/nope/at/all");
    await h1("Page not found");
    expect(nav()).not.toBeNull();
    expect(screen.getAllByRole("main")).toHaveLength(1);
  });

  it("unknown address, signed out: the bare 404 page, no frame", async () => {
    stubBackend({ me: 401 });
    renderAt("/dashboard/nope");
    await h1("Page not found");
    expect(nav()).toBeNull();
    expect(document.querySelector('[data-slot="error-page"]')).toHaveAttribute(
      "data-chrome",
      "bare",
    );
  });

  it("a thrown render error: the 500 page inside the frame, the error logged but not shown", async () => {
    stubBackend({ me: baseMe });
    const log = vi.spyOn(console, "error").mockImplementation(() => { });
    failure.error = new Error("kaboom internal detail");
    renderAt("/dashboard/registry/credentials");
    await h1("Something went wrong");
    expect(nav()).not.toBeNull();
    expect(document.body.textContent).not.toContain("kaboom");
    expect(log.mock.calls.some((c) => c.some((a) => a === failure.error))).toBe(
      true,
    );
  });

  it("an API 503 while a page renders: the unavailable page inside the frame", async () => {
    stubBackend({ me: baseMe });
    vi.spyOn(console, "error").mockImplementation(() => { });
    failure.error = new APIError(503, "unknown", "down");
    renderAt("/dashboard/registry/credentials");
    await h1("Kurra can't reach the server");
    expect(nav()).not.toBeNull();
  });

  it("an API 403 while a page renders: the 403 page", async () => {
    stubBackend({ me: baseMe });
    vi.spyOn(console, "error").mockImplementation(() => { });
    failure.error = new APIError(403, "forbidden", "no");
    renderAt("/dashboard/registry/credentials");
    await h1("You don't have access to this page");
  });

  it("an API 401 while a page renders: the 401 page", async () => {
    stubBackend({ me: baseMe });
    vi.spyOn(console, "error").mockImplementation(() => { });
    failure.error = new APIError(401, "unauthorized", "gone");
    window.history.replaceState({}, "", "/dashboard/registry/credentials");
    renderAt("/dashboard/registry/credentials");
    await h1("You're signed out");
    window.history.replaceState({}, "", "/");
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      expect.stringContaining("/dashboard/sign-in?next="),
    );
  });

  it("the identity call failing with 503: the unavailable page, not a sign-in redirect", async () => {
    stubBackend({ me: 503 });
    const loc = { href: "", pathname: "/", search: "", origin: "http://x" };
    vi.stubGlobal("location", loc);
    renderAt("/dashboard/packages");
    await h1("Kurra can't reach the server");
    expect(nav()).toBeNull();
    expect(loc.href).toBe("");
  });

  it("the tenant list failing with 503: the frame gives way to the unavailable page", async () => {
    stubBackend({ me: baseMe, tenants: 503 });
    renderAt("/dashboard/registry/credentials");
    await h1("Kurra can't reach the server");
    expect(nav()).toBeNull();
  });

  it("a gated page without the permission: 403 inside the frame, naming the area", async () => {
    stubBackend({ me: { ...baseMe, permissions: ["artifacts:read"] } });
    renderAt("/dashboard/compliance/blocked");
    await h1("You don't have access to this page");
    expect(nav()).not.toBeNull();
    expect(
      screen.getByText(/Your account can't use Blocked packages\./),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Permission needed: governance:read"),
    ).toBeVisible();
  });

  it("a gated page with the permission renders", async () => {
    stubBackend({ me: baseMe });
    renderAt("/dashboard/compliance/blocked");
    await waitFor(() =>
      expect(
        screen.queryByRole("heading", {
          name: "You don't have access to this page",
        }),
      ).toBeNull(),
    );
    await screen.findByRole("heading", { level: 1 }, { timeout: 4000 });
    expect(screen.queryByText("Permission needed: governance:read")).toBeNull();
  });

  it("signed out on a page: a full navigation to this app's sign-in, keeping the address", async () => {
    stubBackend({ me: 401 });
    const loc = { href: "", pathname: "/", search: "", origin: "http://x" };
    vi.stubGlobal("location", loc);
    renderAt("/dashboard/packages?q=lodash");
    await waitFor(() =>
      expect(loc.href).toBe(
        "/dashboard/sign-in?next=%2Fdashboard%2Fpackages%3Fq%3Dlodash",
      ),
    );
    expect(screen.queryByText("Error 401")).toBeNull();
  });

  it("the sign-in page, signed out: the bare page with the GitHub link", async () => {
    stubBackend({ me: 401 });
    renderAt("/dashboard/sign-in?next=%2Fdashboard%2Fpackages");
    await h1("Sign in to Kurra");
    expect(nav()).toBeNull();
    expect(
      await screen.findByRole("link", { name: "Continue with GitHub" }),
    ).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2Fpackages",
    );
  });

  it("the sign-in page drops a next outside the consoles", async () => {
    stubBackend({ me: 401 });
    renderAt("/dashboard/sign-in?next=%2F%2Fevil.example");
    await h1("Sign in to Kurra");
    expect(
      await screen.findByRole("link", { name: "Continue with GitHub" }),
    ).toHaveAttribute("href", "/oauth/github/login?next=%2Fdashboard%2F");
  });

  it("the sign-in page, signed in with a next: a full navigation to it", async () => {
    stubBackend({ me: baseMe });
    const loc = {
      href: "",
      pathname: "/",
      search: "",
      origin: "http://x",
      replace: vi.fn(),
    };
    vi.stubGlobal("location", loc);
    renderAt("/dashboard/sign-in?next=%2Fdashboard%2Fpackages%3Fq%3Dx");
    await waitFor(() =>
      expect(loc.replace).toHaveBeenCalledWith("/dashboard/packages?q=x"),
    );
  });

  it("an organization session on a tenant page: the No tenant page inside the frame, nothing of the page", async () => {
    stubBackend({ me: orgMe, mine: [] });
    renderAt("/dashboard/registry/credentials");
    await h1("You're not in a tenant yet");
    expect(nav()).not.toBeNull();
    expect(screen.queryByText("credentials page")).toBeNull();
    expect(
      screen.getByRole("link", { name: "Go to Organization settings" }),
    ).toHaveAttribute("href", "/dashboard/organization/settings");
    expect(screen.queryByRole("button", { name: /^Switch to / })).toBeNull();
    // Nothing tenant scoped was asked for.
    const calls = vi.mocked(fetch).mock.calls.map((c) => String(c[0]));
    expect(calls.some((u) => u.includes("/api/v1/tenants/"))).toBe(false);
  });

  it("an organization session given a tenant since signing in: the No tenant page offers to switch into it", async () => {
    stubBackend({ me: orgMe });
    renderAt("/dashboard/compliance/blocked");
    await h1("You're not in a tenant yet");
    expect(
      await screen.findByRole("button", { name: "Switch to platform-team" }),
    ).toBeVisible();
  });

  it("an API 403 no_tenant while a page renders: the No tenant page", async () => {
    stubBackend({ me: baseMe });
    vi.spyOn(console, "error").mockImplementation(() => {});
    failure.error = new APIError(403, "no_tenant", "this needs a tenant");
    renderAt("/dashboard/registry/credentials");
    await h1("You're not in a tenant yet");
  });

  it("an organization session at the app's home: on to Organization settings, not Search", async () => {
    stubBackend({ me: orgMe, mine: [] });
    renderAt("/dashboard/");
    await waitFor(
      () =>
        expect(router.state.location.pathname).toMatch(
          /\/organization\/settings$/,
        ),
      { timeout: 4000 },
    );
    expect(
      screen.queryByRole("heading", { name: "You're not in a tenant yet" }),
    ).toBeNull();
  });

  it("the sign-in page, signed in with no next: on to the app's home", async () => {
    stubBackend({ me: baseMe });
    renderAt("/dashboard/sign-in");
    await waitFor(() => expect(nav()).not.toBeNull(), { timeout: 4000 });
    expect(
      screen.queryByRole("heading", { name: "Sign in to Kurra" }),
    ).toBeNull();
  });
});
