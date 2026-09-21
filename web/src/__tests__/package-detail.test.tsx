import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent, render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import {
  PackageDetail,
  distinctVersions,
  rowsForVersion,
  platformLabel,
  versionLabel,
  displayPath,
  lastPathSegment,
  mavenClassifier,
  goFileRole,
  parsePyPIFilename,
} from "@/screens/package-detail";
import { renderWithProviders, mockMe } from "@/test/render";
import { AuthProvider } from "@/lib/auth";
import type { ArtifactSummary } from "@/lib/types";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

// ActionsMenu is Radix DropdownMenu-backed — opening it for real needs a
// pointerdown-driven trigger click, which jsdom has no PointerEvent to
// make real, and driving it open any other way (keyboard, a forced
// initial-open state) hits Radix's Popper positioning, which jsdom's lack
// of ResizeObserver turns into a many-second stall per test — the same
// "not worth it" tradeoff this file already made for <Select> below (see
// the "selection logic" describe block). Stubbed here as plain
// always-visible buttons so this file can keep testing what it's
// actually about: PackageDetail's own handleDownload/focusGovernance
// logic. ActionsMenu's own item→callback wiring is simple enough
// (onSelect={onDownload}, literally) to be covered by manual/visual
// verification instead, same posture as Select's real open/close.
vi.mock("@/components/actions-menu", () => ({
  ActionsMenu: ({
    onDownload,
    downloadPending,
    downloadDisabled,
    downloadTitle,
    onIsolate,
    onDenylist,
  }: {
    onDownload: () => void;
    downloadPending?: boolean;
    downloadDisabled?: boolean;
    downloadTitle?: string;
    onIsolate: () => void;
    onDenylist: () => void;
  }) => (
    <div>
      <button type="button" onClick={onDownload} disabled={downloadDisabled} title={downloadTitle}>
        {downloadPending ? "Preparing…" : "Download"}
      </button>
      <button type="button" onClick={onIsolate}>
        Isolate…
      </button>
      <button type="button" onClick={onDenylist}>
        Denylist…
      </button>
    </div>
  ),
}));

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
  attestations: { kind: "not_available", status: "not_available", reason: "no attestation backend configured" },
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
  overrides?: { artifact?: unknown; download?: unknown; advisoryVerdicts?: unknown[] },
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
              : url.includes("/security/advisory-quarantine")
                ? { data: overrides?.advisoryVerdicts ?? [] }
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
    // advisory_quarantine: true keeps the new auto-quarantine panel
    // (below Governance/Reputation on any npm artifact) unlocked, so the
    // one "Enterprise feature." match below is unambiguously Governance's
    // own lock state.
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: false,
      advisory_quarantine: true,
    });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText(/Enterprise feature\./)).toBeInTheDocument();
    });
    expect(screen.queryByText("Denylist")).not.toBeInTheDocument();
  });

  it("shows Denylist/Isolate actions when licensed and the artifact is currently allowed", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Denylist")).toBeInTheDocument();
    });
    expect(screen.getByText("Isolate")).toBeInTheDocument();
  });

  // The Actions menu's Isolate…/Denylist… items don't act instantly (a
  // reason is required) — they scroll to and focus the Governance card's
  // own reason field, the same field its own Denylist/Isolate buttons
  // use. See ActionsMenu.dc.html's key.
  it("Isolate…/Denylist… focus the governance reason field instead of acting instantly", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true });
    const scrollIntoViewSpy = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoViewSpy;

    renderWithProviders(<PackageDetail params={params} />);
    await waitFor(() => {
      expect(screen.getByText("Denylist")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: /isolate…/i }));

    expect(scrollIntoViewSpy).toHaveBeenCalled();
    expect(screen.getByLabelText("Reason")).toHaveFocus();
  });

  it("shows a Clear override action when the artifact is already blocked", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true },
      { artifact: { ...artifactBody, governance: { decision: "block", reasons: ["known malicious"], source: "manual" } } },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Clear override")).toBeInTheDocument();
    });
    expect(screen.getByText(/known malicious/)).toBeInTheDocument();
    // Block is already the permanent decision — no Escalate action for it.
    expect(screen.queryByText("Escalate to denylist")).not.toBeInTheDocument();
  });

  it("shows an Escalate to denylist action, alongside Clear override, when the artifact is quarantined", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true },
      { artifact: { ...artifactBody, governance: { decision: "quarantine", reasons: ["flagged for review"], source: "manual" } } },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Escalate to denylist")).toBeInTheDocument();
    });
    expect(screen.getByText("Clear override")).toBeInTheDocument();
  });

  it("Escalate to denylist re-sets the override to block, carrying the existing reason forward", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true },
      { artifact: { ...artifactBody, governance: { decision: "quarantine", reasons: ["flagged for review"], source: "manual" } } },
    );

    renderWithProviders(<PackageDetail params={params} />);
    await waitFor(() => {
      expect(screen.getByText("Escalate to denylist")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText("Escalate to denylist"));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Artifact escalated to denylist");
    });
    const postCall = (fetch as ReturnType<typeof vi.fn>).mock.calls.find(
      (call) => (call[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(postCall).toBeTruthy();
    expect(JSON.parse(postCall![1].body as string)).toMatchObject({
      decision: "block",
      reason: "flagged for review",
    });
  });

  // See the reputation verdict plan: reputation
  // is absent (not merely empty) on the API response for a caller without
  // governance:read — artifactBody's default shape (no `reputation` key
  // at all) is exactly that case, so no separate permission mock is
  // needed on the frontend to exercise it.
  it("renders no Reputation panel when the field is absent from the response", async () => {
    stubFetch({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false, typosquat_detection: false });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });
    expect(screen.queryByText("Reputation")).not.toBeInTheDocument();
  });

  it("locks the reputation panel when typosquat_detection isn't entitled", async () => {
    stubFetch(
      {
        max_tenants: 0,
        max_upstreams: 0,
        sso: false,
        advanced_rbac: false,
        artifact_governance: true,
        typosquat_detection: false,
        advisory_quarantine: true,
      },
      { artifact: { ...artifactBody, reputation: { status: "evaluated", decision: "allow", source: "automated_detector" } } },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Reputation")).toBeInTheDocument();
    });
    // artifact_governance/advisory_quarantine: true above keep the
    // Governance and auto-quarantine panels unlocked, so this single
    // match is unambiguously the Reputation panel's own lock state.
    expect(screen.getByText(/Enterprise feature\./)).toBeInTheDocument();
  });

  it("shows the evaluated decision and its (already-redacted) reasons when licensed", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false, typosquat_detection: true },
      {
        artifact: {
          ...artifactBody,
          reputation: {
            status: "evaluated",
            decision: "quarantine",
            reasons: ["name closely resembles a well-known package; flagged for review (automated similarity check)"],
            source: "automated_detector",
          },
        },
      },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("quarantine")).toBeInTheDocument();
    });
    expect(screen.getByText(/not a confirmed verdict/)).toBeInTheDocument();
    expect(screen.getByText(/flagged for review/)).toBeInTheDocument();
  });

  it("shows the not_available reason, with no decision badge, when licensed but the org isn't evaluated", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false, typosquat_detection: true },
      {
        artifact: {
          ...artifactBody,
          reputation: { status: "not_available", reason: "typosquat detection not licensed for this organization" },
        },
      },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("typosquat detection not licensed for this organization")).toBeInTheDocument();
    });
    expect(screen.queryByText("Automated flag — not a confirmed verdict")).not.toBeInTheDocument();
  });

  it("renders a real advisory list on the Vulnerabilities card when npm's status is checked", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false },
      {
        artifact: {
          ...artifactBody,
          vulnerabilities: {
            status: "checked",
            checked_at: "2026-09-05T00:00:00Z",
            advisories: [
              { id: "1234", title: "Prototype pollution", severity: "high", url: "https://example.test/1234" },
            ],
          },
        },
      },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Prototype pollution")).toBeInTheDocument();
    });
    expect(screen.getByText("high")).toBeInTheDocument();
    expect(screen.getByText("Details").closest("a")).toHaveAttribute("href", "https://example.test/1234");
  });

  it("shows a clean empty state on the Vulnerabilities card when checked with zero advisories", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false },
      {
        artifact: {
          ...artifactBody,
          vulnerabilities: { status: "checked", checked_at: "2026-09-05T00:00:00Z" },
        },
      },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText(/No known advisories/)).toBeInTheDocument();
    });
  });

  it("hides Clear override and explains there's nothing to clear when the decision came from the automated checker", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true },
      { artifact: { ...artifactBody, governance: { decision: "quarantine", reasons: ["advisory match"], source: "automated" } } },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Escalate to denylist")).toBeInTheDocument();
    });
    expect(screen.queryByText("Clear override")).not.toBeInTheDocument();
    expect(screen.getByText(/No manual override to clear/)).toBeInTheDocument();
  });

  it("shows the auto-quarantine panel's matched advisories, cross-linked to the Vulnerabilities card", async () => {
    stubFetch(
      { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true, advisory_quarantine: true },
      {
        artifact: {
          ...artifactBody,
          vulnerabilities: {
            status: "checked",
            checked_at: "2026-09-05T00:00:00Z",
            advisories: [
              { id: "1234", title: "Prototype pollution", severity: "high", url: "https://example.test/1234" },
            ],
          },
          governance: { decision: "quarantine", reasons: ["advisory match"], source: "automated" },
        },
        advisoryVerdicts: [
          {
            ecosystem: "npm",
            name: "left-pad",
            version: "1.3.0",
            decision: "quarantine",
            matched_advisory_ids: ["1234"],
            evaluated_at: "2026-09-05T00:00:00Z",
          },
        ],
      },
    );

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Advisory quarantine")).toBeInTheDocument();
    });
    const link = screen.getByText("#1234");
    expect(link.closest("a")).toHaveAttribute("href", "#advisory-1234");
  });

  it("locks the auto-quarantine panel when advisory_quarantine isn't entitled", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
      advisory_quarantine: false,
    });

    renderWithProviders(<PackageDetail params={params} />);

    await waitFor(() => {
      expect(screen.getByText("Advisory quarantine")).toBeInTheDocument();
    });
    expect(screen.getByText(/Enterprise feature\./)).toBeInTheDocument();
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

  // Regression test: a Terraform provider archive kurra has actually
  // verified (internal/registry/terraform's Adapter.Fetch,
  // terraform_provider_attestations) must show as verified in both the
  // per-platform table and the Signature verification card below it —
  // not the fixed "not verified"/not-available placeholders those two
  // spots used to render unconditionally.
  it("shows a Terraform provider archive as verified once kurra has recorded a signature check", async () => {
    const url = "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_linux_amd64.zip";
    const verifiedRow = {
      data: [
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: url, platform: "linux_amd64" },
      ],
      meta: { has_more: false },
    };
    const verifiedArtifact = {
      ...artifactBody,
      ecosystem: "terraform",
      name: "providers/hashicorp/random",
      version: "3.9.0",
      path: url,
      platform: "linux_amd64",
      attestations: {
        kind: "terraform_gpg_signature",
        status: "verified",
        reason: "SHA256SUMS + GPG signature verified against key C874011F0AB405110D0210553436 5D9472D7468F",
        verified_at: "2026-09-03T12:00:00Z",
        signing_key: {
          key_id: "34365D9472D7468F",
          fingerprint: "C874011F0AB405110D02105534365D9472D7468F",
          name: "HashiCorp Security",
          email: "security@hashicorp.com",
          created_at: "2021-04-06T00:00:00Z",
          expires_at: "2026-04-06T00:00:00Z",
        },
      },
    };
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const u = String(input);
        const body = u.includes("/entitlements")
          ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
          : u.includes("/artifacts/versions")
            ? verifiedRow
            : verifiedArtifact;
        return Promise.resolve(
          new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } }),
        );
      }),
    );

    renderWithProviders(
      <PackageDetail params={{ ecosystem: "terraform", name: "providers/hashicorp/random" }} />,
    );

    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });

    // The Platforms table's per-row column and the Signature verification
    // card both read the same attestations field, so both show "Verified".
    // The "Verified" column header is always present regardless of
    // data; the two badges (one per-row, one in the Signature
    // verification card) are what actually prove the fix.
    expect(screen.getAllByText("Verified", { selector: "span" }).length).toBe(2);
    expect(screen.getByText(/SHA256SUMS \+ GPG signature verified/)).toBeInTheDocument();
    // The Signature verification card shows real verified data, not a
    // not-available banner — the fixture's own Vulnerabilities status
    // (not_available, unrelated to this fix) still renders its own
    // banner in the sibling card, so this can't assert the text is
    // absent from the page altogether.
    expect(screen.getByText("no scanner configured")).toBeInTheDocument();

    // The signing key's public identity shows alongside the verification
    // status — see SigningKeyPanel.
    expect(screen.getByText("HashiCorp Security")).toBeInTheDocument();
    expect(screen.getByText("security@hashicorp.com")).toBeInTheDocument();
    expect(screen.getByText("34365D9472D7468F")).toBeInTheDocument();
  });

  // Regression test: a cached SHASUMS/signature file
  // (terraformProviderVerificationFileHandler) shares its version group
  // with the real platform archives but carries no Platform — it must
  // show up in the Signature verification card, not get mistaken for an
  // extra "platform" in the Platforms table or the version dropdown's
  // "(N platforms)" count.
  it("shows cached Terraform SHASUMS/signature files in the Signature verification card, not the Platforms table", async () => {
    const zipURL = "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_linux_amd64.zip";
    const shasumsURL = "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_SHA256SUMS";
    const sigURL = `${shasumsURL}.sig`;

    const versionsResponse = {
      data: [
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: zipURL, platform: "linux_amd64" },
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: shasumsURL, platform: "" },
        { ...versionsBody.data[0], ecosystem: "terraform", name: "providers/hashicorp/random", version: "3.9.0", path: sigURL, platform: "" },
      ],
      meta: { has_more: false },
    };

    function detailFor(path: string) {
      return {
        ...artifactBody,
        ecosystem: "terraform",
        name: "providers/hashicorp/random",
        version: "3.9.0",
        path,
        platform: path === zipURL ? "linux_amd64" : "",
        checksums: {
          sha256: path === zipURL ? "zip-sha256" : path === shasumsURL ? "shasums-sha256" : "sig-sha256",
          sha1: "sha1hex",
          sri: "sha512-sri",
        },
      };
    }

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const u = String(input);
        let body: unknown;
        if (u.includes("/entitlements")) {
          body = { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false };
        } else if (u.includes("/artifacts/versions")) {
          body = versionsResponse;
        } else {
          const path = new URL(u, "http://localhost").searchParams.get("path") ?? "";
          body = detailFor(path);
        }
        return Promise.resolve(
          new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } }),
        );
      }),
    );

    renderWithProviders(
      <PackageDetail params={{ ecosystem: "terraform", name: "providers/hashicorp/random" }} />,
    );

    await waitFor(() => {
      expect(screen.getByText("zip-sha256")).toBeInTheDocument();
    });

    // Only the real platform archive counts — the version dropdown never
    // shows "(2 platforms)"/"(3 platforms)" from the two extra rows.
    expect(screen.queryByText(/\(\d+ platforms\)/)).not.toBeInTheDocument();
    expect(screen.getByText("linux_amd64")).toBeInTheDocument();

    // The SHASUMS/signature files show up in the Signature verification
    // card instead, each with its own filename and a Download action.
    expect(screen.getByText("terraform-provider-random_3.9.0_SHA256SUMS")).toBeInTheDocument();
    expect(screen.getByText("terraform-provider-random_3.9.0_SHA256SUMS.sig")).toBeInTheDocument();
    // One "Download" per verification file, plus the (mocked) Actions
    // menu's own Download button for the currently-selected zip row.
    expect(screen.getAllByRole("button", { name: "Download" }).length).toBe(3);
  });

  // Regression test: a self-published npm package with a real, verified
  // SLSA/in-toto build-provenance statement (enterprise/npmpublish's
  // native `npm publish --provenance` hook, see
  // the SLSA attestation design) must show as verified in the
  // TrustLedger's Build provenance row — not the not_available
  // placeholder GenericSection's own Signature verification card renders
  // for every other GenericSection-shaped ecosystem (that card is about
  // a *proxied* artifact's authenticity, a different check — see
  // provenance-panel.tsx's doc for why this is a separate row, not that
  // card, for npm-published specifically).
  it("shows a self-published npm package's verified SLSA provenance in the TrustLedger", async () => {
    const npmPublishedVersions = {
      data: [
        { ...versionsBody.data[0], ecosystem: "npm-published", name: "@acme/widget", version: "1.0.0", path: "widget-1.0.0.tgz" },
      ],
      meta: { has_more: false },
    };
    const npmPublishedArtifact = {
      ...artifactBody,
      ecosystem: "npm-published",
      name: "@acme/widget",
      version: "1.0.0",
      path: "widget-1.0.0.tgz",
      attestations: {
        kind: "slsa_provenance",
        status: "verified",
        reason: "",
        verified_at: "2026-09-10T08:00:00Z",
        slsa: {
          predicate_type: "https://slsa.dev/provenance/v1",
          builder_id: "https://token.actions.githubusercontent.com",
          source_repository: "https://github.com/acme/widget",
          source_ref: "refs/heads/main",
          workflow_ref: "https://github.com/acme/widget/.github/workflows/release.yml@refs/heads/main",
          trust_root: "sigstore_public_good",
        },
      },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const u = String(input);
        const body = u.includes("/entitlements")
          ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true, slsa_provenance: true }
          : u.includes("/artifacts/versions")
            ? npmPublishedVersions
            : npmPublishedArtifact;
        return Promise.resolve(
          new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } }),
        );
      }),
    );

    renderWithProviders(
      <PackageDetail params={{ ecosystem: "npm-published", name: "@acme/widget" }} />,
    );

    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });

    expect(screen.getByText("Build provenance")).toBeInTheDocument();
    expect(screen.getByText(/Sigstore-verified build from https:\/\/github\.com\/acme\/widget/)).toBeInTheDocument();
    expect(screen.getByText("verified")).toBeInTheDocument();
    expect(screen.getByText(/token\.actions\.githubusercontent\.com/)).toBeInTheDocument();
    expect(screen.queryByText(/Enterprise feature\./)).not.toBeInTheDocument();
  });

  it("locks the Build provenance row when slsa_provenance isn't entitled", async () => {
    const npmPublishedVersions = {
      data: [
        { ...versionsBody.data[0], ecosystem: "npm-published", name: "@acme/widget", version: "1.0.0", path: "widget-1.0.0.tgz" },
      ],
      meta: { has_more: false },
    };
    const npmPublishedArtifact = {
      ...artifactBody,
      ecosystem: "npm-published",
      name: "@acme/widget",
      version: "1.0.0",
      path: "widget-1.0.0.tgz",
      attestations: { kind: "not_available", status: "not_available", reason: "no attestation backend configured" },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const u = String(input);
        const body = u.includes("/entitlements")
          ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: true, slsa_provenance: false }
          : u.includes("/artifacts/versions")
            ? npmPublishedVersions
            : npmPublishedArtifact;
        return Promise.resolve(
          new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } }),
        );
      }),
    );

    renderWithProviders(
      <PackageDetail params={{ ecosystem: "npm-published", name: "@acme/widget" }} />,
    );

    await waitFor(() => {
      expect(screen.getByText("Build provenance")).toBeInTheDocument();
    });
    expect(screen.getByText(/Enterprise feature\./)).toBeInTheDocument();
  });

  // Regression test for a real bug: PackageBrowser renders one
  // <PackageDetail> instance and just changes its `params` prop as the
  // user clicks different rows in the left list — `selected` is
  // internal state (see index.tsx's own `useState`/effect), so without
  // something forcing a remount, picking a new package reused the old
  // package's leftover version/path, sent useArtifact a version/path
  // that doesn't exist for the new package, and got stuck on "Not yet
  // available" until the dropdown was touched by hand. The fix is
  // package-browser.tsx keying <PackageDetail> by ecosystem+name — this
  // test drives that same pattern directly (a wrapper that re-keys on
  // ecosystem+name, exactly like PackageBrowser does) to prove a
  // same-instance-reused regression can't creep back in unnoticed.
  it("resets to the new package's own default version when PackageBrowser's key forces a remount for a different package", async () => {
    const otherVersions = {
      data: [
        { ecosystem: "npm", name: "is-array", version: "1.0.0", path: "", size_bytes: 512, cached_at: "2026-09-01T00:00:00Z", last_accessed_at: "2026-09-02T00:00:00Z", download_count: 1 },
      ],
      meta: { has_more: false },
    };
    const otherArtifact = {
      ...artifactBody,
      ecosystem: "npm",
      name: "is-array",
      version: "1.0.0",
      checksums: { sha256: "otherpackagesha256", sha1: "othersha1", sri: "sha512-othersri" },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const u = String(input);
        const forOther = u.includes("name=is-array");
        if (u.includes("/entitlements")) {
          return respond({ max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false });
        }
        if (u.includes("/artifacts/versions")) {
          return respond(forOther ? otherVersions : versionsBody);
        }
        if (u.includes("/artifacts/lookup")) {
          // A real backend 404s a lookup for a version/path that was
          // never cached under this name — is-array's only real
          // version is 1.0.0, so a lookup carrying left-pad's stale
          // 1.3.0 (what a same-instance-reused PackageDetail would send
          // without the key fix) must fail the same way, not silently
          // return is-array's data regardless of which version was
          // actually asked for.
          const expectedVersion = forOther ? "1.0.0" : "1.3.0";
          if (!u.includes(`version=${expectedVersion}`)) {
            return respond({ error: { code: "not_found", message: "not cached" } }, 404);
          }
          return respond(forOther ? otherArtifact : artifactBody);
        }
        return respond({ data: [] });
      }),
    );
    function respond(body: unknown, status = 200) {
      return Promise.resolve(
        new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } }),
      );
    }

    // Mirrors package-browser.tsx: same params shape (no version/path —
    // a fresh row click always clears both), keyed by ecosystem+name.
    // Built with an explicit rerender (not renderWithProviders' own
    // return) so the SAME QueryClientProvider/AuthProvider wrap both
    // renders — swapping them out on rerender would just unmount
    // everything and defeat the point of this test.
    function Row({ params: p }: { params: { ecosystem: string; name: string } }) {
      return <PackageDetail key={`${p.ecosystem}-${p.name}`} params={p} />;
    }
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    function tree(p: { ecosystem: string; name: string }) {
      return (
        <QueryClientProvider client={queryClient}>
          <AuthProvider me={mockMe}>
            <Row params={p} />
          </AuthProvider>
        </QueryClientProvider>
      );
    }

    const { rerender } = render(tree({ ecosystem: "npm", name: "left-pad" }));
    await waitFor(() => {
      expect(screen.getByText("sha256hex")).toBeInTheDocument();
    });

    rerender(tree({ ecosystem: "npm", name: "is-array" }));

    await waitFor(() => {
      expect(screen.getByText("otherpackagesha256")).toBeInTheDocument();
    });
    expect(screen.queryByText(/isn't in the cache/)).not.toBeInTheDocument();
    expect(screen.queryByText("sha256hex")).not.toBeInTheDocument();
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

  describe("lastPathSegment", () => {
    it("returns the filename off the end of a path", () => {
      expect(lastPathSegment("abc123/terraform-provider-random_3.9.0_linux_amd64.zip")).toBe(
        "terraform-provider-random_3.9.0_linux_amd64.zip",
      );
    });

    it("falls back to the raw path when there's no separator", () => {
      expect(lastPathSegment("info")).toBe("info");
      expect(lastPathSegment("")).toBe("");
    });
  });

  describe("mavenClassifier", () => {
    it("labels the sources/javadoc/pom siblings, and the plain jar as none", () => {
      expect(mavenClassifier("x/gson-2.10.1.jar")).toBe("none");
      expect(mavenClassifier("x/gson-2.10.1-sources.jar")).toBe("sources");
      expect(mavenClassifier("x/gson-2.10.1-javadoc.jar")).toBe("javadoc");
      expect(mavenClassifier("x/gson-2.10.1.pom")).toBe("pom");
    });
  });

  describe("goFileRole", () => {
    it("labels the module proxy protocol's fixed info/mod/zip triple", () => {
      expect(goFileRole("info")).toBe("Version metadata (JSON)");
      expect(goFileRole("mod")).toBe("go.mod contents");
      expect(goFileRole("zip")).toBe("Module source archive");
    });
  });

  // Regression coverage for the real PyPI grouping bug this reconstructs
  // around — internal/api/pypi.go never sets Version, so every cached
  // file is otherwise its own "version" (see the "Grouping gap" card).
  describe("parsePyPIFilename", () => {
    it("parses an sdist filename's version", () => {
      expect(parsePyPIFilename("numpy", "numpy-1.26.4.tar.gz")).toEqual({
        version: "1.26.4",
        type: "sdist",
        tag: "",
      });
    });

    it("parses a wheel filename's version and python/abi/platform tag", () => {
      expect(parsePyPIFilename("numpy", "numpy-1.26.4-cp311-cp311-manylinux_2_17_x86_64.whl")).toEqual({
        version: "1.26.4",
        type: "wheel",
        tag: "cp311-cp311-manylinux_2_17_x86_64",
      });
    });

    it("handles a package name containing dashes", () => {
      expect(parsePyPIFilename("google-cloud-storage", "google_cloud_storage-2.14.0.tar.gz")).toEqual({
        version: "2.14.0",
        type: "sdist",
        tag: "",
      });
    });

    it("falls back to an empty version for a filename that doesn't start with the package name", () => {
      expect(parsePyPIFilename("numpy", "something-else-1.0.0.tar.gz")).toEqual({
        version: "",
        type: "sdist",
        tag: "",
      });
    });
  });

  // Regression tests for a real bug: npm/PyPI/docker/helm never set
  // Version at all (registry.Artifact.Version's doc) — grouping/gating
  // on it collapsed every one of a package's rows into one blank entry
  // and left the detail fetch permanently disabled, so a container
  // image's page could never load real data. Docker specifically:
  // confirmed live against a real `docker pull` cached through
  // dev-up's rustfs-backed stack.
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
      // The manifest digest is shown — the only thing identifying which
      // manifest/blob this is, since there's no version to show instead.
      // (Also shown, separately, as the Version selector's current value.)
      expect(screen.getByText("sha256:aaaa", { selector: "dd" })).toBeInTheDocument();
      // Subtitle omits the empty "v" a real version would otherwise
      // leave dangling — "docker" appears twice (subtitle + badge), never "docker · v".
      expect(screen.queryByText(/docker · v/)).not.toBeInTheDocument();
      expect(screen.getAllByText("docker").length).toBeGreaterThan(0);
      // OCI ecosystems (docker/helm) only show sha256 in the Metadata
      // card — sha1/sri aren't part of how anyone verifies a container
      // image, unlike npm/PyPI's tarballs. See PackageDetailOCI.dc.html.
      expect(screen.queryByText("sha1hex")).not.toBeInTheDocument();
      expect(screen.queryByText("sha512-sri")).not.toBeInTheDocument();
    });

    // Regression test for a real bug: "Compressed size" showed the cached
    // manifest JSON document's own (tiny) byte count instead of the
    // image's actual size — see docs/... nope, see the fix commit. The
    // manifest row's size_bytes (2048, standing in for "a few KB") must
    // never appear; the real total is config.size + every layer's size,
    // sourced from GET .../oci-images/manifest, not .../artifacts/lookup.
    it("shows the image's real compressed size (config + layers), not the cached manifest document's own tiny size_bytes", async () => {
      const dockerParams = { ecosystem: "docker", name: "library/golang", path: "manifests/sha256:aaaa" };
      const dockerArtifact = {
        ...artifactBody,
        ecosystem: "docker",
        name: "library/golang",
        version: "",
        path: "manifests/sha256:aaaa",
        size_bytes: 2048,
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      const manifestEntries = {
        data: [
          { role: "config", position: 0, digest: "sha256:config", media_type: "application/vnd.oci.image.config.v1+json", size_bytes: 1572800 },
          { role: "layer", position: 0, digest: "sha256:layer0", media_type: "application/vnd.oci.image.layer.v1.tar+gzip", size_bytes: 313000000 },
        ],
      };
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [{ ...manifest, name: "library/golang" }], meta: { has_more: false } }
              : url.includes("/oci-images/manifest")
                ? manifestEntries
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

      // 1572800 + 313000000 = 314572800 bytes = 300.0 MB.
      await waitFor(() => {
        expect(screen.getByText("300.0 MB")).toBeInTheDocument();
      });
      // The manifest document's own size_bytes (2048 → "2.0 KB") must
      // never be shown as the "Compressed size" — that was the bug.
      expect(screen.queryByText("2.0 KB")).not.toBeInTheDocument();
    });

    // Covers the Layers panel's "Created by" column — the per-layer build
    // command extracted from the image config blob's own "history" array
    // (internal/api/oci_image_history.go). The empty_layer history entry
    // (CMD, which produces no layer) must be skipped when zipping history
    // back onto the manifest's layer entries, not off-by-one the rest.
    it("shows each layer's build command from GET .../oci-images/history, skipping empty_layer entries", async () => {
      const dockerParams = { ecosystem: "docker", name: "library/golang", path: "manifests/sha256:aaaa" };
      const dockerArtifact = {
        ...artifactBody,
        ecosystem: "docker",
        name: "library/golang",
        version: "",
        path: "manifests/sha256:aaaa",
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      const manifestEntries = {
        data: [
          { role: "config", position: 0, digest: "sha256:config", media_type: "application/vnd.oci.image.config.v1+json", size_bytes: 100 },
          { role: "layer", position: 0, digest: "sha256:layer0", media_type: "application/vnd.oci.image.layer.v1.tar+gzip", size_bytes: 200 },
          { role: "layer", position: 1, digest: "sha256:layer1", media_type: "application/vnd.oci.image.layer.v1.tar+gzip", size_bytes: 300 },
        ],
      };
      const historyEntries = {
        data: [
          { position: 0, created: "2024-01-01T00:00:00Z", created_by: "/bin/sh -c #(nop) ADD file:abc in /", author: "", comment: "", empty_layer: false },
          { position: 1, created: "2024-01-01T00:00:01Z", created_by: '/bin/sh -c #(nop)  CMD ["/bin/sh"]', author: "", comment: "", empty_layer: true },
          { position: 2, created: "2024-01-01T00:00:02Z", created_by: "/bin/sh -c apt-get update", author: "", comment: "", empty_layer: false },
        ],
      };
      let requestedConfigDigest: string | null = null;
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [{ ...manifest, name: "library/golang" }], meta: { has_more: false } }
              : url.includes("/oci-images/manifest")
                ? manifestEntries
                : url.includes("/oci-images/history")
                  ? (() => {
                    requestedConfigDigest = new URL(url, "http://test").searchParams.get("config_digest");
                    return historyEntries;
                  })()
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

      await waitFor(() => {
        expect(screen.getByText("/bin/sh -c #(nop) ADD file:abc in /")).toBeInTheDocument();
      });
      // The config's own row shows no build command of its own.
      expect(requestedConfigDigest).toBe("sha256:config");
      // layer0 -> history[0] (the non-empty entry before the skipped
      // empty_layer one); layer1 -> history[2], not history[1] — the
      // off-by-one this test guards against.
      expect(screen.getByText("/bin/sh -c apt-get update")).toBeInTheDocument();
      expect(screen.queryByText(/CMD/)).not.toBeInTheDocument();
    });

    // Covers the drill-down for the common real-world case: a tag
    // resolves to a multi-arch index (redis:latest, nginx:latest, ...),
    // whose own manifestEntries are role "manifest" child descriptors —
    // no "config"/"layer" of their own, so there's nothing to show a
    // Created-by command for until a specific platform's own manifest is
    // fetched. Clicking that row should fetch and render *that* child's
    // layers/history, not the index's.
    it("clicking a multi-arch index's platform row drills into that child's own layers and Created-by", async () => {
      const dockerParams = { ecosystem: "docker", name: "library/redis", path: "manifests/sha256:index" };
      const dockerArtifact = {
        ...artifactBody,
        ecosystem: "docker",
        name: "library/redis",
        version: "",
        path: "manifests/sha256:index",
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      const indexEntries = {
        data: [
          { role: "manifest", position: 0, digest: "sha256:amd64", media_type: "application/vnd.oci.image.manifest.v1+json", size_bytes: 2287, platform: "linux/amd64" },
        ],
      };
      const childEntries = {
        data: [
          { role: "config", position: 0, digest: "sha256:childcfg", media_type: "application/vnd.oci.image.config.v1+json", size_bytes: 100 },
          { role: "layer", position: 0, digest: "sha256:childlayer0", media_type: "application/vnd.oci.image.layer.v1.tar+gzip", size_bytes: 200 },
        ],
      };
      const childHistory = {
        data: [
          { position: 0, created: "2024-01-01T00:00:00Z", created_by: "/bin/sh -c #(nop) ADD file:xyz in /", author: "", comment: "", empty_layer: false },
        ],
      };
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const digest = new URL(url, "http://test").searchParams.get("digest");
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [{ ...manifest, name: "library/redis" }], meta: { has_more: false } }
              : url.includes("/oci-images/manifest")
                ? digest === "sha256:amd64"
                  ? childEntries
                  : indexEntries
                : url.includes("/oci-images/history")
                  ? childHistory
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

      await waitFor(() => {
        expect(screen.getByText("linux/amd64")).toBeInTheDocument();
      });
      // Not shown before expanding — this is the index's own row, which
      // has no config/layers of its own to correlate history against.
      expect(screen.queryByText("/bin/sh -c #(nop) ADD file:xyz in /")).not.toBeInTheDocument();

      fireEvent.click(screen.getByText("linux/amd64"));

      await waitFor(() => {
        expect(screen.getByText("/bin/sh -c #(nop) ADD file:xyz in /")).toBeInTheDocument();
      });
      expect(screen.getByText("sha256:childlayer0")).toBeInTheDocument();
    });

    // Covers the Chart metadata card — history's helm-only counterpart
    // (internal/api/oci_helm_chart_metadata.go), sourced from GET
    // .../oci-images/chart-metadata keyed by the same config digest.
    it("shows a Helm chart's Chart.yaml-derived fields from GET .../oci-images/chart-metadata", async () => {
      const helmParams = { ecosystem: "helm", name: "grafana/loki", path: "manifests/sha256:aaaa" };
      const helmArtifact = {
        ...artifactBody,
        ecosystem: "helm",
        name: "grafana/loki",
        version: "",
        path: "manifests/sha256:aaaa",
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      const manifestEntries = {
        data: [
          { role: "config", position: 0, digest: "sha256:config", media_type: "application/vnd.cncf.helm.config.v1+json", size_bytes: 412 },
          { role: "layer", position: 0, digest: "sha256:layer0", media_type: "application/vnd.cncf.helm.chart.content.v1.tar+gzip", size_bytes: 197134 },
        ],
      };
      const chartMetadata = {
        found: true,
        data: {
          version: "18.11.701+up18.11.7",
          app_version: "3.1.0",
          description: "Loki: like Prometheus, but for logs.",
          maintainers: [{ name: "grafana-loki", email: "loki@grafana.com" }],
          dependencies: [{ name: "minio", version: "4.x.x", repository: "https://charts.min.io/" }],
        },
      };
      let requestedConfigDigest: string | null = null;
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [{ ...manifest, name: "grafana/loki" }], meta: { has_more: false } }
              : url.includes("/oci-images/manifest")
                ? manifestEntries
                : url.includes("/oci-images/chart-metadata")
                  ? (() => {
                    requestedConfigDigest = new URL(url, "http://test").searchParams.get("config_digest");
                    return chartMetadata;
                  })()
                  : helmArtifact;
          return Promise.resolve(
            new Response(JSON.stringify(body), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }),
      );

      renderWithProviders(<PackageDetail params={helmParams} />);

      await waitFor(() => {
        expect(screen.getByText("18.11.701+up18.11.7")).toBeInTheDocument();
      });
      expect(requestedConfigDigest).toBe("sha256:config");
      expect(screen.getByText("3.1.0")).toBeInTheDocument();
      expect(screen.getByText("Loki: like Prometheus, but for logs.")).toBeInTheDocument();
      expect(screen.getByText("minio 4.x.x")).toBeInTheDocument();
      expect(screen.getByText("loki@grafana.com")).toBeInTheDocument();
      // The Chart contents table (not "Layers" — helm-only heading) shows
      // media type, not a per-row Digest/Vulnerabilities column.
      expect(screen.getByText("Chart contents")).toBeInTheDocument();
      expect(screen.getByText("application/vnd.cncf.helm.chart.content.v1.tar+gzip")).toBeInTheDocument();
    });

    // Regression coverage for the real bug: a registry like ghcr.io serves
    // both container images and Helm charts under the same hostname, so a
    // tenant's upstream (and therefore this route's own params.ecosystem)
    // commonly stays "docker" even for a repo that's genuinely a chart.
    // The page must still render the Helm layout — driven by the
    // manifest's own config media type, not params.ecosystem — see
    // isHelmChart's doc.
    it("shows the Helm layout for a chart served through a 'docker'-labeled upstream", async () => {
      const dockerParams = { ecosystem: "docker", name: "grafana/loki", path: "manifests/sha256:aaaa" };
      const dockerLabeledChartArtifact = {
        ...artifactBody,
        ecosystem: "docker",
        name: "grafana/loki",
        version: "",
        path: "manifests/sha256:aaaa",
        checksums: { sha256: "manifestsha256", sha1: "sha1hex", sri: "sha512-sri" },
      };
      const manifestEntries = {
        data: [
          { role: "config", position: 0, digest: "sha256:config", media_type: "application/vnd.cncf.helm.config.v1+json", size_bytes: 412 },
          { role: "layer", position: 0, digest: "sha256:layer0", media_type: "application/vnd.cncf.helm.chart.content.v1.tar+gzip", size_bytes: 197134 },
        ],
      };
      const chartMetadata = {
        found: true,
        data: {
          version: "18.11.701+up18.11.7",
          app_version: "3.1.0",
          description: "Loki: like Prometheus, but for logs.",
          maintainers: [],
          dependencies: [],
        },
      };
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? { data: [{ ...manifest, name: "grafana/loki" }], meta: { has_more: false } }
              : url.includes("/oci-images/manifest")
                ? manifestEntries
                : url.includes("/oci-images/chart-metadata")
                  ? chartMetadata
                  : dockerLabeledChartArtifact;
          return Promise.resolve(
            new Response(JSON.stringify(body), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }),
      );

      renderWithProviders(<PackageDetail params={dockerParams} />);

      await waitFor(() => {
        expect(screen.getByText("18.11.701+up18.11.7")).toBeInTheDocument();
      });
      // Helm-only heading and columns, not "Layers"/Digest — despite
      // params.ecosystem being "docker".
      expect(screen.getByText("Chart contents")).toBeInTheDocument();
      expect(screen.getByText("application/vnd.cncf.helm.chart.content.v1.tar+gzip")).toBeInTheDocument();
      expect(screen.queryByText("Layers")).not.toBeInTheDocument();
    });
  });

  // Regression coverage for the real PyPI grouping bug — see
  // parsePyPIFilename's doc. internal/api/pypi.go never sets Version, so
  // every cached file is otherwise its own "version"; this reconstructs
  // groups by parsing filenames so an sdist and its wheels show up
  // together under one release instead of as unrelated hash-path rows.
  describe("PyPI grouping reconstruction", () => {
    it("groups an sdist and its wheels under one reconstructed version, and flags the workaround", async () => {
      const files = [
        { path: "aaaa/numpy-1.26.4.tar.gz", filename: "numpy-1.26.4.tar.gz" },
        { path: "bbbb/numpy-1.26.4-cp311-cp311-manylinux_2_17_x86_64.whl", filename: "numpy-1.26.4-cp311-cp311-manylinux_2_17_x86_64.whl" },
        { path: "cccc/numpy-1.25.0.tar.gz", filename: "numpy-1.25.0.tar.gz" },
      ];
      const pypiVersionsBody = {
        data: files.map((f) => ({
          ecosystem: "pypi",
          name: "numpy",
          version: "",
          path: f.path,
          size_bytes: 1024,
          cached_at: "2026-09-01T00:00:00Z",
          last_accessed_at: "2026-09-02T00:00:00Z",
          download_count: 1,
        })),
        meta: { has_more: false },
      };
      vi.stubGlobal(
        "fetch",
        vi.fn().mockImplementation((input: string | URL) => {
          const url = String(input);
          const body = url.includes("/entitlements")
            ? { max_tenants: 0, max_upstreams: 0, sso: false, advanced_rbac: false, artifact_governance: false }
            : url.includes("/artifacts/versions")
              ? pypiVersionsBody
              : {
                ...artifactBody,
                ecosystem: "pypi",
                name: "numpy",
                version: "",
                path: new URL(url, "http://localhost").searchParams.get("path"),
              };
          return Promise.resolve(
            new Response(JSON.stringify(body), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }),
      );

      renderWithProviders(<PackageDetail params={{ ecosystem: "pypi", name: "numpy" }} />);

      // Defaults to the most-recently-cached file's reconstructed group
      // (1.26.4, the sdist + wheel), showing both its files at once, not
      // the mismatched 1.25.0 sdist.
      await waitFor(() => {
        expect(screen.getByText("numpy-1.26.4.tar.gz")).toBeInTheDocument();
      });
      expect(screen.getByText("numpy-1.26.4-cp311-cp311-manylinux_2_17_x86_64.whl")).toBeInTheDocument();
      expect(screen.queryByText("numpy-1.25.0.tar.gz")).not.toBeInTheDocument();
      expect(screen.getByText(/isn't a missing layout/)).toBeInTheDocument();
    });
  });
});
