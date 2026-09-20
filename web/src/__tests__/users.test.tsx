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
}: {
  users?: unknown[];
  hasMore?: boolean;
} = {}) {
  const fetchMock = vi.fn().mockImplementation((url: string, init?: RequestInit) => {
    if (url.includes("/users") && (!init || init.method === undefined || init.method === "GET")) {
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
});
