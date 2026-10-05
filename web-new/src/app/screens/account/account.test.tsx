import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type {
  MyActivityEvent,
  MySession,
  MyToken,
} from "../../lib/types-account";
import { Account } from "./account";
// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  pageTitle: "Account",
  profileLabel: "Profile details",
  sectionProfile: "Profile",
  sectionAppearance: "Appearance",
  sectionTokens: "Personal tokens",
  sectionSessions: "Sessions",
  sectionActivity: "Recent activity",
  copyUserId: "Copy user ID",
  themeControlLabel: "Theme",
  themeLight: "Light",
  themeDark: "Dark",
  themeSystem: "System",
  zoneLabel: "Time zone",
  zoneUtcLabel: "UTC",
  languageLabel: "Language",
  tokensTableLabel: "Personal tokens",
  never: "Never",
  noExpiry: "No expiry",
  tokensEmptyTitle: "No personal tokens yet",
  createToken: "Create token",
  createTitle: "Create personal token",
  createSubmit: "Create token",
  createNameRequired: "Enter a name for the token.",
  createScope: (tenant: string) => `Tenant ${tenant}`,
  revealTitle: "Token created",
  revealRole: "Role",
  summaryName: "Name",
  summaryExpires: "Expires",
  tokenCreated: (name: string) => `Token ${name} created`,
  revokeName: (name: string) => `Revoke token ${name}`,
  revokeTokenTitle: "Revoke token?",
  revokeTokenConfirm: "Revoke token",
  tokenRevoked: (name: string) => `Token ${name} revoked`,
  tokensErrorTitle: "Couldn't load personal tokens",
  expired: "Expired",
  expiresSoon: "Expires soon",
  sessionsTableLabel: "Browser sessions",
  thisSession: "This session",
  activeNow: "Active now",
  sessionRevokeName: (device: string) => `Revoke session on ${device}`,
  sessionRevoked: (device: string) => `Session on ${device} revoked`,
  revokeOthers: "Revoke other sessions",
  revokeOthersTitle: "Revoke other sessions?",
  revokeOthersConfirm: "Revoke other sessions",
  othersRevoked: "Other sessions revoked",
  sessionsUnavailableTitle: "Sessions aren't available",
  sessionsErrorTitle: "Couldn't load sessions",
  activityTableLabel: "Your recent activity",
  loadMore: "Load more events",
  activityEmptyForPeriodTitle: "No activity in the last 24 hours",
  activityEmptyForPeriodAction: "Show last 30 days",
  copyResource: "Copy resource",
};
const lifetimeMessages = {
  aboveCeiling: (max: number) => `Enter at most ${max} days.`,
};

