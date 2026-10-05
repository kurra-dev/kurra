import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { AuthorizeRequest } from "./request";
import { TerraformAuthorize } from "./terraform-authorize";

// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  title: "Authorize Terraform CLI",
  authorize: "Authorize Terraform CLI",
  deny: "Deny access",
  invalidTitle: "This login request can't be used",
  authorizeFailedTitle: "Couldn't authorize Terraform CLI",
  tenantSwitchFailed: "Couldn't switch tenant",
  returningApproved: "Access authorized. Returning to your terminal.",
  returningDenied: "Access denied. Returning to your terminal.",
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const apiError = (status: number, code: string, message: string) =>
  json({ error: { code, message } }, status);

const CHALLENGE = "c".repeat(43);
const request: AuthorizeRequest = {
  redirect_uri: "http://localhost:10000/callback",
  state: "state-123",
  client_id: "kurra-terraform-cli",
  code_challenge: CHALLENGE,
  code_challenge_method: "S256",
};
const CODE = "signed-code.signature";
const target = `http://localhost:10000/callback?code=${CODE}&state=state-123`;

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["artifacts:read", "tokens:read", "users:read"],
  tenant: {
    id: "t1",
    name: "platform-team",
    slug: "platform-team",
    max_upstreams: 10,
  },
  organization: { id: "o1", name: "Acme Corp" },
  login: "ada",
  name: "Ada Lovelace",
  token_lifetime: { default_days: 30, max_days: 90 },
};

const tenant = (id: string, name: string) => ({
  id,
  organization_id: "o1",
  name,
  slug: name,
  max_upstreams: 10,
  created_at: "2026-01-01T00:00:00Z",
});

interface World {
  /** Response to POST /oauth/terraform/authorize. */
  authorize?: () => Response | Promise<Response>;
  tenants?: ReturnType<typeof tenant>[];
  switchTenant?: () => Response;
}

function stubApi(world: World = {}) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (url.pathname === "/oauth/terraform/authorize" && method === "POST") {
      return world.authorize
        ? world.authorize()
        : json({ redirect_uri: target });
    }
    if (url.pathname === "/api/v1/organizations/o1/tenants/mine") {
      return json({ data: world.tenants ?? [tenant("t1", "platform-team")] });
    }
    if (/^\/api\/v1\/tenants\/[^/]+\/sessions$/.test(url.pathname)) {
      return world.switchTenant
        ? world.switchTenant()
        : json({ tenant_id: "t2" });
    }
    return json({ error: { code: "not_found", message: "no mock" } }, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const posts = (fn: ReturnType<typeof stubApi>, path: string) =>
  fn.mock.calls.filter(
    ([input, init]) =>
      new URL(input as string, "http://x").pathname === path &&
      (init as RequestInit | undefined)?.method === "POST",
  );

/** The error summary: an alert, and it takes focus when it appears. */
async function findFailure({ focused = true } = {}) {
  const alert = await waitFor(() => {
    const el = document.querySelector<HTMLElement>(
      "[data-slot=inline-alert][role=alert]",
    );
    if (!el) throw new Error("no failure alert");
    return el;
  });
  if (focused) await waitFor(() => expect(alert).toHaveFocus());
  return alert;
}

function renderPage(search: Partial<AuthorizeRequest> = {}, user: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={user}>
        <TerraformAuthorize search={{ ...request, ...search }} />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

const realFetch = globalThis.fetch;
const realLocation = window.location;
let assign: ReturnType<typeof vi.fn>;
let reload: ReturnType<typeof vi.fn>;
let location: { href: string; [key: string]: unknown };
beforeEach(() => {
  assign = vi.fn();
  reload = vi.fn();
  location = {
    ...realLocation,
    pathname: "/dashboard-new/terraform-authorize",
    search: "?redirect_uri=x",
    assign,
    reload,
  };
  Object.defineProperty(window, "location", {
    configurable: true,
    value: location,
  });
});
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
  Object.defineProperty(window, "location", {
    configurable: true,
    value: realLocation,
  });
});

