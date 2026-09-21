import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { Account } from "@/screens/account";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

const tokens = [
  {
    id: "tok1",
    tenant_id: "t1",
    name: "My laptop",
    role: "member",
    created_at: "2026-01-01T00:00:00Z",
    last_used_at: "2026-01-02T00:00:00Z",
  },
];

const sessions = [
  {
    id: "sess-current",
    user_agent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
    ip: "203.0.113.5",
    created_at: "2026-01-01T00:00:00Z",
    last_seen_at: "2026-01-05T00:00:00Z",
    is_current: true,
  },
  {
    id: "sess-other",
    user_agent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1",
    ip: "198.51.100.7",
    created_at: "2026-01-02T00:00:00Z",
    last_seen_at: "2026-01-04T00:00:00Z",
    is_current: false,
  },
];

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch() {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/me/tokens") && (!init?.method || init.method === "GET")) {
        return Promise.resolve(jsonResponse({ data: tokens }));
      }
      if (url.endsWith("/me/tokens") && init?.method === "POST") {
        const body = JSON.parse(init.body as string);
        return Promise.resolve(
          jsonResponse({
            id: "tok-new",
            tenant_id: "t1",
            name: body.name,
            role: "member",
            plaintext: "kra_pat_abc123",
            created_at: "2026-01-06T00:00:00Z",
          }),
        );
      }
      if (url.includes("/me/tokens/") && init?.method === "DELETE") {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.endsWith("/me/sessions") && (!init?.method || init.method === "GET")) {
        return Promise.resolve(jsonResponse({ data: sessions }));
      }
      if (url.endsWith("/me/sessions") && init?.method === "DELETE") {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.includes("/me/sessions/") && init?.method === "DELETE") {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("Account", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("renders the caller's own profile card", async () => {
    stubFetch();

    renderWithProviders(<Account />, {
      me: { ...mockMe, name: "Priya Patel", role: "member" },
    });

    expect(screen.getByText("Priya Patel")).toBeInTheDocument();
    expect(screen.getByText("member")).toBeInTheDocument();
    expect(
      screen.getByText(`${mockMe.organization.name} / ${mockMe.tenant.name}`),
    ).toBeInTheDocument();
  });

  it("lists personal tokens and revokes one", async () => {
    stubFetch();

    renderWithProviders(<Account />);

    await waitFor(() => {
      expect(screen.getByText("My laptop")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByLabelText("Revoke My laptop"));
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Revoked My laptop");
    });
  });

  it("creates a personal token with no role picker and reveals the secret once", async () => {
    stubFetch();

    renderWithProviders(<Account />);
    await waitFor(() => {
      expect(screen.getByText("My laptop")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "+ Create token" }));
    fireEvent.change(screen.getByLabelText(/Name/), {
      target: { value: "CI runner" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create token" }));

    await waitFor(() => {
      expect(screen.getByText("kra_pat_abc123")).toBeInTheDocument();
    });
    expect(
      screen.queryByRole("combobox", { name: /role/i }),
    ).not.toBeInTheDocument();

    const postCall = (fetch as ReturnType<typeof vi.fn>).mock.calls.find(
      (call) => (call[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(JSON.parse(postCall![1].body as string)).toEqual({
      name: "CI runner",
    });
  });

  it("renders active sessions, tags the current one, and logs out another", async () => {
    stubFetch();

    renderWithProviders(<Account />);

    await waitFor(() => {
      expect(screen.getByText("Chrome on macOS")).toBeInTheDocument();
    });
    expect(screen.getByText("This session")).toBeInTheDocument();
    expect(screen.getByText("Safari on iOS")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Log out" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Logged out");
    });
  });

  it("shows each session's signed-in date and IP address, not just device/last-active", async () => {
    stubFetch();

    renderWithProviders(<Account />);

    await waitFor(() => {
      expect(screen.getByText("Chrome on macOS")).toBeInTheDocument();
    });
    // Both fields already travel on MySession/meSessionResponse — this
    // regression-tests that the UI actually renders them instead of
    // just fetching and discarding them.
    expect(screen.getByText("203.0.113.5", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("198.51.100.7", { exact: false })).toBeInTheDocument();
    expect(screen.getAllByText(/Signed in/).length).toBe(2);
  });

  it("logs out other sessions in bulk", async () => {
    stubFetch();

    renderWithProviders(<Account />);
    await waitFor(() => {
      expect(screen.getByText("Chrome on macOS")).toBeInTheDocument();
    });

    fireEvent.click(
      screen.getByRole("button", { name: "Log out other sessions" }),
    );
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Log out other sessions" }),
    );

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Logged out other sessions");
    });
  });
});