const me: Me = {
  user_id: "u1",
  role: "viewer",
  // A viewer: the page needs no permission at all.
  permissions: ["artifacts:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  login: "ada",
  name: "Ada Lovelace",
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const empty = (status = 204) => new Response(null, { status });
const errorBody = (status: number, message: string) =>
  json({ error: { code: "internal", message } }, status);

const token = (id: string, extra: Partial<MyToken> = {}): MyToken => ({
  id,
  tenant_id: "t1",
  tenant_name: "platform-team",
  name: `token-${id}`,
  role: "viewer",
  created_at: "2026-09-01T10:00:00Z",
  ...extra,
});

const CHROME =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36";
const FIREFOX =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0";

const session = (id: string, extra: Partial<MySession> = {}): MySession => ({
  id,
  user_agent: FIREFOX,
  ip: "203.0.113.7",
  created_at: "2026-09-20T10:00:00Z",
  last_seen_at: "2026-09-29T10:00:00Z",
  is_current: false,
  ...extra,
});

const event = (i: number): MyActivityEvent => ({
  action: i % 2 ? "token.create" : "upstream.create",
  artifact: `resource-${i}`,
  tenant_name: "platform-team",
  created_at: new Date(Date.UTC(2026, 8, 29, 10, 0, 60 - i)).toISOString(),
});

interface World {
  tokens?: MyToken[];
  sessions?: MySession[];
  events?: MyActivityEvent[];
  tokensStatus?: number;
  tokensFailures?: number;
  sessionsStatus?: number;
  createStatus?: number;
  /** Answer the create with a 422 on this field. */
  createRejects?: { field: string; message: string };
  revokeStatus?: number;
  revokeOthersStatus?: number;
}

function stubApi(world: World = {}) {
  const tokens = [...(world.tokens ?? [])];
  let sessions = [...(world.sessions ?? [])];
  let tokenFailures = world.tokensFailures ?? 0;
  const events = world.events ?? [];
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/me/tokens" && method === "GET") {
      if (tokenFailures > 0) {
        tokenFailures -= 1;
        return errorBody(500, "boom");
      }
      if (world.tokensStatus) return errorBody(world.tokensStatus, "boom");
      return json({ data: tokens });
    }
    if (p === "/api/v1/me/tokens" && method === "POST") {
      if (world.createStatus) return errorBody(world.createStatus, "no room");
      if (world.createRejects)
        return json(
          {
            error: {
              code: "validation_error",
              message: "invalid",
              details: [world.createRejects],
            },
          },
          422,
        );
      const body = JSON.parse(String(init?.body));
      const created = token("new", {
        name: body.name,
        plaintext: "cg_0123456789abcdef0123456789abcdef",
        expires_at: "2026-12-01T00:00:00Z",
      });
      tokens.push({ ...created, plaintext: undefined });
      return json(created, 201);
    }
    let m = p.match(/^\/api\/v1\/me\/tokens\/([^/]+)$/);
    if (m && method === "DELETE") {
      if (world.revokeStatus) return errorBody(world.revokeStatus, "locked");
      tokens.splice(
        tokens.findIndex((x) => x.id === m![1]),
        1,
      );
      return empty();
    }
    if (p === "/api/v1/me/sessions" && method === "GET") {
      if (world.sessionsStatus)
        return json(
          { error: { code: "not_found", message: "no" } },
          world.sessionsStatus,
        );
      return json({ data: sessions });
    }
    if (p === "/api/v1/me/sessions" && method === "DELETE") {
      if (world.revokeOthersStatus)
        return errorBody(world.revokeOthersStatus, "down");
      sessions = sessions.filter((s) => s.is_current);
      return empty();
    }
    m = p.match(/^\/api\/v1\/me\/sessions\/([^/]+)$/);
    if (m && method === "DELETE") {
      sessions = sessions.filter((s) => s.id !== m![1]);
      return empty();
    }
    if (p === "/api/v1/me/invites") return json({ data: [] });
    if (p === "/api/v1/me/activity") {
      const action = url.searchParams.get("action");
      const cursor = Number(url.searchParams.get("cursor") ?? 0);
      const all = events.filter((e) => !action || e.action === action);
      const page = all.slice(cursor, cursor + 25);
      return json({
        data: page,
        meta: {
          has_more: cursor + 25 < all.length,
          ...(cursor + 25 < all.length
            ? { next_cursor: String(cursor + 25) }
            : {}),
          available_actions: ["token.create", "upstream.create"],
        },
      });
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: ReturnType<typeof stubApi>, method: string, path: string) =>
  fn.mock.calls.filter(
    ([url, init]) =>
      new URL(String(url), "http://x").pathname === path &&
      ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );

function renderAccount(current: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={current}>
        <Account />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

const section = (name: string) => screen.getByRole("region", { name });

// Node's own experimental localStorage global shadows jsdom's, so the tests bring a plain in-memory one.
function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    clear: () => data.clear(),
    getItem: (k) => data.get(k) ?? null,
    key: (i) => [...data.keys()][i] ?? null,
    removeItem: (k) => void data.delete(k),
    setItem: (k, v) => void data.set(k, String(v)),
  };
}

beforeEach(() => {
  vi.stubGlobal("localStorage", memoryStorage());
  toast.clear();
  document.documentElement.removeAttribute("data-theme");
});
const realFetch = globalThis.fetch;
afterEach(() => {
  // Only what this file replaced: the setup file's stubs (ResizeObserver, matchMedia) stay.
  vi.stubGlobal("fetch", realFetch);
});

describe("Account: identity and sections", () => {
  it("shows who you are and a section list with a link to every section", async () => {
    stubApi();
    renderAccount();
    expect(
      screen.getByRole("heading", { level: 1, name: t.pageTitle }),
    ).toBeInTheDocument();
    const profile = screen.getByRole("region", { name: t.profileLabel });
    expect(within(profile).getAllByText("Ada Lovelace").length).toBeGreaterThan(
      0,
    );
    expect(within(profile).getAllByText("ada").length).toBeGreaterThan(0);
    expect(within(profile).getByText("viewer")).toBeInTheDocument();
    expect(within(profile).getByText("Acme")).toBeInTheDocument();
    expect(within(profile).getByText("platform-team")).toBeInTheDocument();
    expect(
      within(profile).getByRole("button", { name: t.copyUserId }),
    ).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: /on this page/i });
    for (const label of [
      t.sectionProfile,
      t.sectionAppearance,
      t.sectionTokens,
      t.sectionSessions,
      t.sectionActivity,
    ]) {
      expect(within(nav).getByRole("link", { name: label })).toHaveAttribute(
        "href",
        expect.stringMatching(/^#/),
      );
    }
  });

  it("has no axe violations once everything has loaded", async () => {
    stubApi({
      tokens: [token("1")],
      sessions: [session("s1", { is_current: true, user_agent: CHROME })],
      events: [event(0)],
    });
    const { container } = renderAccount();
    await screen.findByText("token-1");
    await screen.findByText("Chrome on macOS");
    await screen.findByText("Registry created");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Account: appearance", () => {
  it("changes the theme at once, keeps it in this browser, and can return to the system", async () => {
    stubApi();
    const { user } = renderAccount();
    const group = screen.getByRole("radiogroup", { name: t.themeControlLabel });
    await user.click(within(group).getByRole("radio", { name: t.themeDark }));
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    expect(localStorage.getItem("kurra-theme")).toBe("dark");
    await user.click(within(group).getByRole("radio", { name: t.themeLight }));
    expect(localStorage.getItem("kurra-theme")).toBe("light");
    await user.click(within(group).getByRole("radio", { name: t.themeSystem }));
    expect(localStorage.getItem("kurra-theme")).toBeNull();
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });

  it("changes the time zone, remembers it, and redraws times in it", async () => {
    stubApi({ tokens: [token("1")] });
    const { user } = renderAccount();
    const time = await screen
      .findByText("token-1")
      .then(() => document.querySelector("time")!);
    await user.click(screen.getByRole("combobox", { name: t.zoneLabel }));
    await user.click(
      await screen.findByRole("option", { name: t.zoneUtcLabel }),
    );
    expect(localStorage.getItem("kurra:time-zone")).toBe("utc");
    await waitFor(() =>
      expect(time.textContent).toMatch(/2026-09-01 10:00:00 UTC/),
    );
  });

  it("puts the language setting below the time zone", async () => {
    stubApi();
    renderAccount();
    const zone = await screen.findByRole("combobox", { name: t.zoneLabel });
    const language = screen.getByRole("combobox", { name: t.languageLabel });
    expect(
      zone.compareDocumentPosition(language) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("offers the browser's language and each available language, remembers a choice, and clears it", async () => {
    localStorage.removeItem("kurra-locale");
    stubApi();
    const { user } = renderAccount();
    const field = await screen.findByRole("combobox", {
      name: t.languageLabel,
    });
    // With no saved choice the field shows the browser option.
    expect(field).toHaveValue("Browser language: English");
    await user.click(field);
    expect(
      await screen.findByRole("option", { name: "Browser language: English" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("option", { name: "English" }));
    expect(localStorage.getItem("kurra-locale")).toBe("en");

    await user.click(field);
    await user.click(
      await screen.findByRole("option", { name: "Browser language: English" }),
    );
    expect(localStorage.getItem("kurra-locale")).toBeNull();
  });

  it("shows a saved language as the choice", async () => {
    localStorage.setItem("kurra-locale", "en");
    stubApi();
    renderAccount();
    expect(
      await screen.findByRole("combobox", { name: t.languageLabel }),
    ).toHaveValue("English");
    localStorage.removeItem("kurra-locale");
  });
});

describe("Account: personal tokens", () => {
  it("lists tokens across tenants with their times, or an empty state that offers to create one", async () => {
    stubApi({
      tokens: [
        token("1", { last_used_at: "2026-09-10T09:00:00Z", role: "admin" }),
        token("2", { tenant_name: "data-eng" }),
      ],
    });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.tokensTableLabel,
    });
    expect(await within(table).findByText("token-1")).toBeInTheDocument();
    expect(within(table).getByText("data-eng")).toBeInTheDocument();
    expect(within(table).getAllByText(t.never).length).toBeGreaterThan(0);
  });

  it("shows the empty state", async () => {
    stubApi();
    renderAccount();
    expect(await screen.findByText(t.tokensEmptyTitle)).toBeInTheDocument();
  });

  it("refuses an empty name, then creates a token and shows its secret once", async () => {
    const fetchMock = stubApi();
    const { user } = renderAccount();
    await screen.findByText(t.tokensEmptyTitle);
    await user.click(
      screen.getAllByRole("button", { name: t.createToken })[0]!,
    );
    const dialog = await screen.findByRole("dialog", { name: t.createTitle });
    await user.click(
      within(dialog).getByRole("button", { name: t.createSubmit }),
    );
    expect(
      await within(dialog).findAllByText(t.createNameRequired),
    ).not.toHaveLength(0);
    expect(calls(fetchMock, "POST", "/api/v1/me/tokens")).toHaveLength(0);

    await user.type(
      within(dialog).getByRole("textbox", { name: /name/i }),
      " my laptop ",
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.createSubmit }),
    );
    const secretDialog = await screen.findByRole("group", {
      name: t.revealTitle,
    });
    const post = calls(fetchMock, "POST", "/api/v1/me/tokens")[0];
    expect(JSON.parse(String((post?.[1] as RequestInit).body))).toEqual({
      name: "my laptop",
    });
    expect(within(secretDialog).getByText("my laptop")).toBeInTheDocument();
    // The secret is not in the DOM while masked, and the list refreshed behind the dialog.
    expect(secretDialog.textContent).not.toContain("0123456789abcdef");
    await waitFor(() =>
      expect(
        calls(fetchMock, "GET", "/api/v1/me/tokens").length,
      ).toBeGreaterThan(1),
    );
  });

  it("keeps the dialog open and says what to do when creating fails", async () => {
    stubApi({ createStatus: 500 });
    const { user } = renderAccount();
    await screen.findByText(t.tokensEmptyTitle);
    await user.click(
      screen.getAllByRole("button", { name: t.createToken })[0]!,
    );
    const dialog = await screen.findByRole("dialog", { name: t.createTitle });
    await user.type(
      within(dialog).getByRole("textbox", { name: /name/i }),
      "ci",
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.createSubmit }),
    );
    expect(
      await within(dialog).findByText("Something went wrong. Try again."),
    ).toBeInTheDocument();
    // The server's own wording is not the message.
    expect(within(dialog).queryByText(/no room/)).toBeNull();
    expect(
      screen.getByRole("dialog", { name: t.createTitle }),
    ).toBeInTheDocument();
  });

  describe("token lifetime", () => {
    const capped: Me = {
      ...me,
      token_lifetime: { default_days: 30, max_days: 90 },
    };
    async function openDialog(current: Me, world: World = {}) {
      const fetchMock = stubApi(world);
      const utils = renderAccount(current);
      await screen.findByText(t.tokensEmptyTitle);
      await utils.user.click(
        screen.getAllByRole("button", { name: t.createToken })[0]!,
      );
      const dialog = await screen.findByRole("dialog", { name: t.createTitle });
      await utils.user.type(
        within(dialog).getByRole("textbox", { name: /name/i }),
        "ci",
      );
      return { ...utils, dialog, fetchMock };
    }
    const submit = (dialog: HTMLElement) =>
      within(dialog).getByRole("button", { name: t.createSubmit });
    const body = (fn: ReturnType<typeof stubApi>) =>
      JSON.parse(
        String(
          (calls(fn, "POST", "/api/v1/me/tokens")[0]?.[1] as RequestInit).body,
        ),
      );
    const daysBox = (dialog: HTMLElement) =>
      within(dialog).getByRole("textbox", { name: /Days until expiry/ });

    it("shows the default and sends it as expires_in_days", async () => {
      const { dialog, user, fetchMock } = await openDialog(capped);
      expect(daysBox(dialog)).toHaveValue("30");
      await user.click(submit(dialog));
      await screen.findByRole("group", { name: t.revealTitle });
      expect(body(fetchMock)).toEqual({ name: "ci", expires_in_days: 30 });
      // The reveal shows what the server returned.
      expect(document.querySelector("dl time")?.getAttribute("datetime")).toBe(
        "2026-12-01T00:00:00Z",
      );
    });

    it("sends a shorter chosen value", async () => {
      const { dialog, user, fetchMock } = await openDialog(capped);
      await user.clear(daysBox(dialog));
      await user.type(daysBox(dialog), "7");
      await user.click(submit(dialog));
      await screen.findByRole("group", { name: t.revealTitle });
      expect(body(fetchMock)).toEqual({ name: "ci", expires_in_days: 7 });
    });

    it("refuses a value above the ceiling without calling the server", async () => {
      const { dialog, user, fetchMock } = await openDialog(capped);
      await user.clear(daysBox(dialog));
      await user.type(daysBox(dialog), "91");
      await user.click(submit(dialog));
      expect(
        (await within(dialog).findAllByText(lifetimeMessages.aboveCeiling(90)))
          .length,
      ).toBeGreaterThan(0);
      expect(calls(fetchMock, "POST", "/api/v1/me/tokens")).toHaveLength(0);
    });

    it("puts a server 422 on the field, in kurra's own words", async () => {
      const { dialog, user } = await openDialog(capped, {
        createRejects: {
          field: "expires_in_days",
          message: "must be at most 20 days",
        },
      });
      await user.click(submit(dialog));
      expect(
        (
          await within(dialog).findAllByText(
            "Enter a number of days within the limit set by your organization or tenant.",
          )
        ).length,
      ).toBeGreaterThan(0);
      expect(within(dialog).queryByText("must be at most 20 days")).toBeNull();
      expect(
        screen.getByRole("dialog", { name: t.createTitle }),
      ).toBeInTheDocument();
    });

    it("with no lifetime configured (or an older server) the field is optional and blank sends the name only", async () => {
      const { dialog, user, fetchMock } = await openDialog(me);
      expect(daysBox(dialog)).toHaveValue("");
      await user.click(submit(dialog));
      await screen.findByRole("group", { name: t.revealTitle });
      expect(body(fetchMock)).toEqual({ name: "ci" });
    });

    it("with no lifetime configured a chosen value is sent unbounded", async () => {
      const { dialog, user, fetchMock } = await openDialog(me);
      await user.type(daysBox(dialog), "365");
      await user.click(submit(dialog));
      await screen.findByRole("group", { name: t.revealTitle });
      expect(body(fetchMock)).toEqual({ name: "ci", expires_in_days: 365 });
    });
  });

  it("revokes after a confirmation, and reports it", async () => {
    const fetchMock = stubApi({ tokens: [token("1"), token("2")] });
    const { user } = renderAccount();
    await screen.findByText("token-1");
    await user.click(
      screen.getByRole("button", { name: t.revokeName("token-1") }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.revokeTokenTitle,
    });
    expect(calls(fetchMock, "DELETE", "/api/v1/me/tokens/1")).toHaveLength(0);
    await user.click(
      within(dialog).getByRole("button", { name: t.revokeTokenConfirm }),
    );
    await waitFor(() =>
      expect(calls(fetchMock, "DELETE", "/api/v1/me/tokens/1")).toHaveLength(1),
    );
    expect(
      await screen.findByText(t.tokenRevoked("token-1")),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("token-1")).toBeNull());
    expect(screen.getByText("token-2")).toBeInTheDocument();
  });

  it("asks for the name when the token was used in the last day", async () => {
    stubApi({
      tokens: [token("1", { last_used_at: new Date().toISOString() })],
    });
    const { user } = renderAccount();
    await screen.findByText("token-1");
    await user.click(
      screen.getByRole("button", { name: t.revokeName("token-1") }),
    );
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", {
      name: t.revokeTokenConfirm,
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "token-1");
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: t.revokeTokenConfirm }),
      ).not.toHaveAttribute("aria-disabled", "true"),
    );
  });

  it("keeps the confirmation open and says why when revoking fails", async () => {
    stubApi({ tokens: [token("1")], revokeStatus: 500 });
    const { user } = renderAccount();
    await screen.findByText("token-1");
    await user.click(
      screen.getByRole("button", { name: t.revokeName("token-1") }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: t.revokeTokenConfirm }),
    );
    expect(
      await within(dialog).findByText(
        "Couldn't revoke token token-1. Something went wrong. Try again.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  });

  it("shows an error with Try again when the list cannot load", async () => {
    const fetchMock = stubApi({ tokensStatus: 500 });
    const { user } = renderAccount();
    expect(await screen.findByText(t.tokensErrorTitle)).toBeInTheDocument();
    const before = calls(fetchMock, "GET", "/api/v1/me/tokens").length;
    await user.click(screen.getAllByRole("button", { name: "Try again" })[0]!);
    await waitFor(() =>
      expect(
        calls(fetchMock, "GET", "/api/v1/me/tokens").length,
      ).toBeGreaterThan(before),
    );
  });
});

describe("Account: sessions", () => {
  const two = [
    session("s1", { is_current: true, user_agent: CHROME }),
    session("s2"),
  ];

  it("marks this session, and offers no revoke for it", async () => {
    stubApi({ sessions: two });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.sessionsTableLabel,
    });
    expect(await within(table).findByText(t.thisSession)).toBeInTheDocument();
    expect(within(table).getByText("Firefox on Windows")).toBeInTheDocument();
    expect(within(table).getByText(t.activeNow)).toBeInTheDocument();
    expect(
      within(table).getAllByRole("button", { name: /^Revoke session on / }),
    ).toHaveLength(1);
  });

  it("revokes one other session at once, with a notification", async () => {
    const fetchMock = stubApi({ sessions: two });
    const { user } = renderAccount();
    await screen.findByText("Firefox on Windows");
    await user.click(
      screen.getByRole("button", {
        name: t.sessionRevokeName("Firefox on Windows"),
      }),
    );
    await waitFor(() =>
      expect(calls(fetchMock, "DELETE", "/api/v1/me/sessions/s2")).toHaveLength(
        1,
      ),
    );
    expect(
      await screen.findByText(t.sessionRevoked("Firefox on Windows")),
    ).toBeInTheDocument();
  });

  it("revokes every other session after a confirmation", async () => {
    const fetchMock = stubApi({ sessions: two });
    const { user } = renderAccount();
    await screen.findByText("Firefox on Windows");
    await user.click(screen.getByRole("button", { name: t.revokeOthers }));
    const dialog = await screen.findByRole("alertdialog", {
      name: t.revokeOthersTitle,
    });
    expect(dialog).toHaveTextContent("1 other session");
    expect(dialog).toHaveTextContent("This session stays signed in.");
    expect(calls(fetchMock, "DELETE", "/api/v1/me/sessions")).toHaveLength(0);
    await user.click(
      within(dialog).getByRole("button", { name: t.revokeOthersConfirm }),
    );
    await waitFor(() =>
      expect(calls(fetchMock, "DELETE", "/api/v1/me/sessions")).toHaveLength(1),
    );
    expect(await screen.findByText(t.othersRevoked)).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: t.revokeOthers })).toBeNull(),
    );
  });

  it("offers no bulk revoke when this is the only session", async () => {
    stubApi({ sessions: [session("s1", { is_current: true })] });
    renderAccount();
    await screen.findByText(t.thisSession);
    expect(screen.queryByRole("button", { name: t.revokeOthers })).toBeNull();
  });

  it("says sessions are not available when the server keeps none (404)", async () => {
    stubApi({ sessionsStatus: 404 });
    renderAccount();
    expect(
      await screen.findByText(t.sessionsUnavailableTitle),
    ).toBeInTheDocument();
    expect(section(t.sectionSessions)).toBeInTheDocument();
  });

  it("shows an error when sessions cannot load", async () => {
    stubApi({ sessionsStatus: 500 });
    renderAccount();
    expect(await screen.findByText(t.sessionsErrorTitle)).toBeInTheDocument();
  });
});

