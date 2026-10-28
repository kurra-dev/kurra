import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageDetailPane } from ".";

// What a hosted registry catalogues: a PyPI upload is the sdist, the wheel and the wheel's .metadata, and an npm
// tarball's row has no version of its own (the version is in the file name, as in a mirror's).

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

const row = (
  ecosystem: string,
  name: string,
  version: string,
  path: string,
) => ({
  storage_key: `k1/${ecosystem}/${name}/${path}`,
  ecosystem,
  hosted: true,
  name,
  version,
  path,
  size_bytes: 2048,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 0,
});

function stubApi(versions: ReturnType<typeof row>[]) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const u = new URL(input, "http://x");
      const p = u.pathname;
      if (p.endsWith("/artifacts/versions"))
        return json({ data: versions, meta: { has_more: false } });
      if (p.endsWith("/artifacts/lookup")) {
        const hit =
          versions.find((v) => v.path === u.searchParams.get("path")) ??
          versions[0]!;
        return json({
          ...hit,
          checksums: { sha256: "a".repeat(64) },
          vulnerabilities: { status: "not_checked", reason: "" },
          attestations: {
            kind: "not_available",
            status: "not_available",
            reason: "",
          },
          governance: { decision: "allow", source: "allow" },
        });
      }
      if (p.endsWith("/oci-images/tags")) return json({ data: [] });
      if (p.endsWith("/security/advisory-verdicts")) return json({ data: [] });
      return json({}, 404);
    }),
  );
}

function renderPane(ecosystem: string, name: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <PackageDetailPane ecosystem={ecosystem} name={name} />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("a package published to a hosted registry", () => {
  it("lists a PyPI upload's files in the files table, not a platform picker", async () => {
    stubApi([
      row("pypi", "widget", "1.0", "widget-1.0.tar.gz"),
      row("pypi", "widget", "1.0", "widget-1.0-py3-none-any.whl.metadata"),
      row("pypi", "widget", "1.0", "widget-1.0-py3-none-any.whl"),
    ]);
    renderPane("pypi-published", "widget");

    const table = await screen.findByRole("table");
    expect(within(table).getByText("Source distribution")).toBeInTheDocument();
    expect(within(table).getByText("Wheel")).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Platform" })).toBeNull();
    expect(screen.getByRole("combobox", { name: "Version" })).toHaveValue(
      "1.0",
    );
  });

  it("names an npm version from its tarball, not by the file name", async () => {
    stubApi([
      row("npm", "widget", "", "widget-2.0.0.tgz"),
      row("npm", "widget", "", "widget-1.0.0.tgz"),
    ]);
    renderPane("npm-published", "widget");

    expect(
      await screen.findByRole("combobox", { name: "Version" }),
    ).toHaveValue("2.0.0");
  });

  it("lists a version's file even when it is the only one", async () => {
    for (const [ecosystem, id, file] of [
      ["cargo", "cargo-published", "widget-1.0.0.crate"],
      ["rubygems", "rubygems-published", "widget-1.0.0.gem"],
      ["nuget", "nuget-published", "widget.1.0.0.nupkg"],
      ["npm", "npm-published", "widget-1.0.0.tgz"],
      ["helm", "helm-published", "widget-1.0.0.tgz"],
    ] as const) {
      stubApi([row(ecosystem, "widget", "1.0.0", file)]);
      const { unmount } = renderPane(id, "widget");
      const table = await screen.findByRole("table");
      expect(table.textContent, `${ecosystem} file`).toContain(file);
      unmount();
      vi.unstubAllGlobals();
    }
  });
});
