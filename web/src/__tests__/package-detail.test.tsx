import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import {
  PackageDetail,
  distinctVersions,
  rowsForVersion,
  platformLabel,
  versionLabel,
  displayPath,
} from "@/screens/package-detail";
import { renderWithProviders } from "@/test/render";
import type { ArtifactSummary } from "@/lib/types";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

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

const versionsBody = {
  data: [
    {
      ecosystem: "npm",
      name: "left-pad",
      version: "1.3.0",
      path: "",
      size_bytes: 1024,
      cached_at: "2026-09-01T00:00:00Z",
      last_accessed_at: "2026-09-02T00:00:00Z",
      download_count: 3,
    },
  ],
  meta: { has_more: false },
};

function stubFetch(
  entitlements: Record<string, unknown>,
  overrides?: { artifact?: unknown; download?: unknown },
) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      const body = url.includes("/entitlements")
        ? entitlements
        : url.includes("/artifacts/versions")
          ? versionsBody
          : url.includes("/artifacts/download")
            ? (overrides?.download ?? { status: "ok", url: "https://tenant-bucket.test/get/x", expires_at: "2026-09-03T12:00:00Z" })
            : url.includes("/artifacts/lookup")
              ? (overrides?.artifact ?? artifactBody)
              : artifactBody;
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
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("renders checksums and the not-yet-available CVE/attestation placeholders", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });
    expect(screen.getAllByText(/Not yet available\./).length).toBe(2);
  });

  it("Download opens the presigned url returned by the download endpoint", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false });
    const openSpy = vi.fn();
    vi.stubGlobal("open", openSpy);

    renderWithProviders(<PackageDetail params={params} />);
    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: /download/i }));

    await waitFor(() => {
      expect(openSpy).toHaveBeenCalledWith(
        "https://tenant-bucket.test/get/x",
        "_blank",
        "noopener,noreferrer",
      );
    });
  });

  it("Download shows the reason as a toast when a presigned url isn't available", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false },
      { download: { status: "not_available", reason: "no S3-compatible bucket configured" } },
    );
    const openSpy = vi.fn();
    vi.stubGlobal("open", openSpy);

    renderWithProviders(<PackageDetail params={params} />);
    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: /download/i }));

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith("no S3-compatible bucket configured");
    });
    expect(openSpy).not.toHaveBeenCalled();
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
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true },
      { artifact: { ...artifactBody, governance: { decision: "block", reasons: ["known malicious"] } } },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Clear override")).toBeInTheDocument();
    });
    expect(screen.getByText(/known malicious/)).toBeInTheDocument();
  });

  it("defaults the version selector to the most-recently-cached version when the URL names none, and reports the change", async () => {
    const twoVersions = {
      data: [
        { ...versionsBody.data[0], version: "1.4.0", cached_at: "2026-09-02T00:00:00Z" },
        { ...versionsBody.data[0], version: "1.3.0", cached_at: "2026-09-01T00:00:00Z" },
      ],
      meta: { has_more: false },
    };
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        const body = url.includes("/entitlements")
          ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
          : url.includes("/artifacts/versions")
            ? twoVersions
            : { ...artifactBody, version: new URL(url, "http://localhost").searchParams.get("version") };
        return Promise.resolve(
          new Response(JSON.stringify(body), {
            status: 200,
            headers: { "content-type": "application/json" },
          }),
        );
      }),
    );
    const onVersionChange = vi.fn();

    renderWithProviders(
      <PackageDetail
        params={{ ecosystem: "npm", name: "left-pad" }}
        onVersionChange={onVersionChange}
      />,
    );

    await waitFor(() => {
      expect(onVersionChange).toHaveBeenCalledWith("1.4.0", "");
    });
    await waitFor(() => {
      expect(screen.getByText(/v1\.4\.0/)).toBeInTheDocument();
    });
  });

  // Regression test for a real bug: Terraform's provider adapter caches
  // one row per OS/arch under the same version, with Artifact.Path set to
  // the whole (non-empty) upstream download URL — see
  // internal/registry/registry.go's Artifact.Platform doc. The lookup
  // must carry the selected row's actual path through, not silently look
  // up path "" (which 404s the moment a real row's path isn't empty), and
  // the two rows must surface as a Version + Platform selector, not two
  // identical "3.9.0" entries.
  it("looks up the selected row's actual path when multiple rows share a version, and offers a Platform selector", async () => {
    const linuxURL = "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_linux_amd64.zip";
    const darwinURL = "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_arm64.zip";
    const twoPaths = {
      data: [
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: linuxURL, platform: "linux_amd64", cached_at: "2026-09-02T00:00:00Z" },
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: darwinURL, platform: "darwin_arm64", cached_at: "2026-09-01T00:00:00Z" },
      ],
      meta: { has_more: false },
    };
    const lookupCalls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/entitlements")) {
          return Promise.resolve(
            new Response(
              JSON.stringify({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }),
              { status: 200, headers: { "content-type": "application/json" } },
            ),
          );
        }
        if (url.includes("/artifacts/versions")) {
          return Promise.resolve(
            new Response(JSON.stringify(twoPaths), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }
        // /artifacts/lookup
        lookupCalls.push(url);
        const path = new URL(url, "http://localhost").searchParams.get("path");
        if (path !== linuxURL) {
          return Promise.resolve(
            new Response(JSON.stringify({ error: { code: "not_found", message: "artifact not found" } }), {
              status: 404,
              headers: { "content-type": "application/json" },
            }),
          );
        }
        return Promise.resolve(
          new Response(
            JSON.stringify({ ...artifactBody, ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path }),
            { status: 200, headers: { "content-type": "application/json" } },
          ),
        );
      }),
    );

    renderWithProviders(
      <PackageDetail params={{ ecosystem: "terraform", name: "providers/hashicorp/random" }} />,
    );

    // Defaults to the most-recently-cached row (linux) — its path must be
    // the one sent to /artifacts/lookup, not "".
    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });
    expect(lookupCalls.some((u) => u.includes(encodeURIComponent(linuxURL)))).toBe(true);

    // Both rows share version 3.9.0 — the Version selector shows one
    // entry hinting at the platform count, and the currently-selected
    // platform (linux, most recently cached) is visible without opening
    // either dropdown.
    expect(screen.getByText("3.9.0 (2 platforms)")).toBeInTheDocument();
    expect(screen.getByText("linux_amd64")).toBeInTheDocument();
  });

  // Unit tests for the selection logic itself — deliberately not driven
  // through a rendered, opened <Select>: Radix's real open/close needs
  // more jsdom shims (ResizeObserver, scrollIntoView, layout
  // measurement) than a slow, flaky DOM interaction is worth here.
  describe("selection logic", () => {
    const base: ArtifactSummary = versionsBody.data[0]!;
    const linux: ArtifactSummary = { ...base, version: "3.9.0", path: "https://x/linux.zip", platform: "linux_amd64" };
    const darwin: ArtifactSummary = { ...base, version: "3.9.0", path: "https://x/darwin.zip", platform: "darwin_arm64" };
    const older: ArtifactSummary = { ...base, version: "3.8.0", path: "https://x/older.zip", platform: "" };
    const rows: ArtifactSummary[] = [linux, darwin, older];

    it("distinctVersions keeps one row per version, first occurrence wins", () => {
      expect(distinctVersions(rows)).toEqual([linux, older]);
    });

    it("rowsForVersion returns every row sharing a version, in order", () => {
      expect(rowsForVersion(rows, "3.9.0")).toEqual([linux, darwin]);
      expect(rowsForVersion(rows, "3.8.0")).toEqual([older]);
      expect(rowsForVersion(rows, "9.9.9")).toEqual([]);
    });

    it("platformLabel prefers the real platform value over a guessed filename", () => {
      expect(platformLabel(linux)).toBe("linux_amd64");
      expect(platformLabel(darwin)).toBe("darwin_arm64");
    });

    it("platformLabel falls back to the path's filename when platform is unset (rows cached before this fix)", () => {
      expect(platformLabel(older)).toBe("older.zip");
    });

    it("platformLabel falls back to the raw path when it has no filename-like segment", () => {
      expect(platformLabel({ ...older, platform: "", path: "" })).toBe("(unspecified)");
    });
  });

  describe("displayPath", () => {
    it("strips a leading http(s):// scheme from a raw upstream URL (Terraform's Path)", () => {
      expect(displayPath("https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_amd64.zip")).toBe(
        "releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_amd64.zip",
      );
      expect(displayPath("http://example.com/x.zip")).toBe("example.com/x.zip");
    });

    it("leaves a schemeless path untouched (every other ecosystem's Path — a filename, a digest)", () => {
      expect(displayPath("left-pad-1.3.0.tgz")).toBe("left-pad-1.3.0.tgz");
      expect(displayPath("manifests/sha256:aaaa")).toBe("manifests/sha256:aaaa");
    });
  });

  // Regression tests for a real bug: npm/PyPI/docker/helm never set
  // Version at all (registry.Artifact.Version's doc) — grouping/gating
  // on it collapsed every one of a package's rows into one blank entry
  // and left the detail fetch permanently disabled, so a container
  // image's page could never load real data. Docker specifically:
  // confirmed live against a real `docker pull` cached through
  // dev-up's minio-backed stack.
  describe("versionless ecosystems (npm/PyPI/docker/helm)", () => {
    const manifest: ArtifactSummary = {
      ecosystem: "docker",
      name: "library/nginx",
      version: "",
      path: "manifests/sha256:aaaa",
      size_bytes: 2048,
      cached_at: "2026-09-02T00:00:00Z",
      last_accessed_at: "2026-09-02T00:00:00Z",
      download_count: 1,
    };
    const blob: ArtifactSummary = {
      ...manifest,
      path: "blobs/sha256:bbbb",
      size_bytes: 24 * 1024 * 1024,
      cached_at: "2026-09-01T00:00:00Z",
    };

    it("distinctVersions keeps every row instead of collapsing them into one blank entry", () => {
      expect(distinctVersions([manifest, blob])).toEqual([manifest, blob]);
    });

    it("rowsForVersion finds a row by its path-derived group, not a shared blank version", () => {
      expect(rowsForVersion([manifest, blob], manifest.path)).toEqual([manifest]);
      expect(rowsForVersion([manifest, blob], blob.path)).toEqual([blob]);
    });

    it("versionLabel falls back to a path-derived label instead of a blank string", () => {
      expect(versionLabel(manifest)).toBe("sha256:aaaa");
      expect(versionLabel(blob)).toBe("sha256:bbbb");
    });

    it("loads and renders a docker artifact linked by path alone, with no version in the URL", async () => {
      const dockerParams = { ecosystem: "docker", name: "library/nginx", path: "manifests/sha256:aaaa" };
      const dockerArtifact = {
        ...artifactBody,
        ecosystem: "docker",
        name: "library/nginx",
        version: "",
        path: "manifests/sha256:aaaa",
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [manifest, blob], meta: { has_more: false } }
              : dockerArtifact;
          return Promise.resolve(
            new Response(JSON.stringify(body), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }),
      );

      renderWithProviders(<PackageDetail params={dockerParams} />);

      // The bug this fixes: useArtifact stayed disabled forever (gated
      // on a version that's never set for docker), so this would have
      // sat on "This artifact isn't in the cache" indefinitely instead.
      await waitFor(() => {
        expect(screen.getByText("manifestsha256")).toBeInTheDocument();
      });
      expect(screen.queryByText(/isn't in the cache/)).not.toBeInTheDocument();
      // Path is shown — the only thing identifying which manifest/blob
      // this is, since there's no version to show instead.
      expect(screen.getByText("manifests/sha256:aaaa")).toBeInTheDocument();
      // Subtitle omits the empty "v" a real version would otherwise
      // leave dangling — "docker" appears twice (subtitle + badge), never "docker · v".
      expect(screen.queryByText(/docker · v/)).not.toBeInTheDocument();
      expect(screen.getAllByText("docker").length).toBeGreaterThan(0);
    });
  });
});
