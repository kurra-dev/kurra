import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageDetailPane } from ".";

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:write", "sbom:retry", "entitlements:read"],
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
const SHA = "a".repeat(64);

const entitlements = (on: boolean) => ({
  artifact_governance: on,
  sbom: on,
  typosquat_detection: on,
  minimum_age: on,
  registry_signatures: on,
  advisory_block: on,
  slsa_provenance: on,
});

const summary = (over: Record<string, unknown>) => ({
  ecosystem: "npm",
  name: "lodash",
  version: "",
  path: "lodash/-/lodash-4.17.21.tgz",
  size_bytes: 2048,
  cached_at: NOW,
  last_accessed_at: NOW,
  download_count: 3,
  ...over,
});

const detail = (over: Record<string, unknown>) => ({
  ...summary({}),
  checksums: { sha256: SHA, sha1: "b".repeat(40), sri: "sha512-abc" },
  vulnerabilities: { status: "not_checked", reason: "server text" },
  attestations: {
    kind: "not_available",
    status: "not_available",
    reason: "server text",
  },
  governance: { decision: "allow", source: "allow" },
  upstream: {
    name: "npm Registry",
    host: "registry.npmjs.org",
    well_known: true,
  },
  ...over,
});

interface World {
  ecosystem: string;
  name: string;
  versions?: unknown[];
  tags?: unknown[];
  lookup?: unknown;
  manifest?: unknown[];
  buildInfo?: unknown[];
  sbom?: unknown;
  on?: boolean;
  versionsStatus?: number;
}

function stubApi(w: World) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = new URL(input, "http://x");
      const p = url.pathname;
      if (p.endsWith("/artifacts/versions"))
        return w.versionsStatus
          ? json(
              { error: { code: "internal_error", message: "boom" } },
              w.versionsStatus,
            )
          : json({ data: w.versions ?? [], meta: { has_more: false } });
      if (p.endsWith("/artifacts/lookup"))
        return json(w.lookup ?? {}, w.lookup ? 200 : 404);
      if (p.endsWith("/oci-images/tags")) return json({ data: w.tags ?? [] });
      if (p.endsWith("/oci-images/manifest"))
        return json({ data: w.manifest ?? [] });
      if (p.endsWith("/oci-images/history")) return json({ data: [] });
      if (p.endsWith("/oci-images/build-info"))
        return json({ data: w.buildInfo ?? [] });
      if (p.endsWith("/oci-images/chart-metadata"))
        return json({ found: false, data: {} });
      if (p.endsWith("/sbom"))
        return json(w.sbom ?? { status: "not_available" });
      if (p.endsWith("/security/advisory-verdicts"))
        return json({
          data: [
            {
              ecosystem: "npm",
              name: "lodash",
              version: "4.17.21",
              decision: "block",
              matched_advisory_ids: ["GHSA-aaaa-bbbb-cccc"],
              evaluated_at: NOW,
            },
          ],
        });
      if (p.endsWith("/entitlements")) return json(entitlements(w.on ?? true));
      return json({}, 404);
    }),
  );
}

