import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { Tokens } from "@/screens/tokens";
import { renderWithProviders, mockMe } from "@/test/render";

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch({
  tokens = [],
  hasMore = false,
  users = [],
}: {
  tokens?: unknown[];
  hasMore?: boolean;
  users?: unknown[];
} = {}) {
  const fetchMock = vi.fn().mockImplementation((url: string) => {
    if (url.includes("/tokens")) {
      return Promise.resolve(
        jsonResponse({ data: tokens, meta: { has_more: hasMore, next_cursor: hasMore ? "next" : undefined } }),
      );
    }
    if (url.includes("/users")) return Promise.resolve(jsonResponse({ data: users }));
    return Promise.resolve(jsonResponse({ data: [] }));
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

describe("Tokens", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when no tokens exist yet", async () => {
    stubFetch();
    renderWithProviders(<Tokens />);

    await waitFor(() => {
      expect(screen.getByText("No tokens issued yet")).toBeInTheDocument();
    });
  });

  it("shows Create/Revoke affordances when the caller has tokens:write", async () => {
    stubFetch({
      tokens: [
        { id: "tok1", tenant_id: "t1", name: "CI deploy key", role: "member", created_at: "2026-01-05T00:00:00Z" },
      ],
    });

    renderWithProviders(<Tokens />);

    await waitFor(() => {
      expect(screen.getByText("CI deploy key")).toBeInTheDocument();
    });
    expect(screen.getByRole("button", { name: "+ Create token" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Revoke CI deploy key" })).toBeInTheDocument();
  });

  it("hides Create/Revoke affordances outright — not disabled — when the caller lacks tokens:write", async () => {
    stubFetch({
      tokens: [
        { id: "tok1", tenant_id: "t1", name: "CI deploy key", role: "member", created_at: "2026-01-05T00:00:00Z" },
      ],
    });

    renderWithProviders(<Tokens />, {
      me: { ...mockMe, permissions: mockMe.permissions.filter((p) => p !== "tokens:write") },
    });

    await waitFor(() => {
      expect(screen.getByText("CI deploy key")).toBeInTheDocument();
    });
    expect(screen.queryByRole("button", { name: "+ Create token" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Revoke CI deploy key" })).not.toBeInTheDocument();
  });

  it("resolves 'Created by' to You, another member's email, or an em dash for no attribution", async () => {
    stubFetch({
      tokens: [
        { id: "tok1", tenant_id: "t1", name: "Mine", role: "admin", created_at: "2026-01-05T00:00:00Z", created_by: mockMe.user_id },
        { id: "tok2", tenant_id: "t1", name: "Theirs", role: "member", created_at: "2026-01-05T00:00:00Z", created_by: "u2" },
        { id: "tok3", tenant_id: "t1", name: "Bootstrap", role: "admin", created_at: "2026-01-05T00:00:00Z" },
      ],
      users: [{ id: "u2", tenant_id: "t1", email: "marcus@example.com", created_at: "2026-01-01T00:00:00Z", role: "member" }],
    });

    renderWithProviders(<Tokens />);

    await waitFor(() => expect(screen.getByText("Mine")).toBeInTheDocument());
    expect(screen.getByText("You")).toBeInTheDocument();
    expect(screen.getByText("marcus@example.com")).toBeInTheDocument();
    expect(screen.getByText("–")).toBeInTheDocument();
  });

  it("shows a Load more button only when the page reports has_more, and follows the cursor on click", async () => {
    const fetchMock = stubFetch({
      tokens: [{ id: "tok1", tenant_id: "t1", name: "CI deploy key", role: "member", created_at: "2026-01-05T00:00:00Z" }],
      hasMore: true,
    });

    renderWithProviders(<Tokens />);

    await waitFor(() => {
      expect(screen.getByText("Load more")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText("Load more"));

    await waitFor(() => {
      const lastCall = fetchMock.mock.calls.at(-1)?.[0] as string;
      expect(lastCall).toContain("cursor=next");
    });
  });
});