describe("Account: recent activity", () => {
  it("lists events newest first, filters by action, and loads more", async () => {
    const events = Array.from({ length: 30 }, (_, i) => event(i));
    const fetchMock = stubApi({ events });
    const { user } = renderAccount();
    const table = await screen.findByRole("table", {
      name: t.activityTableLabel,
    });
    await waitFor(() =>
      expect(
        within(table).getAllByText("Registry created").length,
      ).toBeGreaterThan(0),
    );
    await user.click(screen.getByRole("button", { name: t.loadMore }));
    await waitFor(() =>
      expect(
        calls(fetchMock, "GET", "/api/v1/me/activity").some(([u]) =>
          String(u).includes("cursor=25"),
        ),
      ).toBe(true),
    );
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: t.loadMore })).toBeNull(),
    );

    await user.click(screen.getByRole("button", { name: /^Action:/ }));
    await user.click(
      await screen.findByRole("menuitemradio", { name: "Token created" }),
    );
    await waitFor(() =>
      expect(
        calls(fetchMock, "GET", "/api/v1/me/activity").some(([u]) =>
          String(u).includes("action=token.create"),
        ),
      ).toBe(true),
    );
  });

  it("shows the empty state", async () => {
    stubApi();
    renderAccount();
    expect(
      await screen.findByText(t.activityEmptyForPeriodTitle),
    ).toBeInTheDocument();
  });
});