describe("TerraformAuthorize consent", () => {
  it("says what the person is approving, in words", async () => {
    stubApi();
    renderPage();
    expect(
      screen.getByRole("heading", { level: 1, name: t.title }),
    ).toBeInTheDocument();
    expect(screen.getByText("Signed in as Ada Lovelace")).toBeInTheDocument();
    const list = screen.getByLabelText("What you're approving");
    expect(list).toHaveTextContent("Terraform or OpenTofu command line");
    expect(list).toHaveTextContent("platform-team");
    expect(list).toHaveTextContent("admin");
    expect(list).toHaveTextContent("The same as your own, 3 permissions");
    expect(list).toHaveTextContent("terraform login");
    expect(list).toHaveTextContent("Expires after 30 days");
    expect(list).toHaveTextContent("localhost:10000 on this computer");
    expect(screen.queryByText("Registry")).toBeNull();
  });

  it("names the registry when the login is for one", () => {
    stubApi();
    renderPage({ client_id: "kurra-terraform-cli:tf.example.com" });
    expect(screen.getByText("Registry")).toBeInTheDocument();
    expect(screen.getByText("tf.example.com")).toBeInTheDocument();
  });

  it("does not claim a lifetime the server did not state", () => {
    stubApi();
    renderPage({}, { ...me, token_lifetime: undefined });
    expect(
      screen.getByText("Set by your organization's token policy"),
    ).toBeInTheDocument();
  });

  it("starts at the heading, so Enter cannot approve by accident", () => {
    stubApi();
    renderPage();
    expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
  });

  it("reaches Authorize then Deny by keyboard", async () => {
    stubApi();
    const { user } = renderPage();
    await user.tab();
    expect(screen.getByRole("button", { name: t.authorize })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: t.deny })).toHaveFocus();
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderPage();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("approve", () => {
  it("posts the validated request and goes to the callback with the code", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.authorize }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith(target));
    expect(assign).toHaveBeenCalledTimes(1);
    const sent = posts(fn, "/oauth/terraform/authorize");
    expect(sent).toHaveLength(1);
    const [, init] = sent[0]!;
    expect(JSON.parse((init as RequestInit).body as string)).toEqual(request);
    expect((init as RequestInit).headers).toMatchObject({
      "X-Kurra-Session": "1",
    });
    expect(await screen.findByText(t.returningApproved)).toBeInTheDocument();
  });

  it("keeps the code and the challenge out of the page", async () => {
    stubApi();
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.authorize }));
    await waitFor(() => expect(assign).toHaveBeenCalled());
    const text = document.body.textContent ?? "";
    expect(text).not.toContain(CODE);
    expect(text).not.toContain(CHALLENGE);
    expect(text).not.toContain("state-123");
    expect(document.body.innerHTML).not.toContain(CODE);
  });

  it("cannot be submitted twice while in flight or after it succeeded", async () => {
    let release: (r: Response) => void = () => {};
    const fn = stubApi({
      authorize: () => new Promise<Response>((resolve) => (release = resolve)),
    });
    const { user } = renderPage();
    const button = screen.getByRole("button", { name: t.authorize });
    await user.click(button);
    await user.click(button);
    expect(posts(fn, "/oauth/terraform/authorize")).toHaveLength(1);
    expect(screen.getByRole("button", { name: t.deny })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: t.deny }));
    expect(assign).not.toHaveBeenCalled();
    release(json({ redirect_uri: target }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("button", { name: t.authorize })).toBeNull();
    expect(screen.queryByRole("button", { name: t.deny })).toBeNull();
    expect(posts(fn, "/oauth/terraform/authorize")).toHaveLength(1);
  });

  it.each([
    ["another host", "http://evil.example.com:10000/callback?code=c&state=s"],
    ["another port", "http://localhost:10001/callback?code=c&state=s"],
    ["another path", "http://localhost:10000/steal?code=c&state=s"],
    ["not a callback at all", "https://evil.example.com/"],
  ])(
    "never navigates to an answer that points to %s",
    async (_name, redirect) => {
      stubApi({ authorize: () => json({ redirect_uri: redirect }) });
      const { user } = renderPage();
      await user.click(screen.getByRole("button", { name: t.authorize }));
      expect(
        await screen.findByText(t.authorizeFailedTitle),
      ).toBeInTheDocument();
      expect(assign).not.toHaveBeenCalled();
      expect(screen.getByRole("button", { name: t.authorize })).toBeEnabled();
    },
  );

  it("sends the person to sign in again, keeping the request, when the session ended (401)", async () => {
    stubApi({
      authorize: () => apiError(401, "unauthorized", "session expired"),
    });
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.authorize }));
    await waitFor(() => expect(location.href).toContain("/dashboard/?next="));
    expect(decodeURIComponent(location.href)).toContain(
      "/dashboard-new/terraform-authorize?redirect_uri=x",
    );
    expect(assign).not.toHaveBeenCalled();
  });

  it("shows the server's own words when another tenant owns the registry (403) and allows a retry", async () => {
    stubApi({
      authorize: () =>
        apiError(
          403,
          "forbidden",
          "you are signed in to a different tenant than the one that owns this registry",
        ),
    });
    const { user } = renderPage({
      client_id: "kurra-terraform-cli:tf.example.com",
    });
    await user.click(screen.getByRole("button", { name: t.authorize }));
    const alert = await findFailure();
    expect(alert).toHaveTextContent(t.authorizeFailedTitle);
    expect(alert).toHaveTextContent("a different tenant");
    expect(assign).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: t.authorize })).toBeEnabled();
  });

  it("explains a server error in plain words and lets the person try again", async () => {
    let calls = 0;
    stubApi({
      authorize: () =>
        ++calls === 1
          ? apiError(500, "internal_error", "boom")
          : json({ redirect_uri: target }),
    });
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.authorize }));
    const alert = await findFailure();
    expect(alert).toHaveTextContent(t.authorizeFailedTitle);
    expect(alert).not.toHaveTextContent("boom");
    await user.click(screen.getByRole("button", { name: t.authorize }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith(target));
  });

  it("shows the request as unusable when the server refuses it (400), with no way to retry", async () => {
    stubApi({
      authorize: () =>
        apiError(400, "validation_error", "invalid login request"),
    });
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.authorize }));
    expect(
      await screen.findByRole("heading", { name: t.invalidTitle }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: t.authorize })).toBeNull();
    expect(assign).not.toHaveBeenCalled();
  });
});

