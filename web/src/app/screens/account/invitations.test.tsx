import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type { MyInvite } from "../../lib/types-invites";
import { InvitationsSection } from "./invitations";

// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  tableLabel: "Invitations",
  emptyTitle: "No invitations",
  errorTitle: "Couldn't load your invitations.",
  accept: "Accept invitation to Platform",
  decline: "Decline invitation to Platform",
  declineTitle: "Decline this invitation?",
  declineConfirm: "Decline invitation",
  declined: "Declined the invitation to Platform",
  joined: "You joined the Platform tenant",
  switchTo: "Switch to Platform",
  stayHere: "Stay here",
  gone: /It was withdrawn, has expired, or isn't yours/,
  seatLimit: /has no free seats/,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const apiError = (status: number, code: string, message = "no") =>
  json({ error: { code, message } }, status);

const invite = (id: string, extra: Partial<MyInvite> = {}): MyInvite => ({
  id,
  tenant_id: "t9",
  tenant_name: "Platform",
  organization_id: "o9",
  organization_name: "Globex",
  role: "admin",
  invited_by_email: "ada@globex.test",
  expires_at: "2099-01-01T00:00:00Z",
  created_at: "2026-09-01T10:00:00Z",
  ...extra,
});

interface World {
  invites?: MyInvite[];
  listStatus?: number;
  acceptResponse?: () => Response;
  declineResponse?: () => Response;
  switchStatus?: number;
}

function stubApi(world: World = {}) {
  let invites = [...(world.invites ?? [])];
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const p = new URL(input, "http://x").pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/me/invites" && method === "GET") {
      if (world.listStatus) return apiError(world.listStatus, "internal_error");
      return json({ data: invites });
    }
    let m = p.match(/^\/api\/v1\/me\/invites\/([^/]+)\/accept$/);
    if (m && method === "POST") {
      if (world.acceptResponse) return world.acceptResponse();
      invites = invites.filter((i) => i.id !== m![1]);
      return json({
        tenant_id: "t9",
        tenant_name: "Platform",
        organization_id: "o9",
        organization_name: "Globex",
        role: "admin",
      });
    }
    m = p.match(/^\/api\/v1\/me\/invites\/([^/]+)\/decline$/);
    if (m && method === "POST") {
      if (world.declineResponse) return world.declineResponse();
      invites = invites.filter((i) => i.id !== m![1]);
      return new Response(null, { status: 204 });
    }
    if (p === "/api/v1/tenants/t9/sessions" && method === "POST") {
      if (world.switchStatus) return apiError(world.switchStatus, "forbidden");
      return json({ tenant_id: "t9", expires_at: "2099-01-01T00:00:00Z" });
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

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <InvitationsSection zone="UTC" />
    </QueryClientProvider>,
    { toast: true },
  );
}

