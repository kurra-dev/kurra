import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent, within } from "@testing-library/react";

import { Users } from "@/screens/users";
import { renderWithProviders, mockMe } from "@/test/render";

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch({
  users = [],
  hasMore = false,
  invites = [],
}: {
  users?: unknown[];
  hasMore?: boolean;
  invites?: unknown[];
} = {}) {
  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    if (url.includes("/invites") && method === "GET") {
      return Promise.resolve(jsonResponse(invites));
    }
    if (url.includes("/invites") && method === "POST") {
      const body = JSON.parse((init?.body as string) ?? "{}");
      return Promise.resolve(
        jsonResponse({
          id: "invite-new",
          tenant_id: "t1",
          github_login: body.github_login,
          role: body.role,
          expires_at: "2026-12-01T00:00:00Z",
          created_at: "2026-01-01T00:00:00Z",
        }),
      );
    }
    if (url.includes("/invites") && method === "DELETE") {
      return Promise.resolve(new Response(null, { status: 204 }));
    }
    if (url.includes("/users") && method === "GET") {
      return Promise.resolve(
        jsonResponse({ data: users, meta: { has_more: hasMore, next_cursor: hasMore ? "next" : undefined } }),
      );
    }
    return Promise.resolve(jsonResponse({}));
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

describe("Users", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when no users exist yet", async () => {
    stubFetch();
    renderWithProviders(<Users />);

    await waitFor(() => {
      expect(screen.getByText("No users added yet")).toBeInTheDocument();
    });
  });

  it("shows a relative time for a user with recent activity, and 'Never' for one with none", async () => {
    stubFetch({
      users: [
        {
          id: "u1",
          tenant_id: "t1",
          email: "active@example.com",
          created_at: "2026-01-01T00:00:00Z",
          role: "admin",
          last_active_at: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
        },
        {
          id: "u2",
          tenant_id: "t1",
          email: "never@example.com",
          created_at: "2026-01-01T00:00:00Z",
          role: "member",
        },
      ],
    });

    renderWithProviders(<Users />);

    await waitFor(() => expect(screen.getByText("never@example.com")).toBeInTheDocument());
    expect(screen.getByText("5 minutes ago")).toBeInTheDocument();
    expect(screen.getByText("Never")).toBeInTheDocument();
  });

  it("shows Add/Remove/checkbox affordances when the caller has users:write", async () => {
    stubFetch({
      users: [
        { id: mockMe.user_id, tenant_id: "t1", email: "me@example.com", created_at: "2026-01-01T00:00:00Z", role: "admin" },
        { id: "u2", tenant_id: "t1", email: "other@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" },
      ],
    });

    renderWithProviders(<Users />);

    await waitFor(() => expect(screen.getByText("other@example.com")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "+ Add user" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove other@example.com" })).toBeInTheDocument();
    // Your own row can't be removed or bulk-selected.
    expect(screen.queryByRole("button", { name: `Remove me@example.com` })).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select other@example.com" })).not.toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Select me@example.com" })).toBeDisabled();
  });

  it("hides Add/Remove/checkboxes outright when the caller lacks users:write", async () => {
    stubFetch({
      users: [{ id: "u2", tenant_id: "t1", email: "other@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" }],
    });

    renderWithProviders(<Users />, {
      me: { ...mockMe, permissions: mockMe.permissions.filter((p) => p !== "users:write") },
    });

    await waitFor(() => expect(screen.getByText("other@example.com")).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "+ Add user" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove other@example.com" })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it("hides Sign out outright when the caller lacks sessions:revoke", async () => {
    stubFetch({
      users: [{ id: "u2", tenant_id: "t1", email: "other@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" }],
    });

    renderWithProviders(<Users />, {
      me: { ...mockMe, permissions: mockMe.permissions.filter((p) => p !== "sessions:revoke") },
    });

    await waitFor(() => expect(screen.getByText("other@example.com")).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: /Sign .* out everywhere/ })).not.toBeInTheDocument();
  });

  it("selecting rows shows a bulk-action bar that removes every selected user", async () => {
    const fetchMock = stubFetch({
      users: [
        { id: mockMe.user_id, tenant_id: "t1", email: "me@example.com", created_at: "2026-01-01T00:00:00Z", role: "admin" },
        { id: "u2", tenant_id: "t1", email: "alice@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" },
        { id: "u3", tenant_id: "t1", email: "bob@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" },
      ],
    });

    renderWithProviders(<Users />);
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("checkbox", { name: "Select alice@example.com" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select bob@example.com" }));

    expect(await screen.findByText("2 selected")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));

    await waitFor(() => {
      const deletes = fetchMock.mock.calls.filter(([, init]) => (init as RequestInit | undefined)?.method === "DELETE");
      expect(deletes).toHaveLength(2);
    });
  });

  it("select-all only selects rows other than yourself", async () => {
    stubFetch({
      users: [
        { id: mockMe.user_id, tenant_id: "t1", email: "me@example.com", created_at: "2026-01-01T00:00:00Z", role: "admin" },
        { id: "u2", tenant_id: "t1", email: "alice@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" },
      ],
    });

    renderWithProviders(<Users />);
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all users" }));

    expect(await screen.findByText("1 selected")).toBeInTheDocument();
  });

  it("shows a Load more button only when the page reports has_more", async () => {
    stubFetch({
      users: [{ id: "u2", tenant_id: "t1", email: "other@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" }],
      hasMore: true,
    });

    renderWithProviders(<Users />);

    await waitFor(() => {
      expect(screen.getByText("Load more")).toBeInTheDocument();
    });
  });

  it("lists pending invites with a Revoke button when the caller has users:write", async () => {
    stubFetch({
      invites: [
        {
          id: "invite-1",
          tenant_id: "t1",
          github_login: "octocat",
          role: "member",
          invited_by: mockMe.user_id,
          expires_at: "2026-12-01T00:00:00Z",
          created_at: "2026-01-01T00:00:00Z",
        },
      ],
    });

    renderWithProviders(<Users />);

    await waitFor(() => expect(screen.getByText("Pending invites")).toBeInTheDocument());
    expect(screen.getByText("octocat")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Revoke invite for octocat" })).toBeInTheDocument();
  });

  it("hides + Invite by GitHub and Revoke outright when the caller lacks users:write", async () => {
    stubFetch({
      invites: [
        {
          id: "invite-1",
          tenant_id: "t1",
          github_login: "octocat",
          role: "member",
          expires_at: "2026-12-01T00:00:00Z",
          created_at: "2026-01-01T00:00:00Z",
        },
      ],
    });

    renderWithProviders(<Users />, {
      me: { ...mockMe, permissions: mockMe.permissions.filter((p) => p !== "users:write") },
    });

    await waitFor(() => expect(screen.getByText("Pending invites")).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "+ Invite by GitHub" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Revoke invite for octocat" })).not.toBeInTheDocument();
  });

  it("creates an invite via the dialog", async () => {
    const fetchMock = stubFetch();
    renderWithProviders(<Users />);

    await waitFor(() => expect(screen.getByText("No users added yet")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "+ Invite by GitHub" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/GitHub username/), {
      target: { value: "octocat" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Invite" }));

    await waitFor(() => {
      const posts = fetchMock.mock.calls.filter(
        ([url, init]) =>
          (url as string).includes("/invites") && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(posts).toHaveLength(1);
      const body = JSON.parse((posts[0]![1] as RequestInit).body as string);
      expect(body).toEqual({ github_login: "octocat", role: "member" });
    });
  });

  it("surfaces a 409 duplicate-invite error inline in the dialog", async () => {
    const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      if ((url as string).includes("/invites") && method === "POST") {
        return Promise.resolve(
          new Response(
            JSON.stringify({ error: { code: "conflict", message: "this tenant already has a pending invite for this github login" } }),
            { status: 409, headers: { "content-type": "application/json" } },
          ),
        );
      }
      if ((url as string).includes("/invites")) return Promise.resolve(jsonResponse([]));
      if ((url as string).includes("/users")) {
        return Promise.resolve(jsonResponse({ data: [], meta: { has_more: false } }));
      }
      return Promise.resolve(jsonResponse({}));
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<Users />);

    await waitFor(() => expect(screen.getByText("No users added yet")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "+ Invite by GitHub" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/GitHub username/), {
      target: { value: "octocat" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Invite" }));

    expect(
      await within(dialog).findByText("this tenant already has a pending invite for this github login"),
    ).toBeInTheDocument();
  });

  it("revokes a pending invite", async () => {
    const fetchMock = stubFetch({
      invites: [
        {
          id: "invite-1",
          tenant_id: "t1",
          github_login: "octocat",
          role: "member",
          expires_at: "2026-12-01T00:00:00Z",
          created_at: "2026-01-01T00:00:00Z",
        },
      ],
    });

    renderWithProviders(<Users />);
    await waitFor(() => expect(screen.getByText("octocat")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "Revoke invite for octocat" }));

    await waitFor(() => {
      const deletes = fetchMock.mock.calls.filter(
        ([url, init]) =>
          (url as string).includes("/invites/invite-1") &&
          (init as RequestInit | undefined)?.method === "DELETE",
      );
      expect(deletes).toHaveLength(1);
    });
  });
});
