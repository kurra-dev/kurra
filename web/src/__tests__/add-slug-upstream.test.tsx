import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { AddSlugUpstream } from "@/screens/add-slug-upstream";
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

describe("AddSlugUpstream", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    navigate.mockClear();
    toast.success.mockClear();
  });

  it.each([
    ["composer", "Composer", "https://repo.packagist.org"],
    ["rpm", "RPM", "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64"],
  ] as const)(
    "posts a mirror %s upstream with kind and navigates back",
    async (ecosystem, label, base) => {
      let postedBody: Record<string, string> | undefined;
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
          if (
            String(input).endsWith(`/${ecosystem}-upstreams`) &&
            init?.method === "POST"
          ) {
            postedBody = JSON.parse(init.body as string);
            return Promise.resolve(jsonResponse({ id: "u1", ...postedBody }));
          }
          return Promise.resolve(jsonResponse({ data: [] }));
        }),
      );

      renderWithProviders(<AddSlugUpstream ecosystem={ecosystem} />);
      fireEvent.change(screen.getByLabelText(/^Name/), { target: { value: "Main" } });
      fireEvent.change(screen.getByLabelText(/^Slug/), { target: { value: "main" } });
      fireEvent.change(screen.getByLabelText(/^Upstream base/), { target: { value: base } });
      fireEvent.click(screen.getByRole("button", { name: `Add ${label} Upstream` }));

      await waitFor(() =>
        expect(toast.success).toHaveBeenCalledWith(`Added ${label} upstream Main`),
      );
      expect(postedBody).toEqual({
        name: "Main",
        slug: "main",
        kind: "mirror",
        upstream_base: base,
      });
      expect(navigate).toHaveBeenCalledWith({ to: "/registry/upstreams" });
    },
  );

  it("rejects a slug of '..' before calling the API", async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ data: [] }));
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<AddSlugUpstream ecosystem="composer" />);
    fireEvent.change(screen.getByLabelText(/^Name/), { target: { value: "X" } });
    fireEvent.change(screen.getByLabelText(/^Slug/), { target: { value: ".." } });
    fireEvent.change(screen.getByLabelText(/^Upstream base/), {
      target: { value: "https://repo.packagist.org" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add Composer Upstream" }));

    expect(
      await screen.findByText(/Slug must be a single URL path segment/),
    ).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.filter(([u]) => String(u).includes("composer-upstreams")),
    ).toHaveLength(0);
  });
});
