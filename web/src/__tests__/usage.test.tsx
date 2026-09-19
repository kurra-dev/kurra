import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { Usage } from "@/screens/usage";
import { renderWithProviders } from "@/test/render";

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
      <a href={to}>{children}</a>
    ),
  };
});

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

describe("Usage", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows the real active-token count — the stat dashboard.tsx used to own before it was retired", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((url: string) => {
        if (url.includes("/tokens")) {
          return Promise.resolve(
            jsonResponse({ data: [{ id: "t1" }, { id: "t2" }] }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Usage />);

    await waitFor(() => {
      expect(screen.getByText("2 active")).toBeInTheDocument();
    });
  });
});
