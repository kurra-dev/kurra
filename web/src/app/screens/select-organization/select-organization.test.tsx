import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import type { SelectOrganizationInfo } from "../../lib/queries/select-organization";
import { SelectOrganization } from "./select-organization";

// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  signedInAs: "Signed in as octo",
  memberOf: "via GitHub, member of 3 organizations",
  title: "Choose an organization",
  createNew: "Create an organization",
  signInAgain: "Sign in again",
  invalidTitle: "This sign-in link can't be used",
  expiredTitle: "Your sign-in has expired",
  goneTitle: "That organization isn't available",
  chooseFailedTitle: "Couldn't open the organization",
  createFailedTitle: "Couldn't start a new organization",
  loadFailedTitle: "Couldn't load your organizations",
};

const TOKEN = "secret-token-value";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const apiError = (status: number, code: string, message: string) =>
  json({ error: { code, message } }, status);

const info: SelectOrganizationInfo = {
  login: "octo",
  name: "Octo Cat",
  avatar_url: "",
  organizations: [
    { id: "o2", name: "Zeta Labs", role: "viewer", tenant_count: 1 },
    { id: "o1", name: "Acme Corp", role: "owner", tenant_count: 3 },
    { id: "o3", name: "Mid Co", role: "", tenant_count: 2 },
  ],
};

interface World {
  info?: SelectOrganizationInfo;
  infoResponse?: () => Response;
  choose?: () => Response | Promise<Response>;
  create?: () => Response | Promise<Response>;
}

const BASE = "/oauth/github/select-organization";

function stubApi(world: World = {}) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (url.pathname === BASE && method === "GET")
      return world.infoResponse
        ? world.infoResponse()
        : json(world.info ?? info);
    if (url.pathname === BASE && method === "POST")
      return (world.choose ?? (() => json({ ok: true })))();
    if (url.pathname === `${BASE}/new-organization` && method === "POST")
      return (world.create ?? (() => json({ onboarding_token: "onb-1" })))();
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const posts = (fn: ReturnType<typeof stubApi>, path: string) =>
  fn.mock.calls.filter(
    ([url, init]) =>
      new URL(String(url), "http://x").pathname === path &&
      (init as RequestInit | undefined)?.method === "POST",
  );
const body = (call: unknown[]) =>
  JSON.parse(String((call[1] as RequestInit).body));

function renderPage(token = TOKEN, onTokenRead?: () => void) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <SelectOrganization token={token} onTokenRead={onTokenRead} />
    </QueryClientProvider>,
  );
}

const realFetch = globalThis.fetch;
const realLocation = window.location;
let assign: ReturnType<typeof vi.fn>;
beforeEach(() => {
  assign = vi.fn();
  Object.defineProperty(window, "location", {
    configurable: true,
    value: { ...realLocation, assign },
  });
});
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
  Object.defineProperty(window, "location", {
    configurable: true,
    value: realLocation,
  });
});

const row = (name: RegExp) => screen.findByRole("button", { name });

