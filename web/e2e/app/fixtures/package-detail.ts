// Fixtures shaped like the real API (internal/api handlers) for the package detail pane: versions, lookup,
// download, oci-images/*, sbom, governance, advisory-verdicts, entitlements. mockDetailApi answers by pathname and
// keeps governance overrides in memory so a refetch after set/clear shows the change, like the server.
import type { Page } from "@playwright/test";

import { me as baseMe, smallSet } from "./packages";

const ago = (minutes: number) =>
  new Date(Date.now() - minutes * 60_000).toISOString();

interface Row {
  ecosystem: string;
  name: string;
  version: string;
  path: string;
  platform?: string;
  size_bytes: number;
  cached_at: string;
  last_accessed_at: string;
  download_count: number;
}

const row = (
  ecosystem: string,
  name: string,
  version: string,
  path: string,
  extra: Partial<Row> = {},
): Row => ({
  ecosystem,
  name,
  version,
  path,
  size_bytes: 48_000,
  cached_at: ago(120),
  last_accessed_at: ago(5),
  download_count: 7,
  ...extra,
});

const sha = (seed: string) =>
  (seed.repeat(64) + "0123456789abcdef".repeat(4)).slice(0, 64);

export const rows: Row[] = [
  // npm never sets a version: identity is the tarball path
  row("npm", "lodash", "", "lodash/-/lodash-4.17.21.tgz", { size_bytes: 318_000, download_count: 240 }),
  row("npm", "lodash", "", "lodash/-/lodash-4.17.20.tgz", { cached_at: ago(9000) }),
  row("npm", "lodash", "", "lodash/-/lodash-4.17.19.tgz", { cached_at: ago(20000) }),
  // pypi: a sdist and wheels per release, version reconstructed from the filename
  row("pypi", "requests", "", "packages/aa/requests-2.32.3-py3-none-any.whl", { size_bytes: 64_000 }),
  row("pypi", "requests", "", "packages/bb/requests-2.32.3.tar.gz", { size_bytes: 131_000 }),
  row("pypi", "requests", "", "packages/cc/requests-2.31.0-py3-none-any.whl", { cached_at: ago(9000) }),
  // cargo sets a real version
  row("cargo", "serde", "1.0.210", "serde-1.0.210.crate", { size_bytes: 77_000 }),
  row("cargo", "serde", "1.0.209", "serde-1.0.209.crate", { cached_at: ago(9000) }),
  // terraform: one archive per platform plus SHASUMS and its signature (no platform)
  row("terraform", "hashicorp/random", "3.6.0", "https://releases.hashicorp.com/terraform-provider-random/3.6.0/terraform-provider-random_3.6.0_linux_amd64.zip", { platform: "linux_amd64", size_bytes: 9_800_000 }),
  row("terraform", "hashicorp/random", "3.6.0", "https://releases.hashicorp.com/terraform-provider-random/3.6.0/terraform-provider-random_3.6.0_darwin_arm64.zip", { platform: "darwin_arm64", size_bytes: 9_600_000 }),
  row("terraform", "hashicorp/random", "3.6.0", "https://releases.hashicorp.com/terraform-provider-random/3.6.0/terraform-provider-random_3.6.0_SHA256SUMS", { size_bytes: 900 }),
  row("terraform", "hashicorp/random", "3.6.0", "https://releases.hashicorp.com/terraform-provider-random/3.6.0/terraform-provider-random_3.6.0_SHA256SUMS.sig", { size_bytes: 566 }),
  row("terraform", "hashicorp/random", "3.5.1", "https://releases.hashicorp.com/terraform-provider-random/3.5.1/terraform-provider-random_3.5.1_linux_amd64.zip", { platform: "linux_amd64", cached_at: ago(9000) }),
  // maven: jar, sources, pom
  row("maven", "com.google.code.gson:gson", "2.10.1", "com/google/code/gson/gson/2.10.1/gson-2.10.1.jar", { size_bytes: 283_000 }),
  row("maven", "com.google.code.gson:gson", "2.10.1", "com/google/code/gson/gson/2.10.1/gson-2.10.1-sources.jar", { size_bytes: 187_000 }),
  row("maven", "com.google.code.gson:gson", "2.10.1", "com/google/code/gson/gson/2.10.1/gson-2.10.1.pom", { size_bytes: 4_000 }),
  // files published to hosted registries, which check a provenance bundle at publish
  row("pypi-published", "acme-widget", "1.0.0", "acme_widget-1.0.0-py3-none-any.whl", { size_bytes: 22_000 }),
  row("pypi-published", "acme-gadget", "2.0.0", "acme_gadget-2.0.0-py3-none-any.whl", { size_bytes: 18_000 }),
  row("maven-published", "com.acme:widget", "1.0.0", "com/acme/widget/1.0.0/widget-1.0.0.jar", { size_bytes: 91_000 }),
  row("maven-published", "com.acme:plain", "1.0.0", "com/acme/plain/1.0.0/plain-1.0.0.jar", { size_bytes: 12_000 }),
  // go: info, mod, zip
  row("go", "github.com/google/uuid", "v1.6.0", "info", { size_bytes: 60 }),
  row("go", "github.com/google/uuid", "v1.6.0", "mod", { size_bytes: 40 }),
  row("go", "github.com/google/uuid", "v1.6.0", "zip", { size_bytes: 66_000 }),
  // docker / helm: only digest-addressed rows, and only for images pulled by digest
  row("docker", "library/busybox", "", "manifests/sha256:" + sha("b"), { size_bytes: 1_200 }),
];

