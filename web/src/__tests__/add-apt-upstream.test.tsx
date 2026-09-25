import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { AddAptUpstream } from "@/screens/add-apt-upstream";
import { renderWithProviders } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return { ...actual, useNavigate: () => navigate };
});

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

describe("AddAptUpstream", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    navigate.mockClear();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("submits name/slug/upstream_base and navigates back to Upstreams on success", async () => {
    let postedBody: Record<string, string> | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith("/apt-upstreams") && init?.method === "POST") {
          postedBody = JSON.parse(init.body as string);
          return Promise.resolve(
            jsonResponse({
              id: "apt1",
              tenant_id: "t1",
              name: postedBody!.name,
              slug: postedBody!.slug,
              upstream_base: postedBody!.upstream_base,
              created_at: "2026-08-01T00:00:00Z",
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<AddAptUpstream />);

    fireEvent.change(screen.getByLabelText(/^Name/), {
      target: { value: "Debian bookworm" },
    });
    fireEvent.change(screen.getByLabelText(/^Slug/), {
      target: { value: "debian" },
    });
    fireEvent.change(screen.getByLabelText(/^Upstream base/), {
      target: { value: "https://deb.debian.org/debian" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add APT upstream" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "Added apt upstream Debian bookworm",
      );
    });
    expect(postedBody).toEqual({
      name: "Debian bookworm",
      slug: "debian",
      upstream_base: "https://deb.debian.org/debian",
    });
    expect(navigate).toHaveBeenCalledWith({ to: "/registry/upstreams" });
  });

  it("rejects a slug containing a slash before ever calling the API", async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ data: [] }));
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<AddAptUpstream />);

    fireEvent.change(screen.getByLabelText(/^Name/), {
      target: { value: "Debian" },
    });
    fireEvent.change(screen.getByLabelText(/^Slug/), {
      target: { value: "debian/bookworm" },
    });
    fireEvent.change(screen.getByLabelText(/^Upstream base/), {
      target: { value: "https://deb.debian.org/debian" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add APT upstream" }));

    expect(
      await screen.findByText(/Slug must be a single URL path segment/),
    ).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.filter(([u]) =>
        String(u).includes("/apt-upstreams"),
      ),
    ).toHaveLength(0);
  });
});