const realFetch = globalThis.fetch;
const realLocation = window.location;
let assign: ReturnType<typeof vi.fn>;
beforeEach(() => {
  toast.clear();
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

describe("Account invitations", () => {
  it("lists each invitation with its tenant, organization, role and sender", async () => {
    stubApi({ invites: [invite("i1")] });
    renderSection();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(await within(table).findByText("Platform in Globex")).toBeVisible();
    expect(within(table).getByText("admin")).toBeInTheDocument();
    expect(within(table).getByText("ada@globex.test")).toBeInTheDocument();
  });

  it("shows an empty state when there are none", async () => {
    stubApi();
    renderSection();
    expect(await screen.findByText(t.emptyTitle)).toBeInTheDocument();
  });

  it("shows an error with a retry when the list fails to load", async () => {
    const fn = stubApi({ listStatus: 500 });
    const { user } = renderSection();
    expect(await screen.findByText(t.errorTitle)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() =>
      expect(calls(fn, "GET", "/api/v1/me/invites").length).toBeGreaterThan(1),
    );
  });

  it("accepts, offers to switch, and switching changes tenant then reloads the app root", async () => {
    const fn = stubApi({ invites: [invite("i1")] });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.joined)).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/me/invites/i1/accept")).toHaveLength(1);
    // The row is gone: the list was refreshed.
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: t.accept })).toBeNull(),
    );

    await user.click(screen.getByRole("button", { name: t.switchTo }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
    expect(calls(fn, "POST", "/api/v1/tenants/t9/sessions")).toHaveLength(1);
  });

  it("keeps the current tenant with Stay here", async () => {
    const fn = stubApi({ invites: [invite("i1")] });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    await user.click(await screen.findByRole("button", { name: t.stayHere }));
    expect(screen.queryByText(t.joined)).toBeNull();
    expect(calls(fn, "POST", "/api/v1/tenants/t9/sessions")).toHaveLength(0);
    expect(assign).not.toHaveBeenCalled();
  });

  it("tells you when the switch fails and stays put", async () => {
    stubApi({ invites: [invite("i1")], switchStatus: 403 });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    await user.click(await screen.findByRole("button", { name: t.switchTo }));
    expect(
      await screen.findByText(/Couldn't switch tenants\./),
    ).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: t.switchTo })).toBeEnabled();
  });

  it("explains an invitation that is gone (404)", async () => {
    stubApi({
      invites: [invite("i1")],
      acceptResponse: () => apiError(404, "not_found"),
    });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.gone)).toBeInTheDocument();
    expect(screen.queryByText(t.joined)).toBeNull();
  });

  it("shows the server's readable message for a missing verified email (403)", async () => {
    stubApi({
      invites: [invite("i1")],
      acceptResponse: () =>
        apiError(403, "forbidden", "Verify an email on your GitHub account."),
    });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(
      await screen.findByText(/Verify an email on your GitHub account\./),
    ).toBeInTheDocument();
  });

  it("explains a seat limit (403 quota_exceeded)", async () => {
    stubApi({
      invites: [invite("i1")],
      acceptResponse: () => apiError(403, "quota_exceeded"),
    });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.seatLimit)).toBeInTheDocument();
  });

  it("asks before declining, then declines and removes the row", async () => {
    const fn = stubApi({ invites: [invite("i1")] });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.decline }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(t.declineTitle)).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/me/invites/i1/decline")).toHaveLength(0);
    await user.click(
      within(dialog).getByRole("button", { name: t.declineConfirm }),
    );
    expect(await screen.findByText(t.declined)).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/me/invites/i1/decline")).toHaveLength(1);
    expect(await screen.findByText(t.emptyTitle)).toBeInTheDocument();
  });

  it("cancelling the confirmation declines nothing", async () => {
    const fn = stubApi({ invites: [invite("i1")] });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.decline }));
    await screen.findByRole("alertdialog");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(calls(fn, "POST", "/api/v1/me/invites/i1/decline")).toHaveLength(0);
  });

  it("keeps the confirmation open with the reason when declining fails", async () => {
    stubApi({
      invites: [invite("i1")],
      declineResponse: () => apiError(404, "not_found"),
    });
    const { user } = renderSection();
    await user.click(await screen.findByRole("button", { name: t.decline }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: t.declineConfirm }),
    );
    expect(
      await within(dialog).findByText(/Couldn't decline the invitation\./),
    ).toBeInTheDocument();
  });

  it("can sort every column from its header", async () => {
    stubApi({ invites: [invite("i1")] });
    renderSection();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("Platform in Globex");
    expectEveryColumnSortable(table);
  });

  it("sorts by expiry from the header and reverses on a second click", async () => {
    stubApi({
      invites: [
        invite("i1", { expires_at: "2099-03-01T00:00:00Z" }),
        invite("i2", { expires_at: "2099-01-01T00:00:00Z" }),
        invite("i3", { expires_at: "2099-02-01T00:00:00Z" }),
      ],
    });
    const { user } = renderSection();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findAllByText(/in Globex/);
    const order = () =>
      within(table)
        .getAllByRole("row")
        .filter((r) => r.getAttribute("data-slot") === "table-row")
        .map((r) => r.getAttribute("data-row-id"));
    expect(order()).toEqual(["i1", "i2", "i3"]);
    const header = within(table).getByRole("button", { name: "Expires" });
    await user.click(header);
    expect(order()).toEqual(["i2", "i3", "i1"]);
    await user.click(header);
    expect(order()).toEqual(["i1", "i3", "i2"]);
  });

  it("has no axe violations with invitations and with the joined notice", async () => {
    stubApi({ invites: [invite("i1"), invite("i2", { tenant_name: "Data" })] });
    const { container, user } = renderSection();
    await screen.findAllByText(/in Globex/);
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getAllByRole("button", { name: t.accept })[0]!);
    await screen.findByText(t.joined);
    expect(await axe(container)).toHaveNoViolations();
  });
});
