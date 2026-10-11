import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { meQueryKey } from "../lib/auth";
import type { Me } from "../lib/types";

import { PersonaSwitcher } from "./persona-switcher";
import type { Persona } from "./personas-api";

const me: Me = {
  user_id: "u-admin",
  role: "admin",
  permissions: ["artifacts:read", "users:read"],
  tenant: {
    id: "t-default",
    name: "Default",
    slug: "default",
    max_upstreams: 5,
  },
  organization: { id: "o1", name: "Default" },
  org_role: null,
};

const persona = (over: Partial<Persona>): Persona => ({
  user_id: "u-admin",
  email: "admin@persona.kurra.local",
  tenant_id: "t-default",
  tenant_slug: "default",
  tenant_name: "Default",
  org_name: "Default",
  role_name: "admin",
  is_system: true,
  ...over,
});

const personas = [
  persona({}),
  persona({
    user_id: "u-pub",
    email: "publisher@persona.kurra.local",
    role_name: "publisher",
    is_system: false,
  }),
  persona({
    user_id: "u-org-auditor",
    email: "org-auditor@persona.kurra.local",
    role_name: "reader",
    org_role: "auditor",
  }),
  persona({
    user_id: "u-acme",
    email: "acme-admin@persona.kurra.local",
    tenant_id: "t-acme",
    tenant_slug: "acme-main",
    tenant_name: "Acme main",
    org_name: "Acme",
  }),
];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

function renderSwitcher(signedIn = true) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  if (signedIn) client.setQueryData(meQueryKey, me);
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <PersonaSwitcher />
    </QueryClientProvider>,
    { providers: false },
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("PersonaSwitcher", () => {
  it("shows the current role and tenant on the pill", () => {
    vi.stubGlobal("fetch", vi.fn());
    renderSwitcher();
    expect(
      screen.getByRole("button", { name: "admin @ default" }),
    ).toBeInTheDocument();
  });

  it("lists personas grouped by org and tenant, marking the current one and custom roles", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json({ data: personas })));
    const { user } = renderSwitcher();

    await user.click(screen.getByRole("button", { name: "admin @ default" }));

    expect(await screen.findByText(/Acme \/ Acme main/)).toBeInTheDocument();
    expect(screen.getByText(/Default \/ Default/)).toBeInTheDocument();
    const current = screen.getByRole("button", { name: /admin.*current/ });
    expect(current).toHaveAttribute("aria-current", "true");
    expect(
      screen.getByRole("button", { name: /publisher.*custom/ }),
    ).not.toHaveAttribute("aria-current");
  });

  it("shows a persona's enterprise org role", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json({ data: personas })));
    const { user } = renderSwitcher();

    await user.click(screen.getByRole("button", { name: "admin @ default" }));

    expect(
      await screen.findByRole("button", { name: /org-auditor.*org auditor/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /publisher.*custom/ }),
    ).not.toHaveTextContent("org ");
  });

  it("lists the effective permissions", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json({ data: personas })));
    const { user } = renderSwitcher();

    await user.click(screen.getByRole("button", { name: "admin @ default" }));
    await screen.findByText(/Acme \/ Acme main/);

    expect(screen.getByText("Effective permissions (2)")).toBeInTheDocument();
    expect(screen.getByText("users:read")).toBeInTheDocument();
  });

  it("posts the switch and reloads", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(json({ data: personas }))
      .mockResolvedValueOnce(json({ ok: true }));
    vi.stubGlobal("fetch", fetchMock);
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    const { user } = renderSwitcher();

    await user.click(screen.getByRole("button", { name: "admin @ default" }));
    await user.click(await screen.findByRole("button", { name: /acme-admin/ }));

    await waitFor(() => expect(reload).toHaveBeenCalled());
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(url).toBe("/oauth/devlogin/switch");
    expect(init.method).toBe("POST");
    expect(init.headers).toMatchObject({ "X-Kurra-Session": "1" });
    expect(JSON.parse(init.body as string)).toEqual({
      user_id: "u-acme",
      tenant_id: "t-acme",
    });
  });

  it("shows a hint when the server has no persona endpoints", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response("nope", { status: 404 })),
    );
    const { user } = renderSwitcher(false);

    await user.click(screen.getByRole("button", { name: "Dev personas" }));

    expect(await screen.findByText(/make dev-up /)).toBeInTheDocument();
  });

  it("reports a failed switch and stays put", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(json({ data: personas }))
      .mockResolvedValueOnce(new Response("{}", { status: 500 }));
    vi.stubGlobal("fetch", fetchMock);
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    const { user } = renderSwitcher();

    await user.click(screen.getByRole("button", { name: "admin @ default" }));
    await user.click(await screen.findByRole("button", { name: /publisher/ }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Switch failed");
    expect(reload).not.toHaveBeenCalled();
  });
});
