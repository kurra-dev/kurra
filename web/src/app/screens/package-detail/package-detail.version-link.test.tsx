import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageDetailPane } from ".";

// A link that names a version but no file (the security advisories list) opens that version's cached file.

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["entitlements:read"],
  tenant: { id: "t1", name: "Acme", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Org" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const NOW = new Date().toISOString();

const row = (version: string, path: string) => ({
  storage_key: `aaaaaaaa-1111/npm/jquery/${path}`,
  ecosystem: "npm",
  name: "jquery",
  version,
  path,
  size_bytes: 2048,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 1,
  upstream: {
    name: "npm Registry",
    host: "registry.npmjs.org",
    well_known: true,
  },
});

const detail = (r: ReturnType<typeof row>) => ({
  ...r,
  checksums: {
    sha256: "a".repeat(64),
    sha1: "b".repeat(40),
    sri: "sha512-abc",
  },
  vulnerabilities: { status: "not_checked", reason: "" },
  attestations: { kind: "not_available", status: "not_available", reason: "" },
  governance: { decision: "allow", source: "allow" },
});

const cached = [
  row("3.4.0", "jquery-3.4.0.tgz"),
  row("3.5.1", "jquery-3.5.1.tgz"),
];

function stubApi() {
  const fn = vi.fn(async (input: string) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    if (p.endsWith("/artifacts/versions"))
      return json({ data: cached, meta: { has_more: false } });
    if (p.endsWith("/artifacts/lookup")) {
      const found = cached.find((v) => v.path === url.searchParams.get("path"));
      if (!found)
        return json(
          { error: { code: "bad_request", message: "path is required" } },
          400,
        );
      return json(detail(found));
    }
    if (p.endsWith("/oci-images/tags")) return json({ data: [] });
    if (p.endsWith("/security/advisory-verdicts")) return json({ data: [] });
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const lookups = (fn: ReturnType<typeof stubApi>) =>
  fn.mock.calls
    .map(([input]) => new URL(input as string, "http://x"))
    .filter((u) => u.pathname.endsWith("/artifacts/lookup"));

function renderPane(props: { version?: string; path?: string }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <PackageDetailPane ecosystem="npm" name="jquery" {...props} />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("a link that names a version and no file", () => {
  it("looks up that version's cached file, never an empty path", async () => {
    const fn = stubApi();
    renderPane({ version: "3.5.1" });
    await waitFor(() =>
      expect(
        lookups(fn).some(
          (u) => u.searchParams.get("path") === "jquery-3.5.1.tgz",
        ),
      ).toBe(true),
    );
    expect(lookups(fn).some((u) => !u.searchParams.get("path"))).toBe(false);
    expect(screen.queryByText("Nothing cached for this selection")).toBeNull();
    expect(
      await screen.findByRole("combobox", { name: "Version" }),
    ).toHaveValue("3.5.1");
  });

  it("still says nothing is cached for a version that is not", async () => {
    stubApi();
    renderPane({ version: "9.9.9" });
    expect(
      await screen.findByText("Nothing cached for this selection"),
    ).toBeInTheDocument();
  });
});