describe("Account: recent activity period and detail", () => {
  it("asks for the last 24 hours by default, like Organization > Activity, and offers 30 days when empty", async () => {
    const fetchMock = stubApi();
    const { user } = renderAccount();
    await screen.findByText(t.activityEmptyForPeriodTitle);
    const first = calls(fetchMock, "GET", "/api/v1/me/activity")[0]!;
    const q = new URL(String(first[0]), "http://x").searchParams;
    const from = Date.parse(q.get("from")!);
    expect(Math.abs(Date.now() - 24 * 3_600_000 - from)).toBeLessThan(120_000);
    expect(q.has("to")).toBe(false);
    await user.click(
      screen.getByRole("button", { name: t.activityEmptyForPeriodAction }),
    );
    await waitFor(() => {
      const last = calls(fetchMock, "GET", "/api/v1/me/activity").at(-1)!;
      const lq = new URL(String(last[0]), "http://x").searchParams;
      expect(
        Math.abs(
          Date.now() - 30 * 24 * 3_600_000 - Date.parse(lq.get("from")!),
        ),
      ).toBeLessThan(120_000);
    });
  });

  it("expands a row to its detail with the raw action code and no copy on the action", async () => {
    stubApi({ events: [{ ...event(0), detail: "name=x" }] });
    const { user } = renderAccount();
    const table = await screen.findByRole("table", {
      name: t.activityTableLabel,
    });
    const toggle = await within(table).findByRole("button", {
      name: /^Show details for/,
    });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    const detail = table.querySelector("[data-slot=table-row-detail]")!;
    expect(detail.textContent).toContain("upstream.create");
    expect(detail.textContent).toContain("name=x");
    expect(
      within(detail as HTMLElement).queryByRole("button", {
        name: /copy action/i,
      }),
    ).toBeNull();
    expect(
      within(detail as HTMLElement).getByRole("button", {
        name: t.copyResource,
      }),
    ).toBeInTheDocument();
    // The time appears once: the exact UTC time is its tooltip, not a second item.
    expect(detail.querySelectorAll("time")).toHaveLength(1);
  });
});

