import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { PackageDetail } from "@/screens/package-detail";
import { renderWithProviders } from "@/test/render";

const params = { ecosystem: "npm", name: "left-pad", version: "1.3.0", path: "" };

const artifactBody = {
  ecosystem: "npm",
  name: "left-pad",
  version: "1.3.0",
  path: "",
  size_bytes: 1024,
  cached_at: "2026-09-01T00:00:00Z",
  last_accessed_at: "2026-09-02T00:00:00Z",
  download_count: 3,
  checksums: { sha256: "sha256hex", sha1: "sha1hex", sri: "sha512-sri" },
  vulnerabilities: { status: "not_available", reason: "no scanner configured" },
  attestations: { status: "not_available", reason: "no attestation backend configured" },
  governance: { decision: "allow" },
};

function stubFetch(entitlements: Record<string, unknown>) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      const body = url.includes("/entitlements") ? entitlements : artifactBody;
      return Promise.resolve(
        new Response(JSON.stringify(body), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      );
    }),
  );
}

describe("PackageDetail", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders checksums and the not-yet-available CVE/attestation placeholders", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });
    expect(screen.getAllByText(/Not yet available\./).length).toBe(2);
  });

  it("locks the governance panel when artifact_governance isn't entitled", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText(/Enterprise feature\./)).toBeInTheDocument();
    });
    expect(screen.queryByText("Blacklist")).not.toBeInTheDocument();
  });

  it("shows Blacklist/Isolate actions when licensed and the artifact is currently allowed", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Blacklist")).toBeInTheDocument();
    });
    expect(screen.getByText("Isolate")).toBeInTheDocument();
  });

  it("shows a Clear override action when the artifact is already blocked", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true });
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/entitlements")) {
          return Promise.resolve(
            new Response(
              JSON.stringify({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true }),
              { status: 200, headers: { "content-type": "application/json" } },
            ),
          );
        }
        return Promise.resolve(
          new Response(
            JSON.stringify({ ...artifactBody, governance: { decision: "block", reasons: ["known malicious"] } }),
            { status: 200, headers: { "content-type": "application/json" } },
          ),
        );
      }),
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Clear override")).toBeInTheDocument();
    });
    expect(screen.getByText(/known malicious/)).toBeInTheDocument();
  });
});
