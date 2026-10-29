import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageDetailPane } from ".";

// A provider published to a hosted Terraform registry has the same rows a mirror's has: a zip per platform and
// the SHA256SUMS and its signature, which carry no platform.

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["entitlements:read"],
  tenant: { id: "t1", name: "Acme", slug: "acme" },
  organization: { id: "o1", name: "Org" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const NOW = new Date().toISOString();
const NAME = "providers/acme/widget";

const row = (file: string, platform?: string) => ({
  storage_key: `k1/terraform/${NAME}/0.1.0/${file}`,
  ecosystem: "terraform",
  hosted: true,
  name: NAME,
  version: "0.1.0",
  path: file,
  platform,
  size_bytes: 2048,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 0,
});

const versions = [
  row("terraform-provider-widget_0.1.0_linux_amd64.zip", "linux_amd64"),
  row("terraform-provider-widget_0.1.0_darwin_amd64.zip", "darwin_amd64"),
  row("SHA256SUMS"),
  row("SHA256SUMS.sig"),
];

function stubApi(download?: () => Response) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/artifacts/download") && download) return download();
      if (p.endsWith("/artifacts/versions"))
        return json({ data: versions, meta: { has_more: false } });
      if (p.endsWith("/artifacts/lookup"))
        return json({
          ...versions[0],
          checksums: { sha256: "a".repeat(64) },
          vulnerabilities: { status: "not_checked", reason: "" },
          attestations: {
            kind: "not_available",
            status: "not_available",
            reason: "",
          },
          governance: { decision: "allow", source: "allow" },
        });
      if (p.endsWith("/oci-images/tags")) return json({ data: [] });
      if (p.endsWith("/security/advisory-verdicts")) return json({ data: [] });
      return json({}, 404);
    }),
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("a provider published to a hosted Terraform registry", () => {
  it("lists its platforms in a table, not a platform picker, and leaves the checksum files out of them", async () => {
    stubApi();
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={me}>
          <PackageDetailPane ecosystem="terraform-published" name={NAME} />
        </AuthProvider>
      </QueryClientProvider>,
    );

    const table = await screen.findByRole("table");
    expect(within(table).getByText("linux_amd64")).toBeInTheDocument();
    expect(within(table).getByText("darwin_amd64")).toBeInTheDocument();
    expect(within(table).queryByText("SHA256SUMS")).toBeNull();
    expect(within(table).queryByText("SHA256SUMS.sig")).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Platform" })).toBeNull();
    // The two platforms are what the version counts.
    expect(screen.getByRole("combobox", { name: "Version" })).toHaveValue(
      "0.1.0 (2 platforms)",
    );
  });

  const renderPane = () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    return renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={me}>
          <PackageDetailPane ecosystem="terraform-published" name={NAME} />
        </AuthProvider>
      </QueryClientProvider>,
      { toast: true },
    );
  };
  const ZIP = "terraform-provider-widget_0.1.0_linux_amd64.zip";

  it("opens the download link the API minted for a platform zip", async () => {
    stubApi(() =>
      json({
        status: "ok",
        url: "https://storage.example/zip",
        expires_at: NOW,
      }),
    );
    const open = vi.fn();
    vi.stubGlobal("open", open);
    const { user } = renderPane();
    await user.click(
      await screen.findByRole("button", { name: `Download ${ZIP}` }),
    );
    await waitFor(() =>
      expect(open).toHaveBeenCalledWith(
        "https://storage.example/zip",
        "_blank",
        "noopener,noreferrer",
      ),
    );
  });

  it("says why a download link could not be made, not only that it could not", async () => {
    stubApi(() =>
      json(
        { error: { code: "not_found", message: "artifact not found" } },
        404,
      ),
    );
    const { user } = renderPane();
    await user.click(
      await screen.findByRole("button", { name: `Download ${ZIP}` }),
    );
    expect(
      await screen.findByText(
        /Couldn't get a download link\. It doesn't exist, or you don't have access to it/,
      ),
    ).toBeInTheDocument();
  });
});