describe("Select organization list", () => {
  it("lists the organizations sorted by name with role and tenant count, who is signing in, and one primary-free hierarchy", async () => {
    stubApi();
    renderPage();
    expect(await screen.findByText(t.signedInAs)).toBeInTheDocument();
    expect(screen.getByText(t.memberOf)).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: t.title }),
    ).toBeInTheDocument();
    const rows = screen.getAllByRole("button", { name: /tenant/ });
    expect(rows.map((r) => r.textContent)).toEqual([
      "ACAcme Corpowner, 3 tenants",
      "MCMid Co2 tenants",
      "ZLZeta Labsviewer, 1 tenant",
    ]);
    expect(screen.getByRole("list", { name: "Organizations" })).toBeVisible();
    expect(
      screen.getByRole("button", { name: t.createNew }),
    ).toBeInTheDocument();
    expect(document.title).toBe("Choose an organization | Kurra");
  });

  it("moves focus to the heading on arrival", async () => {
    stubApi();
    renderPage();
    const heading = await screen.findByRole("heading", { level: 1 });
    await waitFor(() => expect(heading).toHaveFocus());
  });

  it("choosing one posts the token and the id, then enters the app", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    await user.click(await row(/Acme Corp/));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
    const sent = posts(fn, BASE);
    expect(sent).toHaveLength(1);
    expect(body(sent[0]!)).toEqual({ token: TOKEN, organization_id: "o1" });
  });

  it("is reachable and operable by keyboard", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const first = await row(/Acme Corp/);
    first.focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    expect(posts(fn, BASE)).toHaveLength(1);
  });

  it("cannot be submitted twice, or into two organizations, while in flight or after success", async () => {
    let release: (r: Response) => void = () => {};
    const fn = stubApi({
      choose: () => new Promise<Response>((resolve) => (release = resolve)),
    });
    const { user } = renderPage();
    const acme = await row(/Acme Corp/);
    await user.click(acme);
    await user.click(acme);
    await user.click(screen.getByRole("button", { name: /Zeta Labs/ }));
    await user.click(screen.getByRole("button", { name: t.createNew }));
    expect(posts(fn, BASE)).toHaveLength(1);
    expect(posts(fn, `${BASE}/new-organization`)).toHaveLength(0);
    release(json({ ok: true }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    await user.click(screen.getByRole("button", { name: /Zeta Labs/ }));
    expect(posts(fn, BASE)).toHaveLength(1);
  });

  it("shows one organization as a choice too, without choosing for the person", async () => {
    const fn = stubApi({
      info: { ...info, organizations: [info.organizations[1]!] },
    });
    renderPage();
    expect(await row(/Acme Corp/)).toBeInTheDocument();
    expect(posts(fn, BASE)).toHaveLength(0);
  });

  it("makes creating an organization the primary action when the list is empty", async () => {
    stubApi({ info: { ...info, organizations: [] } });
    renderPage();
    expect(
      await screen.findByText(
        "This GitHub account doesn't belong to any organization now.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("list")).toBeNull();
    expect(
      screen.getByRole("button", { name: t.createNew }),
    ).toBeInTheDocument();
  });
});

describe("Select organization errors", () => {
  it("a refused token (422) ends the sign-in with a way back", async () => {
    stubApi({ choose: () => apiError(422, "validation_error", "used") });
    const { user } = renderPage();
    await user.click(await row(/Acme Corp/));
    expect(await screen.findByText(t.expiredTitle)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: t.signInAgain }));
    expect(assign).toHaveBeenCalledWith("/dashboard/sign-in");
  });

  it("a 404 says the organization is gone and offers sign-in", async () => {
    stubApi({ choose: () => apiError(404, "not_found", "no membership") });
    const { user } = renderPage();
    await user.click(await row(/Acme Corp/));
    expect(await screen.findByText(t.goneTitle)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: t.signInAgain }),
    ).toBeInTheDocument();
  });

  it.each([
    [403, "forbidden", "You don't have permission to do this."],
    [429, "rate_limited", "Too many requests"],
    [500, "internal_error", "Something went wrong"],
  ])(
    "a %i on choosing is shown as an error and the list stays usable",
    async (status, code) => {
      let fail = true;
      const fn = stubApi({
        choose: () =>
          fail ? apiError(status, code, "nope") : json({ ok: true }),
      });
      const { user } = renderPage();
      await user.click(await row(/Acme Corp/));
      expect(await screen.findByText(t.chooseFailedTitle)).toBeInTheDocument();
      expect(assign).not.toHaveBeenCalled();
      fail = false;
      await user.click(screen.getByRole("button", { name: /Acme Corp/ }));
      await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
      expect(posts(fn, BASE)).toHaveLength(2);
    },
  );

  it("a 400 on the lookup shows the unusable link state", async () => {
    stubApi({ infoResponse: () => apiError(400, "bad_request", "invalid") });
    const { container } = renderPage();
    expect(await screen.findByText(t.invalidTitle)).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("a server failure on the lookup offers Try again and Sign in again", async () => {
    let fail = true;
    stubApi({
      infoResponse: () =>
        fail ? apiError(503, "unavailable", "down") : json(info),
    });
    const { user } = renderPage();
    expect(await screen.findByText(t.loadFailedTitle)).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await row(/Acme Corp/)).toBeInTheDocument();
  });

  it("no token shows the unusable link state without calling the server", async () => {
    const fn = stubApi();
    renderPage("");
    expect(await screen.findByText(t.invalidTitle)).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });
});

