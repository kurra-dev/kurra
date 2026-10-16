// Fixtures shaped like the real API (internal/api handlers): GET /me, /tenants/{id}/artifacts, credentials,
// tokens and bucket. mockApi answers by pathname (a glob would also catch Vite's own /src/app/lib/api.ts).
import type { Page } from "@playwright/test";

export const me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "artifacts:read",
    "credentials:read",
    "credentials:write",
    "service_principals:read",
    "tokens:write",
    "registries:read",
    "registries:admin",
    "bucket:read",
  ],
  tenant: { id: "t1", name: "Acme Tenant", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme Org" },
  login: "ada",
};

export interface Pkg {
  ecosystem: string;
  /** Published to a hosted registry rather than cached by a mirror. */
  hosted?: boolean;
  name: string;
  version_count: number;
  last_accessed_at: string;
  download_count: number;
}

const ago = (minutes: number) =>
  new Date(Date.now() - minutes * 60_000).toISOString();

export const smallSet: Pkg[] = [
  {
    ecosystem: "npm",
    name: "lodash",
    version_count: 12,
    last_accessed_at: ago(5),
    download_count: 240,
  },
  {
    ecosystem: "npm",
    name: "@types/node",
    version_count: 1,
    last_accessed_at: ago(90),
    download_count: 12,
  },
  {
    ecosystem: "pypi",
    name: "requests",
    version_count: 4,
    last_accessed_at: ago(60 * 26),
    download_count: 88,
  },
  {
    ecosystem: "docker",
    name: "library/nginx",
    version_count: 3,
    last_accessed_at: ago(3),
    download_count: 9,
  },
  {
    ecosystem: "go",
    name: "github.com/google/uuid",
    version_count: 2,
    last_accessed_at: ago(600),
    download_count: 31,
  },
  {
    ecosystem: "maven",
    name: "org.apache.commons:commons-lang3",
    version_count: 6,
    last_accessed_at: ago(2000),
    download_count: 5,
  },
];

/** 60 npm packages: three pages of 25 (25 + 25 + 10). */
export const bigSet: Pkg[] = Array.from({ length: 60 }, (_, i) => ({
  ecosystem: "npm",
  name: `pkg-${String(i + 1).padStart(2, "0")}`,
  version_count: (i % 7) + 1,
  last_accessed_at: ago(i + 1),
  download_count: i,
}));

export interface MockOptions {
  packages?: Pkg[];
  /** The tenant's active mirror registries (GET .../registries?kind=mirror); the cold start counts them. */
  mirrors?: { id: string; ecosystem: string }[];
  tokens?: { id: string; name: string }[];
  bucket?: "connected" | "missing";
  /** Fail artifact searches with a 500 until this many failures have been served. */
  artifactFailures?: number;
  pageSize?: number;
}

export interface Recorded {
  /** Query strings of every /artifacts request, in order. */
  artifacts: URLSearchParams[];
}

export async function mockApi(
  page: Page,
  options: MockOptions = {},
): Promise<Recorded> {
  const {
    packages = smallSet,
    mirrors = [{ id: "m1", ecosystem: "npm" }],
    tokens = [{ id: "k1", name: "ci" }],
    bucket = "connected",
    pageSize = 25,
  } = options;
  let failures = options.artifactFailures ?? 0;
  const recorded: Recorded = { artifacts: [] };

  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) => {
      const url = new URL(route.request().url());
      const path = url.pathname;
      if (path === "/api/v1/me") return route.fulfill({ json: me });
      if (path.endsWith("/artifacts")) {
        recorded.artifacts.push(url.searchParams);
        if (failures > 0) {
          failures -= 1;
          return route.fulfill({
            status: 500,
            json: {
              error: { code: "internal", message: "database unavailable" },
            },
          });
        }
        const ecosystems = url.searchParams.get("ecosystem")?.split(",");
        const name = url.searchParams.get("name")?.toLowerCase();
        // hosted=true and mirror=false both ask for hosted packages only; the server refuses the two together.
        const hosted = url.searchParams.get("hosted");
        const mirror = url.searchParams.get("mirror");
        const hostedOnly =
          hosted !== null ? hosted === "true" : mirror !== null ? mirror === "false" : undefined;
        const limit = Number(url.searchParams.get("limit")) || pageSize;
        const start = Number(url.searchParams.get("cursor") ?? 0);
        const matches = packages.filter(
          (p) =>
            (!ecosystems || ecosystems.includes(p.ecosystem)) &&
            (hostedOnly === undefined || Boolean(p.hosted) === hostedOnly) &&
            (!name || p.name.toLowerCase().includes(name)),
        );
        const data = matches.slice(start, start + limit);
        const more = start + limit < matches.length;
        return route.fulfill({
          json: {
            data,
            meta: more
              ? { has_more: true, next_cursor: String(start + limit) }
              : { has_more: false },
          },
        });
      }
      if (path.endsWith("/registries"))
        return route.fulfill({
          json: { data: mirrors, meta: { has_more: false } },
        });
      if (path.endsWith("/tokens"))
        return route.fulfill({ json: { data: tokens } });
      if (path.endsWith("/bucket")) {
        return bucket === "connected"
          ? route.fulfill({ json: { tenant_id: "t1", bucket: "kurra-cache" } })
          : route.fulfill({
              status: 404,
              json: { error: { code: "not_found", message: "no bucket" } },
            });
      }
      return route.fulfill({
        status: 404,
        json: { error: { code: "not_found", message: path } },
      });
    },
  );
  return recorded;
}
