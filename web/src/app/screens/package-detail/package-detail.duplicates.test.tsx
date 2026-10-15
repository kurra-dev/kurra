import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageDetailPane } from ".";

// Two registries cached the same file: the pane tells their rows apart by storage key.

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
const PATH = "lodash/-/lodash-4.17.21.tgz";
const PUBLIC_KEY = "aaaaaaaa-1111/npm/lodash/lodash/-/lodash-4.17.21.tgz";
const INTERNAL_KEY = "bbbbbbbb-2222/npm/lodash/lodash/-/lodash-4.17.21.tgz";

const row = (storageKey: string, upstream: string, path = PATH) => ({
  storage_key: storageKey,
  ecosystem: "npm",
  name: "lodash",
  version: "",
  path,
  size_bytes: 2048,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 3,
  upstream: { name: upstream, host: `${upstream}.example`, well_known: false },
});

const detail = (r: ReturnType<typeof row>, sha: string) => ({
  ...r,
  checksums: { sha256: sha, sha1: "b".repeat(40), sri: "sha512-abc" },
  vulnerabilities: { status: "not_checked", reason: "" },
  attestations: { kind: "not_available", status: "not_available", reason: "" },
  governance: { decision: "allow", source: "allow" },
});

const publicRow = row(PUBLIC_KEY, "Public npm");
const internalRow = row(INTERNAL_KEY, "Internal npm");
const sha = (c: string) => c.repeat(64);

function stubApi(
  versions: ReturnType<typeof row>[],
  shaOf: (k?: string) => string,
) {
  const fn = vi.fn(async (input: string) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    if (p.endsWith("/artifacts/versions"))
      return json({ data: versions, meta: { has_more: false } });
    if (p.endsWith("/artifacts/lookup")) {
      const key = url.searchParams.get("storage_key") ?? undefined;
      const rows = versions.filter(
        (v) => key === undefined || v.storage_key === key,
      );
      // The API refuses to guess between two registries' copies.
      if (rows.length > 1)
        return json({ error: { code: "conflict", message: "ambiguous" } }, 409);
      return json(detail(rows[0]!, shaOf(key)));
    }
    if (p.endsWith("/oci-images/tags")) return json({ data: [] });
    if (p.endsWith("/security/advisory-verdicts")) return json({ data: [] });
    if (p.endsWith("/entitlements")) return json({}, 404);
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const lookups = (fn: ReturnType<typeof stubApi>) =>
  fn.mock.calls
    .map(([input]) => new URL(input as string, "http://x"))
    .filter((u) => u.pathname.endsWith("/artifacts/lookup"));

function renderPane(props: { storageKey?: string; selected?: boolean }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <PackageDetailPane
          ecosystem="npm"
          name="lodash"
          {...(props.selected === false ? {} : { version: "", path: PATH })}
          storageKey={props.storageKey}
        />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("a path cached by two registries", () => {
  it("looks up the copy the link names", async () => {
    const fn = stubApi([publicRow, internalRow], () => sha("a"));
    renderPane({ storageKey: INTERNAL_KEY });
    await waitFor(() =>
      expect(
        lookups(fn).some(
          (u) => u.searchParams.get("storage_key") === INTERNAL_KEY,
        ),
      ).toBe(true),
    );
    expect(screen.queryByText("Nothing cached for this selection")).toBeNull();
    // Both copies are listed by the registry that cached them.
    expect(
      await screen.findByRole("combobox", { name: "Registry" }),
    ).toBeInTheDocument();
    // Two registries' copies are one file, not "(2 files)".
    expect(screen.getByRole("combobox", { name: "Version" })).toHaveValue(
      "4.17.21",
    );
  });

  it("opens the most recently cached copy for a link without a key", async () => {
    const fn = stubApi([publicRow, internalRow], () => sha("a"));
    renderPane({});
    await waitFor(() =>
      expect(
        lookups(fn).some(
          (u) => u.searchParams.get("storage_key") === PUBLIC_KEY,
        ),
      ).toBe(true),
    );
    // No lookup went out without a key, so the API never answered 409.
    expect(lookups(fn).every((u) => u.searchParams.has("storage_key"))).toBe(
      true,
    );
    expect(screen.queryByText("Nothing cached for this selection")).toBeNull();
    expect(screen.queryByText(/couldn.t load/i)).toBeNull();
  });

  it("warns when the copies' checksums differ", async () => {
    stubApi([publicRow, internalRow], (k) =>
      k === INTERNAL_KEY ? sha("b") : sha("a"),
    );
    renderPane({ storageKey: PUBLIC_KEY });
    expect(
      await screen.findByText("Registries cached different files"),
    ).toBeInTheDocument();
  });

  it("stays quiet when the copies are identical", async () => {
    const fn = stubApi([publicRow, internalRow], () => sha("a"));
    renderPane({ storageKey: PUBLIC_KEY });
    await waitFor(() => expect(lookups(fn).length).toBeGreaterThanOrEqual(2));
    await waitFor(() =>
      expect(screen.queryByText(/^Loading/)).not.toBeInTheDocument(),
    );
    expect(screen.queryByText("Registries cached different files")).toBeNull();
  });
});

describe("a path cached once", () => {
  it("never sends a storage key", async () => {
    const fn = stubApi([publicRow], () => sha("a"));
    renderPane({});
    await waitFor(() => expect(lookups(fn).length).toBeGreaterThan(0));
    expect(lookups(fn).every((u) => !u.searchParams.has("storage_key"))).toBe(
      true,
    );
    expect(screen.queryByRole("combobox", { name: "Registry" })).toBeNull();
  });
});