describe("Select organization, a new organization", () => {
  it("posts the token and goes to onboarding with the new token, encoded", async () => {
    const fn = stubApi({
      create: () => json({ onboarding_token: "a+b/c=d&e" }),
    });
    const { user } = renderPage();
    await user.click(await screen.findByRole("button", { name: t.createNew }));
    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith(
        "/dashboard/onboarding#token=a%2Bb%2Fc%3Dd%26e",
      ),
    );
    const sent = posts(fn, `${BASE}/new-organization`);
    expect(sent).toHaveLength(1);
    expect(body(sent[0]!)).toEqual({ token: TOKEN });
  });

  it("a refused token (422) ends the sign-in", async () => {
    stubApi({ create: () => apiError(422, "validation_error", "used") });
    const { user } = renderPage();
    await user.click(await screen.findByRole("button", { name: t.createNew }));
    expect(await screen.findByText(t.expiredTitle)).toBeInTheDocument();
  });

  it("another failure is shown and can be retried", async () => {
    stubApi({ create: () => apiError(500, "internal_error", "boom") });
    const { user } = renderPage();
    await user.click(await screen.findByRole("button", { name: t.createNew }));
    expect(await screen.findByText(t.createFailedTitle)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: t.createNew })).toBeEnabled();
  });

  it("an answer without a token ends the sign-in instead of navigating", async () => {
    stubApi({ create: () => json({}) });
    const { user } = renderPage();
    await user.click(await screen.findByRole("button", { name: t.createNew }));
    expect(await screen.findByText(t.expiredTitle)).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
  });
});

describe("Select organization token handling", () => {
  it("asks for the token to be removed from the address once, and keeps working after it is gone", async () => {
    const fn = stubApi();
    const onTokenRead = vi.fn();
    const { rerender, user } = renderPage(TOKEN, onTokenRead);
    await row(/Acme Corp/);
    expect(onTokenRead).toHaveBeenCalledTimes(1);

    // The route re-renders with an empty token once the address is cleaned.
    const client = new QueryClient();
    rerender(
      <QueryClientProvider client={client}>
        <SelectOrganization token="" onTokenRead={onTokenRead} />
      </QueryClientProvider>,
    );
    await user.click(screen.getByRole("button", { name: /Acme Corp/ }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    expect(body(posts(fn, BASE)[0]!).token).toBe(TOKEN);
    expect(onTokenRead).toHaveBeenCalledTimes(1);
  });

  it("never puts the token into the page, an attribute, or an error", async () => {
    stubApi({ choose: () => apiError(500, "internal_error", `bad ${TOKEN}`) });
    const { container, user } = renderPage();
    await user.click(await row(/Acme Corp/));
    await screen.findByText(t.chooseFailedTitle);
    expect(document.body.textContent).not.toContain(TOKEN);
    expect(container.innerHTML).not.toContain(TOKEN);
    expect(document.title).not.toContain(TOKEN);
  });

  it("reads who the token is with a header, never a URL", async () => {
    const fn = stubApi();
    renderPage();
    await screen.findByRole("button", { name: /Acme Corp/ });
    const [url, init] = fn.mock.calls.find(
      ([, i]) => (i as RequestInit | undefined)?.method === "GET",
    )!;
    expect(String(url)).toBe(BASE);
    expect((init as RequestInit).headers).toMatchObject({
      "X-Kurra-Token": TOKEN,
    });
  });

  it("sends the token only to the select-organization endpoints", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    await user.click(await row(/Acme Corp/));
    await waitFor(() => expect(assign).toHaveBeenCalled());
    for (const [url] of fn.mock.calls)
      expect(new URL(String(url), "http://x").pathname).toMatch(
        /^\/oauth\/github\/select-organization/,
      );
  });
});

describe("Select organization accessibility", () => {
  it("has no axe violations with the list", async () => {
    stubApi();
    const { container } = renderPage();
    await row(/Acme Corp/);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("has no axe violations with an error showing", async () => {
    stubApi({ choose: () => apiError(500, "internal_error", "boom") });
    const { container, user } = renderPage();
    await user.click(await row(/Acme Corp/));
    await screen.findByText(t.chooseFailedTitle);
    expect(await axe(container)).toHaveNoViolations();
  });
});
