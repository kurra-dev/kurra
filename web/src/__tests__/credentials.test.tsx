import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { Credentials } from "@/screens/credentials";
import { renderWithProviders } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

const upstreams = [
  {
    id: "up1",
    tenant_id: "t1",
    name: "Docker Hub mirror",
    hostname: "mirror.acme.internal",
    upstream_host: "registry-1.docker.io",
    ecosystem: "docker",
    created_at: "2026-08-01T00:00:00Z",
  },
];

const credentials = [
  {
    id: "cred1",
    tenant_id: "t1",
    ecosystem: "npm",
    scheme: "bearer",
    created_at: "2026-08-01T00:00:00Z",
  },
  {
    id: "cred2",
    tenant_id: "t1",
    ecosystem: "docker",
    upstream_id: "up1",
    scheme: "basic",
    username: "svc-account",
    created_at: "2026-08-01T00:00:00Z",
  },
];

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch() {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/upstreams")) {
        return Promise.resolve(jsonResponse({ data: upstreams }));
      }
      if (url.endsWith("/credentials") && (!init?.method || init.method === "GET")) {
        return Promise.resolve(jsonResponse({ data: credentials }));
      }
      if (url.includes("/credentials/") && init?.method === "DELETE") {
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    }),
  );
}

describe("Credentials", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("shows the real default upstream host and Default type for a fixed-upstream ecosystem", async () => {
    stubFetch();

    renderWithProviders(<Credentials />);

    await waitFor(() => {
      expect(screen.getByText("registry.npmjs.org")).toBeInTheDocument();
    });
    expect(screen.getByText("Default")).toBeInTheDocument();
  });

  it("shows the mirror hostname and Mirror type for an OCI credential", async () => {
    stubFetch();

    renderWithProviders(<Credentials />);

    await waitFor(() => {
      expect(screen.getByText("mirror.acme.internal")).toBeInTheDocument();
    });
    expect(screen.getByText("Mirror")).toBeInTheDocument();
    expect(screen.getByText("basic — svc-account")).toBeInTheDocument();
  });

  it("revokes a credential", async () => {
    stubFetch();

    renderWithProviders(<Credentials />);
    await waitFor(() => {
      expect(screen.getByText("registry.npmjs.org")).toBeInTheDocument();
    });

    fireEvent.click(
      screen.getByRole("button", { name: "Revoke npm credential" }),
    );
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Credential revoked");
    });
  });

  it("switches the Add credential form between a fixed default note and a mirror-upstream picker", async () => {
    stubFetch();

    renderWithProviders(<Credentials />);
    await waitFor(() => {
      expect(screen.getByText("registry.npmjs.org")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "+ Add credential" }));

    expect(
      screen.getByText("registry.npmjs.org", { selector: "span" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByLabelText(/^Upstream/),
    ).not.toBeInTheDocument();
  });
});