describe("Account: every table is bounded", () => {
  const many = <T,>(n: number, make: (i: number) => T) =>
    Array.from({ length: n }, (_, i) => make(i));

  it("renders a bounded number of token rows for 600 tokens, in a region with a height limit", async () => {
    stubApi({ tokens: many(600, (i) => token(String(i))) });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.tokensTableLabel,
    });
    await screen.findByText("token-0");
    const root = table.closest("[data-slot=table]") as HTMLElement;
    expect(root.className).toContain("max-h-");
    expect(root.querySelector("[data-scroll=self]")).not.toBeNull();
    expect(table.querySelectorAll("[data-slot=table-row]").length).toBeLessThan(
      100,
    );
  });

  it("renders a bounded number of session rows for 600 sessions", async () => {
    stubApi({
      sessions: many(600, (i) =>
        session(`s${i}`, { is_current: i === 0, user_agent: FIREFOX }),
      ),
    });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.sessionsTableLabel,
    });
    await waitFor(() => expect(table).not.toHaveAttribute("aria-busy", "true"));
    expect(table.querySelectorAll("[data-slot=table-row]").length).toBeLessThan(
      100,
    );
  });

  it("keeps the activity list bounded: pages of 25 with Load more, in a height-limited region", async () => {
    stubApi({ events: many(600, event) });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.activityTableLabel,
    });
    await within(table).findAllByText("Registry created");
    const root = table.closest("[data-slot=table]") as HTMLElement;
    expect(root.className).toContain("max-h-");
    expect(
      table.querySelectorAll("[data-slot=table-row]").length,
    ).toBeLessThanOrEqual(25);
  });
});

