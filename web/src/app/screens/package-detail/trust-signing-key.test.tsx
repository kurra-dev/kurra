import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { APP_BASE } from "../../lib/paths";
import type { SigningKey } from "../../lib/types-registries";
import type { ArtifactDetail } from "../../lib/types-package-detail";
import { TrustSection } from "./trust";
import type { PackageDetailModel } from "./use-package-detail";

// The Trust row of a file published to a hosted registry names the key that verified it. With registries:admin it looks
// the key up on the registry, to say what the tenant registered it as and whether it has been revoked since.

const NOW = new Date().toISOString();
const REGISTRY = "bb45ff9b-d0da-4771-99dd-b9af5a0b5feb";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const registered = (over: Partial<SigningKey> = {}): SigningKey => ({
  id: "k1",
  tenant_id: "t1",
  registry_id: REGISTRY,
  key_type: "openpgp",
  label: "release",
  public_key: "",
  fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
  key_id: "CF4EC4E63970F1E1",
  algorithm: "RSA",
  bits: 4096,
  created_at_key: NOW,
  expires_at_key: null,
  added_by: "u1",
  added_at: NOW,
  revoked_at: null,
  ...over,
});

const verified = (over: Partial<ArtifactDetail> = {}): ArtifactDetail => ({
  ecosystem: "maven",
  hosted: true,
  name: "io.kurra:demo",
  version: "1.0.0",
  path: "io/kurra/demo/1.0.0/demo-1.0.0.jar",
  storage_key: `${REGISTRY}/maven/blobs/abc`,
  size_bytes: 1,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 1,
  checksums: { sha256: "a".repeat(64), sha1: "b".repeat(40), sri: "sha512-x" },
  vulnerabilities: { status: "not_checked", reason: "" },
  attestations: { kind: "not_available", status: "not_available", reason: "" },
  governance: { decision: "allow", source: "allow" },
  registry_signature: {
    state: "verified",
    scheme: "signature",
    key_id: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
    verified_at: NOW,
    blocked: false,
    enforced_at: "publish",
  },
  ...over,
});

function stubKeys(keys: SigningKey[]) {
  const fn = vi.fn(async (input: string) => {
    const p = new URL(input, "http://x").pathname;
    if (p === `/api/v1/tenants/t1/registries/${REGISTRY}/signing-keys`)
      return json({ data: keys });
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

function renderTrust(a: ArtifactDetail, canAdminRegistries: boolean) {
  const m = {
    ecosystem: `${a.ecosystem}-published`,
    tenantID: "t1",
    canAdminRegistries,
    isNpm: false,
    hasPublishedProvenance: false,
    advisoryVerdict: undefined,
    entitled: () => true,
    entitlements: { isLoading: false, data: {} },
  } as unknown as PackageDetailModel;
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <TrustSection m={m} artifact={a} />
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("the key that verified a hosted file", () => {
  it("shows what the tenant registered it as and links to it on the registry", async () => {
    stubKeys([registered()]);
    renderTrust(verified(), true);
    expect(await screen.findByText("release")).toBeInTheDocument();
    expect(
      screen.getAllByText("DAB19C6C133BA2194EA45927CF4EC4E63970F1E1").length,
    ).toBeGreaterThan(1);
    const link = screen.getByRole("link", {
      name: "View release on the registry",
    });
    expect(link).toHaveAttribute(
      "href",
      `${APP_BASE}/registry/hosted?edit=${REGISTRY}&key=k1`,
    );
    expect(screen.queryByText(/has been revoked since/)).toBeNull();
  });

  it("says when the key has been revoked since, and keeps the result", async () => {
    stubKeys([registered({ revoked_at: NOW })]);
    renderTrust(verified(), true);
    expect(
      await screen.findByText(/This key has been revoked since/),
    ).toBeInTheDocument();
    expect(screen.getByText("Allowed")).toBeInTheDocument();
  });

  it("finds a key recorded by its long key id", async () => {
    stubKeys([registered()]);
    renderTrust(
      verified({
        registry_signature: {
          state: "verified",
          scheme: "signature",
          key_id: "CF4EC4E63970F1E1",
          verified_at: NOW,
          blocked: false,
          enforced_at: "publish",
        },
      }),
      true,
    );
    expect(await screen.findByText("release")).toBeInTheDocument();
  });

  it("shows only the key id, and asks the registry for nothing, without registries:admin", () => {
    const fn = stubKeys([registered()]);
    renderTrust(verified(), false);
    expect(
      screen.getByText("DAB19C6C133BA2194EA45927CF4EC4E63970F1E1"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /on the registry/ })).toBeNull();
    expect(fn).not.toHaveBeenCalled();
  });

  it("shows only the key id for a key the registry no longer lists", async () => {
    stubKeys([]);
    renderTrust(verified(), true);
    expect(
      await screen.findByText("DAB19C6C133BA2194EA45927CF4EC4E63970F1E1"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /on the registry/ })).toBeNull();
  });

  it("shows only the key id when the file's registry is not known", () => {
    const fn = stubKeys([registered()]);
    renderTrust(verified({ storage_key: "not-a-registry/abc" }), true);
    expect(
      screen.getByText("DAB19C6C133BA2194EA45927CF4EC4E63970F1E1"),
    ).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });
});