// Many versions of one package, to prove the filterable picker and Load more.
for (let i = 0; i < 30; i += 1) {
  rows.push(
    row("cargo", "tokio", `1.${40 - i}.0`, `tokio-1.${40 - i}.0.crate`, {
      cached_at: ago(200 + i * 60),
    }),
  );
}

export const tags = {
  "docker|library/nginx": [
    { tag: "latest", manifest_digest: "sha256:" + sha("a"), media_type: "application/vnd.oci.image.index.v1+json", resolved_at: ago(3) },
    { tag: "1.27", manifest_digest: "sha256:" + sha("c"), media_type: "application/vnd.docker.distribution.manifest.v2+json", resolved_at: ago(60) },
  ],
  "helm|bitnami/redis": [
    { tag: "20.1.0", manifest_digest: "sha256:" + sha("d"), media_type: "application/vnd.oci.image.manifest.v1+json", resolved_at: ago(30) },
  ],
} as Record<string, unknown[]>;

const entry = (role: string, position: number, digest: string, media: string, size: number, platform?: string) => ({
  role, position, digest, media_type: media, size_bytes: size, ...(platform ? { platform } : {}),
});

export const manifests: Record<string, unknown[]> = {
  // library/nginx:1.27, a single-arch image
  ["sha256:" + sha("c")]: [
    entry("config", 0, "sha256:" + sha("1"), "application/vnd.docker.container.image.v1+json", 7_800),
    entry("layer", 0, "sha256:" + sha("2"), "application/vnd.docker.image.rootfs.diff.tar.gzip", 29_000_000),
    entry("layer", 1, "sha256:" + sha("3"), "application/vnd.docker.image.rootfs.diff.tar.gzip", 41_000_000),
  ],
  // library/nginx:latest, a multi-arch index
  ["sha256:" + sha("a")]: [
    entry("manifest", 0, "sha256:" + sha("e"), "application/vnd.oci.image.manifest.v1+json", 1_400, "linux/amd64"),
    entry("manifest", 1, "sha256:" + sha("f"), "application/vnd.oci.image.manifest.v1+json", 1_400, "linux/arm64"),
  ],
  // its linux/amd64 child
  ["sha256:" + sha("e")]: [
    entry("config", 0, "sha256:" + sha("4"), "application/vnd.oci.image.config.v1+json", 7_500),
    entry("layer", 0, "sha256:" + sha("5"), "application/vnd.oci.image.layer.v1.tar+gzip", 28_000_000),
  ],
  // bitnami/redis chart
  ["sha256:" + sha("d")]: [
    entry("config", 0, "sha256:" + sha("6"), "application/vnd.cncf.helm.config.v1+json", 900),
    entry("layer", 0, "sha256:" + sha("7"), "application/vnd.cncf.helm.chart.content.v1.tar+gzip", 96_000),
  ],
};

export const history: Record<string, unknown[]> = {
  ["sha256:" + sha("1")]: [
    { position: 0, created: ago(9000), created_by: "/bin/sh -c #(nop) ADD file:abc in /", author: "", comment: "", empty_layer: false },
    { position: 1, created: ago(9000), created_by: "/bin/sh -c #(nop) ENV NGINX_VERSION=1.27", author: "", comment: "", empty_layer: true },
    { position: 2, created: ago(9000), created_by: "/bin/sh -c apt-get install -y nginx", author: "", comment: "", empty_layer: false },
  ],
};

