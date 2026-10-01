// Fixtures for the Upstreams page: the four upstream stores, the credentials list and the write endpoints.
// Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

const at = "2026-03-01T10:00:00Z";

export const upstreamsMe = {
  ...me,
  permissions: [
    ...adminPermissions,
    "upstreams:read",
    "upstreams:write",
    "credentials:read",
  ],
};

export const readOnlyMe = {
  ...me,
  role: "auditor",
  permissions: [...adminPermissions, "upstreams:read", "credentials:read"],
};

export const noAccessMe = {
  ...me,
  role: "member",
  permissions: adminPermissions.filter((p) => !p.startsWith("upstreams:")),
};

export interface Row {
  id: string;
  tenant_id: string;
  name: string;
  created_at: string;
  [key: string]: unknown;
}

const oci = (r: Partial<Row> & { id: string; name: string }): Row => ({
  tenant_id: "t1",
  created_at: at,
  ...r,
});

export const initialLists = () => ({
  upstreams: [
    oci({
      id: "o-hub",
      name: "Docker Hub",
      hostname: "hub.acme.test",
      upstream_host: "registry-1.docker.io",
      ecosystem: "docker",
      health: { status: "ok", successes: 98, failures: 2, window_secs: 300 },
    }),
    oci({
      id: "o-charts",
      name: "Charts",
      hostname: "charts.acme.test",
      upstream_host: "ghcr.io",
      ecosystem: "helm",
      health: {
        status: "degraded",
        successes: 6,
        failures: 4,
        window_secs: 300,
      },
    }),
  ],
  "apt-upstreams": [
    oci({
      id: "a-deb",
      name: "Debian",
      slug: "debian",
      upstream_base: "https://deb.debian.org/debian",
    }),
  ],
  "composer-upstreams": [
    oci({
      id: "c-pack",
      name: "Packagist",
      slug: "packagist",
      upstream_base: "https://repo.packagist.org",
      kind: "mirror",
    }),
    oci({
      id: "c-own",
      name: "Private PHP",
      slug: "private",
      upstream_base: "https://example.com",
      kind: "published",
    }),
  ],
  "rpm-upstreams": [] as Row[],
});

const credentials = [
  {
    id: "cr1",
    tenant_id: "t1",
    ecosystem: "docker",
    upstream_id: "o-hub",
    scheme: "basic",
    username: "ci-bot",
    created_at: at,
  },
  {
    id: "cr2",
    tenant_id: "t1",
    ecosystem: "npm",
    scheme: "bearer",
    created_at: at,
  },
];

export interface UpstreamsWorld {
  lists: ReturnType<typeof initialLists>;
  posts: { path: string; body: unknown }[];
  deletes: string[];
  /** Answer the next POST with this error instead of creating. */
  postError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
  /** Answer every list with this status (e.g. 403, 500). */
  listStatus?: number;
}

export const newWorld = (
  init: Partial<UpstreamsWorld> = {},
): UpstreamsWorld => ({
  lists: initialLists(),
  posts: [],
  deletes: [],
  ...init,
});

export async function mockUpstreams(
  page: Page,
  world: UpstreamsWorld,
  options: { me?: unknown; entitlements?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? upstreamsMe,
    ...(options.entitlements ? { entitlements: options.entitlements } : {}),
  });
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/credentials",
    (route) =>
      route.fulfill({ json: { data: credentials, meta: { has_more: false } } }),
  );
  await page.route(
    (url) =>
      /^\/api\/v1\/tenants\/t1\/(apt-|composer-|rpm-)?upstreams(\/[^/]+)?$/.test(
        url.pathname,
      ),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const m = path.match(/\/tenants\/t1\/([a-z-]*upstreams)(?:\/([^/]+))?$/)!;
      const store = m[1] as keyof UpstreamsWorld["lists"];
      if (req.method() === "POST") {
        const body = req.postDataJSON() as Record<string, unknown>;
        world.posts.push({ path, body });
        if (world.postError) {
          const { status, ...error } = world.postError;
          return route.fulfill({ status, json: { error } });
        }
        const created = {
          id: "new-1",
          tenant_id: "t1",
          created_at: at,
          ...body,
        } as Row;
        world.lists[store].push(created);
        return route.fulfill({ status: 201, json: created });
      }
      if (req.method() === "DELETE") {
        world.deletes.push(path);
        world.lists[store] = world.lists[store].filter((r) => r.id !== m[2]);
        return route.fulfill({ status: 204 });
      }
      if (world.listStatus)
        return route.fulfill({
          status: world.listStatus,
          json: { error: { code: "forbidden", message: "no" } },
        });
      return route.fulfill({
        json: { data: world.lists[store], meta: { has_more: false } },
      });
    },
  );
}