function renderPane(w: World) {
  stubApi(w);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <PackageDetailPane ecosystem={w.ecosystem} name={w.name} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

// Data the screen shows verbatim: names, versions, hosts, advisory text and reasons the server wrote. The decision
// and severity pills, the alert's tone label, the ecosystem tile name and the relative-time tooltip are shared
// components with their own copy.
const allow = [
  "Blocked",
  "Allowed",
  "High",
  "Error:",
  "Terraform",
  "Docker",
  "Homebrew",
  "HashiCorp",
  "server text",
  /^[A-Z][a-z]{2} \d{1,2}, \d{4}/,
  /^lodash/,
  /^npm Registry/,
  /^Acme/,
  /^Prototype pollution/,
  /^Reported upstream/,
  /^released 2 days ago/,
  /^GHSA/,
  /^CycloneDX/,
  /^linux\/amd64/,
  /^nginx/,
  /^latest$/,
  /^hashicorp\/random/,
  /^terraform-provider-random/,
  /^registry\.terraform\.io/,
  /^SHA256SUMS/,
  // Upstream values in the build info panel.
  /^debian:trixie-slim/,
  /^sha256:/,
  /^github\.com/,
  /^mainline\/debian/,
  /^6fabb4c960a0/,
  /^tianon\/buildkit/,
  /^FROM /,
  /^RUN /,
  /^\d+$/,
  /ago$/,
  /^just now$/,
  /^in /,
];

afterEach(() => vi.unstubAllGlobals());

const mainColumn = () =>
  document.querySelector<HTMLElement>('[data-slot="detail-layout-main"]')!;
const sidebarPanels = () => [
  ...document.querySelectorAll<HTMLElement>(
    '[data-slot="detail-layout-sidebar"] [data-slot="panel"]',
  ),
];

describe("package detail under the pseudo-locale", () => {
  it("an npm package with a manual block, an advisory and the trust ledger", async () => {
    const { container } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [summary({})],
      lookup: detail({
        governance: {
          decision: "block",
          source: "manual",
          reasons: ["Reported upstream"],
        },
        vulnerabilities: {
          status: "checked",
          checked_at: NOW,
          advisories: [
            {
              id: "GHSA-aaaa-bbbb-cccc",
              title: "Prototype pollution",
              severity: "high",
              url: "https://example.com/advisory",
            },
          ],
        },
        reputation: {
          status: "evaluated",
          decision: "warn",
          source: "automated_detector",
          reasons: ["Reported upstream"],
        },
      }),
    });
    await screen.findByRole("heading", { name: "lodash" });
    await waitFor(() =>
      expect(document.querySelector("#trust-panel")).not.toBeNull(),
    );
    await waitFor(() =>
      expect(document.querySelector("#advisory-panel")).toHaveTextContent(
        /[À-ÿ]/,
      ),
    );
    // Trust comes before the files and advisories.
    expect(mainColumn().querySelector('[data-slot="panel"]')?.id).toBe(
      "trust-panel",
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("the provenance of a file with a verified build attestation", async () => {
    const commit = "f4bc676bc101fe2235846e37044e8c693d6cbaf4";
    const { container } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [summary({})],
      lookup: detail({
        upstream_attestation: {
          scheme: "attestation",
          state: "verified",
          blocked: false,
          provenance: {
            issuer: "https://token.actions.githubusercontent.com",
            repository: "https://github.com/lodash/lodash",
            ref: "refs/tags/4.17.21",
            commit,
            commit_url: `https://github.com/lodash/lodash/commit/${commit}`,
            workflow: ".github/workflows/release.yml",
            workflow_url: `https://github.com/lodash/lodash/blob/${commit}/.github/workflows/release.yml`,
            trigger: "push",
            runner: "github-hosted",
            run_url:
              "https://github.com/lodash/lodash/actions/runs/1/attempts/1",
            predicate_type: "https://slsa.dev/provenance/v1",
            log_index: 1234,
            log_url: "https://search.sigstore.dev/?logIndex=1234",
            signed_at: NOW,
          },
        },
      }),
    });
    await screen.findByRole("heading", { name: "lodash" });
    await waitFor(() =>
      expect(document.querySelector("#provenance-panel")).toHaveTextContent(
        /[À-ÿ]/,
      ),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a blocked release age and a published date", async () => {
    const { container } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [summary({})],
      lookup: detail({
        released_at: NOW,
        release_age: {
          state: "blocked",
          blocked: true,
          reason: "released 2 days ago",
          available_at: NOW,
        },
      }),
    });
    await screen.findByRole("heading", { name: "lodash" });
    await waitFor(() =>
      expect(document.querySelector("#minimum-age-panel")).toHaveTextContent(
        /[À-ÿ]/,
      ),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("the actions menu and a decision dialog", async () => {
    const { user } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [summary({})],
      lookup: detail({}),
    });
    await screen.findByRole("heading", { name: "lodash" });
    const actions = await waitFor(() => {
      const found = screen
        .getAllByRole("button")
        .find((b) => b.getAttribute("aria-haspopup") === "menu");
      expect(found).toBeDefined();
      return found!;
    });
    await user.click(actions);
    const items = await screen.findAllByRole("menuitem");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
    await user.click(items[items.length - 1]!);
    await screen.findByRole("dialog");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("the clear dialog for a manual decision", async () => {
    const { user } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [summary({})],
      lookup: detail({
        governance: {
          decision: "block",
          source: "manual",
          reasons: ["Reported upstream"],
        },
      }),
    });
    await screen.findByRole("heading", { name: "lodash" });
    const actions = await waitFor(() => {
      const found = screen
        .getAllByRole("button")
        .find((b) => b.getAttribute("aria-haspopup") === "menu");
      expect(found).toBeDefined();
      return found!;
    });
    await user.click(actions);
    const items = await screen.findAllByRole("menuitem");
    await user.click(items[items.length - 1]!);
    await screen.findByRole("alertdialog");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("a package with no plan features shows the locked rows in the catalog", async () => {
    const { container } = renderPane({
      ecosystem: "npm",
      name: "lodash",
      on: false,
      versions: [summary({})],
      lookup: detail({
        reputation: {
          status: "error",
          reason: "server text",
        },
      }),
    });
    await screen.findByRole("heading", { name: "lodash" });
    await waitFor(() =>
      expect(document.querySelector("#reputation-panel")).not.toBeNull(),
    );
    await waitFor(() =>
      expect(
        document.querySelectorAll('a[href="https://kurra.dev/pricing"]').length,
      ).toBeGreaterThan(0),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a Docker image with layers and an SBOM", async () => {
    const digest = "sha256:" + "c".repeat(64);
    const { container } = renderPane({
      ecosystem: "docker",
      name: "nginx",
      versions: [],
      tags: [
        {
          tag: "latest",
          manifest_digest: digest,
          media_type: "application/vnd.oci.image.manifest.v1+json",
          resolved_at: NOW,
        },
      ],
      manifest: [
        {
          role: "config",
          position: 0,
          digest,
          media_type: "x/y",
          size_bytes: 10,
        },
        {
          role: "layer",
          position: 1,
          digest: "sha256:" + "d".repeat(64),
          media_type: "x/y",
          size_bytes: 20,
        },
      ],
      sbom: {
        status: "ready",
        format: "CycloneDX",
        size_bytes: 4096,
        generated_at: NOW,
      },
      buildInfo: [
        {
          registry_id: "r1",
          reported_by: "ghcr.io",
          mode: "fetch",
          state: "fetched",
          annotations: {
            base_name: "debian:trixie-slim",
            base_digest: "sha256:" + "e".repeat(64),
          },
          attestation: {
            attestation_digest: "sha256:" + "a".repeat(64),
            statement_digest: "sha256:" + "b".repeat(64),
            predicate_type: "https://slsa.dev/provenance/v1",
            source_repository: "https://github.com/nginx/docker-nginx",
            source_ref: "6fabb4c960a02a1e576d2789974c45f4cd2aa854",
            source_path: "mainline/debian/Dockerfile",
            materials: [{ ref: "tianon/buildkit:0.16", frontend: true }],
            dockerfile: "FROM debian:trixie-slim\nRUN true\n",
            dockerfile_truncated: true,
            subject_matches: false,
          },
        },
      ],
    });
    await screen.findByRole("heading", { name: "nginx" });
    await screen.findByRole("table");
    await waitFor(() => expect(document.body.textContent).toMatch(/CycloneDX/));
    await waitFor(() =>
      expect(document.body.textContent).toMatch(/debian:trixie-slim/),
    );
    // The SBOM is the sidebar's last panel, not in the main column.
    expect(sidebarPanels().at(-1)?.textContent).toMatch(/CycloneDX/);
    expect(mainColumn().textContent).not.toMatch(/CycloneDX/);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a failed SBOM for a person who can retry", async () => {
    const digest = "sha256:" + "c".repeat(64);
    const { container } = renderPane({
      ecosystem: "docker",
      name: "nginx",
      tags: [
        {
          tag: "latest",
          manifest_digest: digest,
          media_type: "application/vnd.oci.image.manifest.v1+json",
          resolved_at: NOW,
        },
      ],
      manifest: [
        {
          role: "config",
          position: 0,
          digest,
          media_type: "x/y",
          size_bytes: 10,
        },
      ],
      sbom: { status: "failed" },
    });
    await screen.findByRole("heading", { name: "nginx" });
    await waitFor(() => expect(document.body.textContent).toMatch(/Ƒàĩĺēď/));
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a Homebrew bottle's embedded SBOM, asked for by the bottle's digest", async () => {
    const digest = "sha256:" + "e".repeat(64);
    const bottle = {
      ecosystem: "homebrew",
      name: "jq",
      version: "1.8.2",
      path: "blobs/" + digest,
      platform: "arm64_tahoe",
    };
    const { container } = renderPane({
      ecosystem: "homebrew",
      name: "jq",
      versions: [summary(bottle)],
      lookup: detail(bottle),
      sbom: {
        status: "ready",
        format: "spdx-json",
        size_bytes: 1626,
        generated_at: NOW,
      },
    });
    await screen.findByRole("heading", { name: "jq" });
    await waitFor(() => expect(document.body.textContent).toMatch(/spdx-json/));
    const sbomURL = vi
      .mocked(fetch)
      .mock.calls.map(([input]) => new URL(String(input), "http://x"))
      .find((u) => u.pathname.endsWith("/sbom"));
    expect(sbomURL?.searchParams.get("ecosystem")).toBe("homebrew");
    expect(sbomURL?.searchParams.get("digest")).toBe(digest);
    // Trust heads the main column; the SBOM sits under the checksums in the sidebar.
    expect(mainColumn().querySelector('[data-slot="panel"]')?.id).toBe(
      "trust-panel",
    );
    const side = sidebarPanels();
    expect(side.at(-1)?.textContent).toMatch(/spdx-json/);
    expect(side.at(-2)?.textContent).toMatch(/sha512-abc/);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a multi-arch image's SBOM, asked for by the platform shown and never the index", async () => {
    const index = "sha256:" + "1".repeat(64);
    const amd64 = "sha256:" + "2".repeat(64);
    const { container } = renderPane({
      ecosystem: "docker",
      name: "nginx",
      versions: [],
      tags: [
        {
          tag: "latest",
          manifest_digest: index,
          media_type: "application/vnd.oci.image.index.v1+json",
          resolved_at: NOW,
        },
      ],
      manifest: [
        {
          role: "manifest",
          position: 0,
          digest: amd64,
          media_type: "application/vnd.oci.image.manifest.v1+json",
          size_bytes: 10,
          platform: "linux/amd64",
        },
      ],
      sbom: {
        status: "ready",
        format: "CycloneDX",
        size_bytes: 4096,
        generated_at: NOW,
      },
    });
    await screen.findByRole("heading", { name: "nginx" });
    await waitFor(() => expect(document.body.textContent).toMatch(/CycloneDX/));
    const asked = vi
      .mocked(fetch)
      .mock.calls.map(([input]) => new URL(String(input), "http://x"))
      .filter((u) => u.pathname.endsWith("/sbom"))
      .map((u) => u.searchParams.get("digest"));
    expect(asked).toContain(amd64);
    expect(asked).not.toContain(index);
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a Homebrew bottle with no SBOM to read", async () => {
    const bottle = {
      ecosystem: "homebrew",
      name: "jq",
      version: "1.8.2",
      path: "blobs/sha256:" + "e".repeat(64),
    };
    const { container } = renderPane({
      ecosystem: "homebrew",
      name: "jq",
      versions: [summary(bottle)],
      lookup: detail(bottle),
      sbom: { status: "absent", error: "server text" },
    });
    await screen.findByRole("heading", { name: "jq" });
    await waitFor(() =>
      expect(document.body.textContent).toMatch(/server text/),
    );
    expect(screen.queryByRole("button", { name: /Ŕēţŕŷ/ })).toBeNull();
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a Terraform provider with platforms and a verified signature", async () => {
    const { container } = renderPane({
      ecosystem: "terraform",
      name: "providers/hashicorp/random",
      versions: [
        summary({
          ecosystem: "terraform",
          name: "providers/hashicorp/random",
          version: "3.6.0",
          path: "https://registry.terraform.io/terraform-provider-random_3.6.0_linux_amd64.zip",
          platform: "linux_amd64",
        }),
        summary({
          ecosystem: "terraform",
          name: "providers/hashicorp/random",
          version: "3.6.0",
          path: "https://registry.terraform.io/terraform-provider-random_3.6.0_SHA256SUMS",
        }),
      ],
      lookup: detail({
        ecosystem: "terraform",
        name: "providers/hashicorp/random",
        version: "3.6.0",
        attestations: {
          kind: "terraform_gpg_signature",
          status: "verified",
          reason: "server text",
          verified_at: NOW,
          signing_key: {
            key_id: "34365D9472D7468F",
            fingerprint: "C874011F0AB405110D02105534365D9472D7468F",
            name: "HashiCorp",
            created_at: NOW,
          },
        },
      }),
    });
    await screen.findByRole("heading", { name: "providers/hashicorp/random" });
    await screen.findByRole("table");
    await waitFor(() =>
      expect(document.body.textContent).toMatch(/34365D9472D7468F/),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("a load failure and a package with nothing cached use the catalog", async () => {
    const failed = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versionsStatus: 500,
    });
    // The versions query retries a server fault twice with backoff before it settles.
    await waitFor(
      () =>
        expect(
          failed.container.querySelector("[data-slot=inline-alert]"),
        ).not.toBeNull(),
      { timeout: 8000 },
    );
    expect(untranslatedText(failed.container, { allow })).toEqual([]);
    failed.unmount();

    const empty = renderPane({
      ecosystem: "npm",
      name: "lodash",
      versions: [],
    });
    await waitFor(() =>
      expect(
        empty.container.querySelector("[data-slot=empty-state]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(empty.container, { allow })).toEqual([]);
  }, 15000);
});
