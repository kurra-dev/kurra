import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { SignIn } from "./sign-in";
import { SIGN_IN_ERROR_CODES } from "./sign-in.messages";

// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  title: "Sign in to Kurra",
  intro: "Open your organization's package gateway.",
  tagline:
    "Kurra sits in front of the package registries your builds already use. It caches each package, scans it, and checks it against your policies before it reaches a build.",
  button: "Continue with GitHub",
  githubOnly:
    "Kurra signs you in with your GitHub account, so there's no separate password.",
  firstTime:
    "First time here? Signing in creates your account. If you've been invited to an organization, you can join it straight away. If not, you can create one where that's allowed, or ask an administrator to invite you.",
  notConfiguredTitle: "Sign-in isn't set up",
  notConfiguredBody:
    "This Kurra server has no sign-in method yet. Whoever runs it sets one with auth.mode in the server's config file. Until then, the API and package clients work with a token.",
  loadFailedTitle: "Couldn't check sign-in options",
  tryAgain: "Try again",
  documentTitle: "Sign in | Kurra",
};

const errorTitles: Record<string, string> = {
  access_denied: "Sign-in was cancelled",
  provider_error: "GitHub couldn't finish signing you in",
  invalid_state: "This sign-in attempt expired",
  exchange_failed: "Couldn't confirm your GitHub sign-in",
  identity_failed: "Couldn't read your GitHub account",
  signup_disabled: "There's no account for this GitHub user",
  email_required: "Kurra needs a verified email",
  seat_limit: "This organization is full",
  internal: "Something went wrong",
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

type World = {
  providers?: unknown[] | number;
  personas?: unknown[] | number;
};

function stubApi(world: World = { providers: [{ id: "github" }] }) {
  const fn = vi.fn(async (input: string) => {
    const p = new URL(input, "http://x").pathname;
    if (p === "/oauth/providers") {
      const v = world.providers ?? [];
      return typeof v === "number" ? json({}, v) : json({ data: v });
    }
    if (p === "/oauth/devlogin/personas") {
      const v = world.personas;
      if (v === undefined || typeof v === "number") return json({}, v ?? 404);
      return json({ data: v });
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

function renderPage(props: { next?: string; error?: string } = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <SignIn {...props} />
    </QueryClientProvider>,
  );
}

const realFetch = globalThis.fetch;
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
});

describe("SignIn", () => {
  it("shows the logo, heading, supporting text, one primary button and the notes", async () => {
    stubApi();
    const { container } = renderPage();
    const link = await screen.findByRole("link", { name: t.button });
    expect(
      screen.getByRole("heading", { level: 1, name: t.title }),
    ).toBeInTheDocument();
    expect(screen.getByText(t.intro)).toBeInTheDocument();
    expect(screen.getByText(t.githubOnly)).toBeInTheDocument();
    expect(screen.getByText(t.firstTime)).toBeInTheDocument();
    expect(screen.getByText("kurra.dev")).toBeInTheDocument();
    // No navigation landmark; the logo shows in the brand region and, on narrow screens, above the form.
    for (const banner of screen.getAllByRole("banner"))
      expect(banner).toHaveTextContent("Kurra");
    expect(container.querySelector("nav")).toBeNull();
    expect(link.getAttribute("data-slot")).toBe("button");
  });

  it("has a brand region and a sign-in region, brand first, as two sibling regions", async () => {
    stubApi();
    const { container } = renderPage();
    const link = await screen.findByRole("link", { name: t.button });
    const brand = container.querySelector('[data-slot="sign-in-brand"]')!;
    const main = screen.getByRole("main");
    expect(brand.parentElement).toBe(
      container.querySelector('[data-slot="sign-in"]'),
    );
    // Brand region precedes the sign-in region, and the button belongs to the latter.
    expect(
      brand.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(brand.contains(link)).toBe(false);
    expect(main.contains(link)).toBe(true);
    // Brand region order: logo, tagline, ecosystems, footer.
    expect(screen.getByRole("complementary", { name: "About Kurra" })).toBe(
      brand,
    );
    const parts = [
      brand.querySelector("header"),
      screen.getByText(t.tagline),
      screen.getByRole("list", { name: "Supported package registries" }),
      screen.getByText("kurra.dev"),
    ];
    parts.forEach((part, i) => {
      expect(brand.contains(part)).toBe(true);
      if (i > 0)
        expect(
          parts[i - 1]!.compareDocumentPosition(part!) &
          Node.DOCUMENT_POSITION_FOLLOWING,
        ).toBeTruthy();
    });
    // The brand region folds away below the large breakpoint; the logo then shows above the form.
    expect(brand.className).toContain("hidden");
    expect(brand.className).toContain("min-[1024px]:flex");
    expect(main.parentElement!.querySelector("header")!.className).toContain(
      "min-[1024px]:hidden",
    );
  });

  it("lists every ecosystem as plain, non-interactive text", async () => {
    stubApi();
    renderPage();
    await screen.findByRole("link", { name: t.button });
    const list = screen.getByRole("list", {
      name: "Supported package registries",
    });
    expect(list.querySelectorAll("li")).toHaveLength(15);
    for (const name of [
      "npm",
      "PyPI",
      "Docker",
      "Terraform",
      "RubyGems",
      "apt",
      "Alpine (apk)",
      "Homebrew",
    ])
      expect(list).toHaveTextContent(name);
    expect(
      list.querySelector("a, button, [tabindex], [role=button]"),
    ).toBeNull();
  });

  it("links to the GitHub login with the encoded return address", async () => {
    stubApi();
    renderPage({ next: "/dashboard/packages?q=lodash&ecosystem=npm" });
    const link = await screen.findByRole("link", { name: t.button });
    expect(link).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2Fpackages%3Fq%3Dlodash%26ecosystem%3Dnpm",
    );
  });

  it("returns to this app's home when there is no return address", async () => {
    stubApi();
    renderPage();
    expect(await screen.findByRole("link", { name: t.button })).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2F",
    );
  });

  it("takes focus on the heading and sets the document title", async () => {
    stubApi();
    renderPage();
    await screen.findByRole("link", { name: t.button });
    expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
    expect(document.title).toBe(t.documentTitle);
  });

  it("shows a loading state while it asks which methods exist, with no button yet", async () => {
    let release: (r: Response) => void = () => { };
    vi.stubGlobal(
      "fetch",
      vi.fn(
        () =>
          new Promise<Response>((resolve) => {
            release = resolve;
          }),
      ),
    );
    renderPage();
    expect(
      await screen.findByText("Checking sign-in options"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: t.button })).toBeNull();
    release(json({ data: [{ id: "github" }] }));
    expect(
      await screen.findByRole("link", { name: t.button }),
    ).toBeInTheDocument();
  });

  it("says sign-in isn't set up, with no button, when no method is configured", async () => {
    stubApi({ providers: [] });
    renderPage();
    expect(await screen.findByText(t.notConfiguredTitle)).toBeInTheDocument();
    expect(screen.getByText(t.notConfiguredBody)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: t.button })).toBeNull();
  });

  it("ignores methods it does not know how to start", async () => {
    stubApi({
      providers: [{ id: "somewhere-else", login_url: "//evil.test" }],
    });
    renderPage();
    expect(await screen.findByText(t.notConfiguredTitle)).toBeInTheDocument();
    expect(document.querySelector("a[href*='evil']")).toBeNull();
  });

  const SSO_ID = "0b6f3c1e-2a4d-4c8e-9f1a-7d2e5b8c9a01";

  it("offers single sign-on alone when the server runs it: one primary link, no GitHub", async () => {
    stubApi({
      providers: [
        { id: "sso", name: "Corporate SSO", login_url: `/sso/${SSO_ID}/login` },
      ],
    });
    renderPage();
    const link = await screen.findByRole("link", {
      name: "Continue with Corporate SSO",
    });
    expect(link).toHaveAttribute("href", `/sso/${SSO_ID}/login`);
    expect(link.getAttribute("data-slot")).toBe("button");
    expect(screen.queryByRole("link", { name: t.button })).toBeNull();
    expect(screen.queryByText(t.githubOnly)).toBeNull();
    expect(screen.getAllByRole("link")).toHaveLength(1);
  });

  it("names single sign-on generically when the connection has no name", async () => {
    stubApi({
      providers: [{ id: "sso", name: " ", login_url: `/sso/${SSO_ID}/login` }],
    });
    renderPage();
    expect(
      await screen.findByRole("link", { name: "Continue with single sign-on" }),
    ).toHaveAttribute("href", `/sso/${SSO_ID}/login`);
  });

  it.each([
    `https://evil.test/sso/${SSO_ID}/login`,
    `//evil.test/sso/${SSO_ID}/login`,
    `/sso/${SSO_ID}/login?next=https://evil.test`,
    `/sso/${SSO_ID}/../../evil/login`,
    "/sso/not-a-uuid/login",
    `/SSO/${SSO_ID.toUpperCase()}/login`,
  ])("ignores a single sign-on entry whose path is %s", async (loginUrl) => {
    stubApi({
      providers: [{ id: "sso", name: "Corporate SSO", login_url: loginUrl }],
    });
    renderPage();
    expect(await screen.findByText(t.notConfiguredTitle)).toBeInTheDocument();
    expect(document.querySelector("a[href*='sso']")).toBeNull();
  });

  it("keeps the GitHub page unchanged when an invalid single sign-on entry sits beside GitHub", async () => {
    stubApi({
      providers: [
        { id: "github" },
        { id: "sso", name: "Corporate SSO", login_url: "//evil.test" },
      ],
    });
    renderPage();
    expect(await screen.findByRole("link", { name: t.button })).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2F",
    );
    expect(screen.getByText(t.githubOnly)).toBeInTheDocument();
    expect(screen.getAllByRole("link")).toHaveLength(1);
  });

  it("shows both, single sign-on first, when the server lists both", async () => {
    stubApi({
      providers: [
        { id: "github" },
        { id: "sso", name: "Corporate SSO", login_url: `/sso/${SSO_ID}/login` },
      ],
    });
    renderPage();
    const sso = await screen.findByRole("link", {
      name: "Continue with Corporate SSO",
    });
    const github = screen.getByRole("link", { name: t.button });
    expect(
      sso.compareDocumentPosition(github) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.queryByText(t.githubOnly)).toBeNull();
  });

  it("has no axe violations with single sign-on", async () => {
    stubApi({
      providers: [
        { id: "sso", name: "Corporate SSO", login_url: `/sso/${SSO_ID}/login` },
      ],
    });
    const { container } = renderPage();
    await screen.findByRole("link", { name: "Continue with Corporate SSO" });
    expect(await axe(container)).toHaveNoViolations();
  });

  it("offers a retry when the check itself fails", async () => {
    const fn = stubApi({ providers: 500 });
    const { user } = renderPage();
    expect(await screen.findByText(t.loadFailedTitle)).toBeInTheDocument();
    fn.mockImplementation(async () => json({ data: [{ id: "github" }] }));
    await user.click(screen.getByRole("button", { name: t.tryAgain }));
    expect(
      await screen.findByRole("link", { name: t.button }),
    ).toBeInTheDocument();
  });

  it.each(SIGN_IN_ERROR_CODES)(
    "maps the %s failure code to its own message",
    async (code) => {
      stubApi();
      renderPage({ error: code });
      expect(await screen.findByText(errorTitles[code]!)).toBeInTheDocument();
      // The way forward is still there.
      expect(
        await screen.findByRole("link", { name: t.button }),
      ).toBeInTheDocument();
    },
  );

  it("never echoes an unknown or hostile code: it reads as a generic failure", async () => {
    stubApi();
    const hostile = "<img src=x onerror=alert(1)> access_denied";
    const { container } = renderPage({ error: hostile });
    expect(
      await screen.findByText(errorTitles["internal"]!),
    ).toBeInTheDocument();
    expect(container.innerHTML).not.toContain("onerror");
    expect(container.textContent).not.toContain("alert(1)");
    expect(container.querySelector("img")).toBeNull();
  });

  it("shows no development sign-in on a server without persona endpoints", async () => {
    stubApi({ providers: [{ id: "github" }] });
    renderPage();
    await screen.findByRole("link", { name: t.button });
    await waitFor(() => expect(globalThis.fetch).toHaveBeenCalledTimes(2));
    expect(document.querySelector("[data-slot=sign-in-dev-login]")).toBeNull();
  });

  it("shows the development sign-in when the server answers the persona endpoints", async () => {
    stubApi({
      providers: [{ id: "github" }],
      personas: [
        {
          user_id: "u1",
          email: "admin@x.test",
          tenant_id: "t1",
          tenant_slug: "p",
          tenant_name: "Platform",
          org_name: "Acme",
          role_name: "admin",
          is_system: true,
        },
      ],
    });
    renderPage();
    expect(
      await screen.findByRole("heading", { name: "Development sign-in" }),
    ).toBeInTheDocument();
  });

  it("has no axe violations in any state", async () => {
    stubApi();
    const { container } = renderPage({ error: "access_denied" });
    await screen.findByRole("link", { name: t.button });
    expect(await axe(container)).toHaveNoViolations();
  });

  it("has no axe violations when no method is configured", async () => {
    stubApi({ providers: [] });
    const { container } = renderPage();
    await screen.findByText(t.notConfiguredTitle);
    expect(await axe(container)).toHaveNoViolations();
  });
});