const advisory = (id: string, severity: string, title: string) => ({
  id,
  title,
  severity,
  url: `https://github.com/advisories/${id}`,
});

const vulnerabilitiesFor = (eco: string, name: string) => {
  if (eco === "npm" && name === "lodash")
    return {
      status: "checked",
      checked_at: ago(15),
      advisories: [
        advisory("GHSA-35jh-r3h4-6jhm", "high", "Command injection in lodash"),
        advisory("GHSA-29mw-wpgm-hmr9", "moderate", "ReDoS in lodash"),
      ],
    };
  if (eco === "cargo") return { status: "checked", checked_at: ago(15), advisories: [] };
  if (eco === "docker" || eco === "helm")
    return { status: "not_available", reason: "Container image vulnerability scanning has no backend yet." };
  return { status: "not_checked", reason: "This ecosystem's advisory data has not been synced yet." };
};

const signingKey = {
  key_id: "34365D9472D7468F",
  fingerprint: "C874011F0AB405110D02105534365D9472D7468F",
  name: "HashiCorp Security",
  email: "security@hashicorp.com",
  created_at: "2021-04-01T00:00:00Z",
  expires_at: "2031-04-01T00:00:00Z",
};

interface Upstream {
  id?: string;
  name: string;
  host: string;
  well_known: boolean;
}

// What the server reports for an ecosystem with one built-in public registry (internal/api/artifact_upstream.go).
const FIXED: Record<string, Upstream> = {
  npm: { name: "npm Registry", host: "registry.npmjs.org", well_known: true },
  pypi: { name: "PyPI", host: "pypi.org", well_known: true },
  maven: { name: "Maven Central", host: "repo1.maven.org", well_known: true },
  cargo: { name: "crates.io", host: "crates.io", well_known: true },
  go: { name: "Go module proxy", host: "proxy.golang.org", well_known: true },
  terraform: { name: "Terraform Registry", host: "registry.terraform.io", well_known: true },
  docker: { id: "up-hub", name: "Docker Hub", host: "registry-1.docker.io", well_known: true },
};

export type World = {
  /** Upstream by package name: an object to override, null to report none. Default is the built-in registry. */
  upstreams?: Record<string, Upstream | null>;
  /** Resolved permission set of the signed-in principal. */
  permissions?: string[];
  entitlements?: Record<string, boolean>;
  /** Extra behaviors for one test. */
  versionsFail?: boolean;
  versionsDelayMs?: number;
  lookupFail?: boolean;
  /** Names whose lookup should report a block (manual or automated) from the start. */
  governance?: Record<string, { decision: "block"; source: "manual" | "automated"; reasons?: string[] }>;
  reputation?: Record<string, unknown>;
  sbom?: { status: string; error?: string };
  advisoryVerdicts?: unknown[];
  rows?: Row[];
};

export interface Recorded {
  posts: { path: string; body: unknown }[];
  deletes: URLSearchParams[];
  lookups: URLSearchParams[];
  downloads: URLSearchParams[];
}

const ALL_ENTITLED = {
  artifact_governance: true,
  sbom: true,
  typosquat_detection: true,
  minimum_age: true,
  registry_signatures: true,
  advisory_block: true,
  slsa_provenance: true,
};

/** What the API says about the provenance bundle of a hosted file, by package name. */
const hostedAttestations: Record<string, unknown> = {
  "acme-widget": {
    kind: "slsa_provenance",
    status: "failed",
    reason: "the bundle's certificate chain is not trusted",
    verified_at: ago(50),
    claimed: {
      builder_id: "https://token.actions.githubusercontent.com",
      source_repository: "https://github.com/acme/widget",
      source_ref: "refs/tags/v1.0.0",
      workflow_ref: "https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0",
    },
  },
  "acme-gadget": { kind: "slsa_provenance", status: "failed", reason: "provenance: malformed bundle", verified_at: ago(50) },
  "com.acme:widget": {
    kind: "slsa_provenance",
    status: "verified",
    reason: "",
    verified_at: ago(50),
    slsa: {
      predicate_type: "https://slsa.dev/provenance/v1",
      builder_id: "https://token.actions.githubusercontent.com",
      source_repository: "https://github.com/acme/widget",
      source_ref: "refs/tags/v1.0.0",
      workflow_ref: "https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0",
      trust_root: "sigstore_public_good",
    },
  },
};

