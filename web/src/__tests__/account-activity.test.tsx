import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { AccountActivity } from "@/screens/account-activity";
import { renderWithProviders } from "@/test/render";

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const page1 = {
  data: [
    {
      action: "tenant.update",
      detail: "renamed",
      tenant_name: "Default",
      created_at: "2026-01-05T00:00:00Z",
    },
    {
      action: "session.create",
      detail: "dev login",
      tenant_name: "Default",
      created_at: "2026-01-01T00:00:00Z",
    },
  ],
  meta: {
    has_more: true,
    next_cursor: "opaque-cursor-1",
    available_actions: ["session.create", "tenant.update"],
  },
};

const page2 = {
  data: [
    {
      action: "session.create",
      detail: "older login",
      tenant_name: "Default",
      created_at: "2025-12-01T00:00:00Z",
    },
  ],
  meta: { has_more: false, available_actions: ["session.create", "tenant.update"] },
};

describe("AccountActivity", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows recent activity newest first, with the action filter's known options", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(() => Promise.resolve(jsonResponse(page1))),
    );

    renderWithProviders(<AccountActivity />);

    await waitFor(() => {
      expect(screen.getByText("Tenant update")).toBeInTheDocument();
    });
    expect(screen.getByText("Session create")).toBeInTheDocument();

    // Newest first: tenant.update (Jan 5) before session.create (Jan 1).
    const rows = screen.getAllByRole("row").slice(1); // drop the header row
    expect(within(rows[0]!).getByText("Tenant update")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("Session create")).toBeInTheDocument();

    // The action filter is a real Select trigger, not driven open here —
    // see sso-panel.test.tsx's note on why (jsdom + Radix Select).
    expect(
      screen.getByRole("combobox", { name: "Action" }),
    ).toBeInTheDocument();
  });

  it("follows the cursor when Load more is clicked", async () => {
    const fetchMock = vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      if (url.includes("cursor=opaque-cursor-1")) {
        return Promise.resolve(jsonResponse(page2));
      }
      return Promise.resolve(jsonResponse(page1));
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<AccountActivity />);
    await waitFor(() => {
      expect(screen.getByText("Tenant update")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Load more" }));

    await waitFor(() => {
      expect(screen.getByText("older login")).toBeInTheDocument();
    });
    // Page 1's rows stay visible — Load more appends, it doesn't replace.
    expect(screen.getByText("Tenant update")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Load more" }),
    ).not.toBeInTheDocument();
  });

  it("re-fetches with a from/to range when the date filters change", async () => {
    const fetchMock = vi
      .fn()
      .mockImplementation(() => Promise.resolve(jsonResponse(page1)));
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<AccountActivity />);
    await waitFor(() => {
      expect(screen.getByText("Tenant update")).toBeInTheDocument();
    });

    fireEvent.change(screen.getByLabelText("From"), {
      target: { value: "2026-01-01" },
    });
    fireEvent.change(screen.getByLabelText("To"), {
      target: { value: "2026-01-31" },
    });

    await waitFor(() => {
      const lastCall = fetchMock.mock.calls.at(-1)?.[0] as string;
      expect(lastCall).toContain("from=2026-01-01T00%3A00%3A00.000Z");
      expect(lastCall).toContain("to=2026-01-31T23%3A59%3A59.000Z");
    });

    // Clear filters resets both, and the date inputs empty out.
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(screen.getByLabelText("From")).toHaveValue("");
    expect(screen.getByLabelText("To")).toHaveValue("");
  });

  it("shows an empty state with no activity", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(() =>
        Promise.resolve(
          jsonResponse({ data: [], meta: { has_more: false, available_actions: [] } }),
        ),
      ),
    );

    renderWithProviders(<AccountActivity />);

    await waitFor(() => {
      expect(screen.getByText("No recorded activity yet.")).toBeInTheDocument();
    });
  });
});