describe("Account: section headers and dialogs", () => {
  it("puts each description before its action in the DOM", async () => {
    stubApi({ sessions: [session("s1", { is_current: true }), session("s2")] });
    renderAccount();
    await screen.findByText(t.thisSession);
    for (const id of ["tokens", "sessions"]) {
      const header = document
        .getElementById(id)!
        .closest("[data-slot=account-section]")!
        .querySelector("[data-slot=account-section-header]")!;
      const description = header.querySelector(
        "[data-slot=account-section-description]",
      )!;
      const action = header.querySelector("button[data-action]")!;
      expect(
        description.compareDocumentPosition(action) &
        Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }
  });

  it("names the token in the revoke dialog with the shared emphasis", async () => {
    stubApi({ tokens: [token("1")] });
    const { user } = renderAccount();
    await screen.findByText("token-1");
    await user.click(
      screen.getByRole("button", { name: t.revokeName("token-1") }),
    );
    const dialog = await screen.findByRole("alertdialog");
    const name = dialog.querySelector(
      "[data-slot=modal-layer-description] > *",
    ) as HTMLElement;
    expect(name.textContent).toBe("token-1");
    expect(name.getAttribute("data-slot")).toBe("confirm-dialog-name");
  });
});

describe("Account: create token is one dialog with one message", () => {
  async function createToken() {
    const fetchMock = stubApi();
    const { user } = renderAccount();
    await screen.findByText(t.tokensEmptyTitle);
    await user.click(
      screen.getAllByRole("button", { name: t.createToken })[0]!,
    );
    const dialog = await screen.findByRole("dialog", { name: t.createTitle });
    await user.type(
      within(dialog).getByRole("textbox", { name: /name/i }),
      "tata",
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.createSubmit }),
    );
    await screen.findByRole("group", { name: t.revealTitle });
    return { user, fetchMock };
  }

  it("shows the name form, then swaps the same dialog to the reveal: one dialog, one heading, one close", async () => {
    stubApi();
    const { user } = renderAccount();
    await screen.findByText(t.tokensEmptyTitle);
    await user.click(
      screen.getAllByRole("button", { name: t.createToken })[0]!,
    );
    const step1 = await screen.findByRole("dialog", { name: t.createTitle });
    expect(within(step1).getAllByRole("heading")).toHaveLength(1);
    expect(
      within(step1).getAllByRole("button", { name: "Close" }),
    ).toHaveLength(1);
    await user.type(
      within(step1).getByRole("textbox", { name: /name/i }),
      "tata",
    );
    await user.click(
      within(step1).getByRole("button", { name: t.createSubmit }),
    );
    await screen.findByRole("group", { name: t.revealTitle });
    // Same count after the swap; the title changed with the step.
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getAllByRole("heading")).toHaveLength(1);
    expect(within(dialog).getByRole("heading")).toHaveTextContent(
      t.revealTitle,
    );
    expect(
      within(dialog).getAllByRole("button", { name: "Close" }),
    ).toHaveLength(1);
    expect(dialog.textContent).not.toContain(t.createTitle);
    expect(
      within(dialog).getAllByText(t.createScope("platform-team")),
    ).toHaveLength(1);
  });

  it("emits exactly one toast for the creation", async () => {
    await createToken();
    await waitFor(() =>
      expect(
        document.querySelectorAll("[data-slot=toast-message]"),
      ).toHaveLength(1),
    );
    expect(
      document.querySelector("[data-slot=toast-message]")?.textContent,
    ).toBe(t.tokenCreated("tata"));
  });

  it("warns once, labels the summary, gates Done on the checkbox and blocks Escape until then", async () => {
    const { user } = await createToken();
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getAllByText(/is shown once/i)).toHaveLength(1);
    expect(dialog.textContent).not.toContain("stays on your clipboard");
    const terms = Array.from(dialog.querySelectorAll("dt")).map(
      (d) => d.textContent,
    );
    expect(terms).toEqual([t.summaryName, t.revealRole, t.summaryExpires]);
    const done = within(dialog).getByRole("button", { name: "Done" });
    expect(done).toHaveAttribute("aria-disabled", "true");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("checkbox"));
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "Done" }),
      ).not.toHaveAttribute("aria-disabled", "true"),
    );
    await user.click(within(dialog).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("Account: token expiry", () => {
  it("shows the server's real expiry in the reveal summary, with UTC on hover, not a generic chip", async () => {
    const { user } = await (async () => {
      stubApi();
      const r = renderAccount();
      await screen.findByText(t.tokensEmptyTitle);
      await r.user.click(
        screen.getAllByRole("button", { name: t.createToken })[0]!,
      );
      const d = await screen.findByRole("dialog", { name: t.createTitle });
      await r.user.type(
        within(d).getByRole("textbox", { name: /name/i }),
        "tata",
      );
      await r.user.click(
        within(d).getByRole("button", { name: t.createSubmit }),
      );
      await screen.findByRole("group", { name: t.revealTitle });
      return r;
    })();
    void user;
    const dialog = screen.getByRole("dialog");
    const time = dialog.querySelector("dl time")!;
    expect(time.getAttribute("datetime")).toBe("2026-12-01T00:00:00Z");
    expect(dialog.textContent).not.toContain("Does not expire");
  });

  it("marks expired and soon-to-expire tokens with a word beside the time, and No expiry for none", async () => {
    stubApi({
      tokens: [
        token("a", { expires_at: "2020-01-01T00:00:00Z" }),
        token("b", {
          expires_at: new Date(Date.now() + 2 * 24 * 3_600_000).toISOString(),
        }),
        token("c", {
          expires_at: new Date(Date.now() + 200 * 24 * 3_600_000).toISOString(),
        }),
        token("d"),
      ],
    });
    renderAccount();
    const table = await screen.findByRole("table", {
      name: t.tokensTableLabel,
    });
    await within(table).findByText("token-a");
    const rowOf = (n: string) =>
      within(table)
        .getByText(n)
        .closest("[data-slot=table-row]") as HTMLElement;
    expect(within(rowOf("token-a")).getByText(t.expired)).toBeInTheDocument();
    expect(
      within(rowOf("token-b")).getByText(t.expiresSoon),
    ).toBeInTheDocument();
    expect(within(rowOf("token-c")).queryByText(t.expired)).toBeNull();
    expect(within(rowOf("token-c")).queryByText(t.expiresSoon)).toBeNull();
    expect(within(rowOf("token-d")).getByText(t.noExpiry)).toBeInTheDocument();
    expect(within(rowOf("token-d")).getByText(t.never)).toBeInTheDocument();
  });
});

describe("Account: every time is in the chosen zone, with the UTC time as its description", () => {
  const at = (iso: string) =>
    document.querySelector<HTMLElement>(`time[datetime="${iso}"]`);

  beforeEach(() => {
    // A zone that is not UTC and not the machine's; the stored choice is what the Appearance setting writes.
    localStorage.setItem("kurra:time-zone", "Pacific/Auckland");
  });

  it("tokens, sessions and activity show the zone's time and describe it with UTC", async () => {
    stubApi({
      tokens: [
        token("1", {
          last_used_at: "2026-09-10T09:00:00Z",
          expires_at: "2027-01-01T00:00:00Z",
        }),
      ],
      sessions: [
        session("s1", { is_current: true, user_agent: CHROME }),
        session("s2"),
      ],
      events: [event(0)],
    });
    renderAccount();
    await screen.findByText("token-1");
    await screen.findByText("Registry created");
    const expectTime = (iso: string, text: string, utc: string) => {
      const el = at(iso);
      expect(el, iso).not.toBeNull();
      expect(el!.textContent).toBe(text);
      expect(el).toHaveAccessibleDescription(utc);
    };
    // Tokens: Created, Last used, Expires (NZST until 27 Sep 2026, NZDT after).
    expectTime(
      "2026-09-01T10:00:00Z",
      "2026-09-01 22:00:00 GMT+12",
      "2026-09-01 10:00:00 UTC",
    );
    expectTime(
      "2026-09-10T09:00:00Z",
      "2026-09-10 21:00:00 GMT+12",
      "2026-09-10 09:00:00 UTC",
    );
    expectTime(
      "2027-01-01T00:00:00Z",
      "2027-01-01 13:00:00 GMT+13",
      "2027-01-01 00:00:00 UTC",
    );
    // Sessions: Last active (the other session), and Signed in.
    expectTime(
      "2026-09-29T10:00:00Z",
      "2026-09-29 23:00:00 GMT+13",
      "2026-09-29 10:00:00 UTC",
    );
    expectTime(
      "2026-09-20T10:00:00Z",
      "2026-09-20 22:00:00 GMT+12",
      "2026-09-20 10:00:00 UTC",
    );
    // Activity.
    expectTime(
      "2026-09-29T10:01:00.000Z",
      "2026-09-29 23:01:00 GMT+13",
      "2026-09-29 10:01:00 UTC",
    );
  });

  it("changing the Appearance time zone redraws every time at once", async () => {
    stubApi({
      tokens: [token("1")],
      sessions: [session("s1", { is_current: true }), session("s2")],
      events: [event(0)],
    });
    const { user } = renderAccount();
    await screen.findByText("token-1");
    await screen.findByText("Registry created");
    expect(at("2026-09-01T10:00:00Z")!.textContent).toContain("GMT+12");
    await user.click(screen.getByRole("combobox", { name: t.zoneLabel }));
    await user.click(
      await screen.findByRole("option", { name: t.zoneUtcLabel }),
    );
    await waitFor(() => {
      for (const iso of [
        "2026-09-01T10:00:00Z",
        "2026-09-20T10:00:00Z",
        "2026-09-29T10:01:00.000Z",
      ]) {
        expect(at(iso)!.textContent).toMatch(/ UTC$/);
      }
    });
  });

  it("the reveal summary shows the expiry in the zone, with UTC as its description", async () => {
    stubApi();
    const { user } = renderAccount();
    await screen.findByText(t.tokensEmptyTitle);
    await user.click(
      screen.getAllByRole("button", { name: t.createToken })[0]!,
    );
    const d = await screen.findByRole("dialog", { name: t.createTitle });
    await user.type(within(d).getByRole("textbox", { name: /name/i }), "tata");
    await user.click(within(d).getByRole("button", { name: t.createSubmit }));
    await screen.findByRole("group", { name: t.revealTitle });
    const time = screen.getByRole("dialog").querySelector("dl time")!;
    expect(time.textContent).toBe("2026-12-01 13:00:00 GMT+13");
    expect(time).toHaveAccessibleDescription("2026-12-01 00:00:00 UTC");
  });

  it("the activity row detail shows its time in the zone, once", async () => {
    stubApi({ events: [event(0)] });
    const { user } = renderAccount();
    const table = await screen.findByRole("table", {
      name: t.activityTableLabel,
    });
    await user.click(
      await within(table).findByRole("button", { name: /^Show details for/ }),
    );
    const detail = table.querySelector("[data-slot=table-row-detail]")!;
    const times = detail.querySelectorAll("time");
    expect(times).toHaveLength(1);
    expect(times[0]!.textContent).toBe("2026-09-29 23:01:00 GMT+13");
  });
});