export const adminPermissions = [
  ...baseMe.permissions,
  "governance:read",
  "governance:write",
  "sbom:retry",
  // The plan is read with an organization key.
  "entitlements:read",
];

export async function mockDetailApi(page: Page, world: World = {}): Promise<Recorded> {
  const withUpstream = <T extends { ecosystem: string; name: string }>(r: T) => {
    const u = world.upstreams && r.name in world.upstreams ? world.upstreams[r.name] : FIXED[r.ecosystem];
    return u ? { ...r, upstream: u } : r;
  };
  const data = world.rows ?? rows;
  const overrides = new Map<string, { decision: string; reason: string }>();
  const cleared = new Set<string>();
  const recorded: Recorded = { posts: [], deletes: [], lookups: [], downloads: [] };
  const ent = { ...ALL_ENTITLED, ...world.entitlements };
  const key = (e: string, n: string, v: string) => `${e}|${n}|${v}`;
  // The API takes the ecosystem and hosted=true; the rows here are filed under the catalog's id for a hosted package
  // (npm-published) and answered as the ecosystem with hosted.
  const catalogId = (q: URLSearchParams) =>
    (q.get("ecosystem") ?? "") + (q.get("hosted") === "true" ? "-published" : "");
  const apiRow = <T extends { ecosystem: string }>(r: T) =>
    r.ecosystem.endsWith("-published")
      ? { ...r, ecosystem: r.ecosystem.slice(0, -"-published".length), hosted: true }
      : { ...r, hosted: false };

  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;
      const q = url.searchParams;
      const json = (body: unknown, status = 200) => route.fulfill({ status, json: body });
      const notFound = () => json({ error: { code: "not_found", message: path } }, 404);

      if (path === "/api/v1/me")
        return json({ ...baseMe, permissions: world.permissions ?? adminPermissions });
      if (path.endsWith("/entitlements")) return json(ent);
      if (path.endsWith("/artifacts/versions")) {
        if (world.versionsDelayMs) await new Promise((r) => setTimeout(r, world.versionsDelayMs));
        if (world.versionsFail)
          return json({ error: { code: "internal", message: "database unavailable" } }, 500);
        const list = data.filter((r) => r.ecosystem === catalogId(q) && r.name === q.get("name"));
        const limit = 25;
        const start = Number(q.get("cursor") ?? 0);
        const more = start + limit < list.length;
        return json({
          data: list.slice(start, start + limit).map((r) => apiRow(withUpstream(r))),
          meta: more ? { has_more: true, next_cursor: String(start + limit) } : { has_more: false },
        });
      }
      if (path.endsWith("/artifacts/lookup")) {
        recorded.lookups.push(q);
        if (world.lookupFail) return json({ error: { code: "internal", message: "boom" } }, 500);
        const eco = catalogId(q);
        const name = q.get("name") ?? "";
        const version = q.get("version") ?? "";
        const found = data.find(
          (r) => r.ecosystem === eco && r.name === name && r.version === version && r.path === q.get("path"),
        );
        if (!found) return notFound();
        const o = overrides.get(key(eco, name, version));
        const seeded = cleared.has(key(eco, name, version)) ? undefined : world.governance?.[name];
        const governance = o
          ? { decision: o.decision, reasons: o.reason ? [o.reason] : undefined, source: "manual" }
          : seeded
            ? { decision: seeded.decision, reasons: seeded.reasons, source: seeded.source }
            : { decision: "allow", source: "allow" };
        const isSlsa = eco === "npm-published";
        return json({
          ...apiRow(withUpstream(found)),
          checksums: { sha256: sha(found.path.length % 2 ? "a" : "9"), sha1: "da39a3ee5e6b4b0d3255bfef95601890afd80709", sri: "sha512-" + "Zm9v".repeat(20) },
          vulnerabilities: vulnerabilitiesFor(eco, name),
          attestations:
            eco === "terraform" && found.platform
              ? { kind: "terraform_gpg_signature", status: "verified", reason: "Verified against the SHA256SUMS signature by key 34365D94", verified_at: ago(100), signing_key: signingKey }
              : eco.endsWith("-published") && eco !== "npm-published"
                ? (hostedAttestations[name] ?? { kind: "not_available", status: "not_available", reason: "" })
                : isSlsa
                ? { kind: "slsa_provenance", status: "verified", reason: "ok", verified_at: ago(50), slsa: { predicate_type: "https://slsa.dev/provenance/v1", builder_id: "https://github.com/actions/runner", source_repository: "github.com/acme/widget", source_ref: "refs/tags/v1.0.0", workflow_ref: "acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0", trust_root: "sigstore-public-good" } }
                : { kind: "not_available", status: "not_available", reason: "Signature verification isn't wired for this ecosystem yet." },
          governance,
          ...(world.permissions && !world.permissions.includes("governance:read")
            ? {}
            : { reputation: world.reputation?.[name] ?? { status: "evaluated", decision: "allow", source: "automated_detector" } }),
        });
      }
      if (path.endsWith("/artifacts/download")) {
        recorded.downloads.push(q);
        return json({ status: "ok", url: "https://storage.example.test/blob?sig=abc", expires_at: ago(-10) });
      }
      if (path.endsWith("/oci-images/tags"))
        return json({ data: tags[key(catalogId(q), q.get("name") ?? "", "").slice(0, -1)] ?? [] });
      if (path.endsWith("/oci-images/manifest"))
        return json({ data: manifests[q.get("digest") ?? ""] ?? [] });
      if (path.endsWith("/oci-images/history"))
        return json({ data: history[q.get("config_digest") ?? ""] ?? [] });
      if (path.endsWith("/oci-images/chart-metadata"))
        return q.get("config_digest") === "sha256:" + sha("6")
          ? json({ found: true, data: { version: "20.1.0", app_version: "7.4.1", description: "Redis is an in-memory database.", maintainers: [{ name: "Bitnami", email: "containers@bitnami.com" }], dependencies: [{ name: "common", version: "2.x.x", repository: "oci://registry-1.docker.io/bitnamicharts" }] } })
          : json({ found: false, data: {} });
      if (path.endsWith("/sbom/download"))
        return json({ status: "ok", url: "https://storage.example.test/sbom.json", expires_at: ago(-10) });
      if (path.endsWith("/sbom/retry")) {
        recorded.posts.push({ path, body: null });
        return json({ status: "pending" });
      }
      if (path.endsWith("/sbom"))
        return json(world.sbom ?? { status: "ready", format: "CycloneDX 1.5", size_bytes: 88_000, generated_at: ago(20) });
      if (path.endsWith("/artifacts/governance")) {
        if (req.method() === "POST") {
          const body = req.postDataJSON() as { ecosystem: string; hosted?: boolean; name: string; version?: string; decision: string; reason?: string };
          recorded.posts.push({ path, body });
          const eco = body.ecosystem + (body.hosted ? "-published" : "");
          overrides.set(key(eco, body.name, body.version ?? ""), { decision: body.decision, reason: body.reason ?? "" });
          return json({ ...body, hosted: body.hosted === true, set_at: new Date().toISOString() }, 201);
        }
        if (req.method() === "DELETE") {
          recorded.deletes.push(q);
          overrides.delete(key(catalogId(q), q.get("name") ?? "", q.get("version") ?? ""));
          cleared.add(key(catalogId(q), q.get("name") ?? "", q.get("version") ?? ""));
          return route.fulfill({ status: 204 });
        }
        return json({ data: [] });
      }
      if (path.endsWith("/security/advisory-verdicts"))
        return json({ data: world.advisoryVerdicts ?? [] });
      // The browser's own queries (list, cold start).
      if (path.endsWith("/artifacts")) {
        const eco = q.get("ecosystem")?.split(",");
        const name = q.get("name")?.toLowerCase();
        return json({
          data: smallSet.filter((p) => (!eco || eco.includes(p.ecosystem)) && (!name || p.name.toLowerCase().includes(name))),
          meta: { has_more: false },
        });
      }
      if (path.endsWith("/credentials")) return json({ data: [{ id: "c1", ecosystem: "npm" }] });
      if (path.endsWith("/tokens")) return json({ data: [{ id: "k1", name: "ci" }] });
      if (path.endsWith("/bucket")) return json({ tenant_id: "t1", bucket: "kurra-cache" });
      return notFound();
    },
  );
  return recorded;
}