describe("deny", () => {
  it("goes to the callback with access_denied and the state, and posts nothing", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    await user.click(screen.getByRole("button", { name: t.deny }));
    expect(assign).toHaveBeenCalledTimes(1);
    const url = new URL(assign.mock.calls[0]![0] as string);
    expect(url.origin).toBe("http://localhost:10000");
    expect(url.pathname).toBe("/callback");
    expect(url.searchParams.get("error")).toBe("access_denied");
    expect(url.searchParams.get("state")).toBe("state-123");
    expect(url.searchParams.has("code")).toBe(false);
    expect(posts(fn, "/oauth/terraform/authorize")).toHaveLength(0);
    expect(await screen.findByText(t.returningDenied)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: t.authorize })).toBeNull();
  });
});

describe("a request that cannot be used", () => {
  it.each([
    [
      "no redirect address",
      { redirect_uri: "" },
      /missing required information/,
    ],
    ["no state", { state: "" }, /missing required information/],
    ["an unknown client", { client_id: "other" }, /doesn't recognize/],
    [
      "plain PKCE",
      { code_challenge_method: "plain" },
      /security check kurra requires/,
    ],
    [
      "a short challenge",
      { code_challenge: "abc" },
      /security check kurra requires/,
    ],
    [
      "a callback on another host",
      { redirect_uri: "http://evil.example.com:10000/cb" },
      /isn't on this computer/,
    ],
    [
      "a callback over https",
      { redirect_uri: "https://localhost:10000/cb" },
      /isn't on this computer/,
    ],
    [
      "a callback with a port outside the range",
      { redirect_uri: "http://localhost:80/cb" },
      /isn't on this computer/,
    ],
    [
      "a callback hiding another host in the user part",
      { redirect_uri: "http://localhost:10000@evil.example.com/" },
      /isn't on this computer/,
    ],
    [
      "a javascript address",
      { redirect_uri: "javascript:alert(1)" },
      /isn't on this computer/,
    ],
  ])(
    "refuses %s: a clear error, no buttons, no request, no redirect",
    (_n, search, words) => {
      const fn = stubApi();
      renderPage(search);
      expect(
        screen.getByRole("heading", { level: 1, name: t.invalidTitle }),
      ).toBeInTheDocument();
      expect(
        document.querySelector("[data-slot=terraform-authorize-invalid]"),
      ).toHaveTextContent(words);
      expect(screen.queryByRole("button", { name: t.authorize })).toBeNull();
      expect(screen.queryByRole("button", { name: t.deny })).toBeNull();
      expect(fn).not.toHaveBeenCalled();
      expect(assign).not.toHaveBeenCalled();
    },
  );

  it("offers one way out, to the console", async () => {
    stubApi();
    const { user } = renderPage({ state: "" });
    await user.click(screen.getByRole("button", { name: "Open kurra" }));
    expect(assign).toHaveBeenCalledWith("/dashboard-new/");
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderPage({ client_id: "nope" });
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("tenants", () => {
  it("shows no chooser when the person has one tenant", async () => {
    stubApi();
    renderPage();
    await waitFor(() =>
      expect(screen.getByText("platform-team")).toBeVisible(),
    );
    expect(screen.queryByRole("combobox")).toBeNull();
  });

  it("lets a person with several tenants choose, then reloads the same request in that tenant", async () => {
    const fn = stubApi({
      tenants: [tenant("t1", "platform-team"), tenant("t2", "data-eng")],
    });
    const { user } = renderPage();
    const chooser = await screen.findByRole("combobox", {
      name: /Tenant for the token/,
    });
    expect(chooser).toHaveTextContent("platform-team");
    await user.click(chooser);
    await user.click(await screen.findByRole("option", { name: "data-eng" }));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(posts(fn, "/api/v1/tenants/t2/sessions")).toHaveLength(1);
    expect(posts(fn, "/oauth/terraform/authorize")).toHaveLength(0);
    expect(assign).not.toHaveBeenCalled();
  });

  it("says so when switching fails, and approves nothing", async () => {
    stubApi({
      tenants: [tenant("t1", "platform-team"), tenant("t2", "data-eng")],
      switchTenant: () => apiError(403, "forbidden", "no access"),
    });
    const { user } = renderPage();
    await user.click(
      await screen.findByRole("combobox", { name: /Tenant for the token/ }),
    );
    await user.click(await screen.findByRole("option", { name: "data-eng" }));
    // Radix gives focus back to the chooser as it closes, so focus is not asserted here.
    const alert = await findFailure({ focused: false });
    expect(alert).toHaveTextContent(t.tenantSwitchFailed);
    expect(reload).not.toHaveBeenCalled();
    expect(
      within(document.body).getByRole("button", { name: t.authorize }),
    ).toBeEnabled();
  });
});
