// Fixtures for the Object storage page: the tenant's bucket (read, set, delete) and its connection test. State changes are applied
// to the world as the server would: a PUT stores the configuration without the secret. Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

const at = "2026-03-01T10:00:00Z";

export const SECRET = "wJalrXUtnFEMI-s3cr3t-value";

export const adminMe = {
  ...me,
  permissions: [
    ...adminPermissions,
    "bucket:read",
    "bucket:write",
    "bucket:test",
  ],
};

/** Can read the configuration, change nothing. */
export const readerMe = {
  ...me,
  role: "auditor",
  permissions: [...adminPermissions, "bucket:read"],
};

export const noBucketAccessMe = { ...me, role: "member" };

const TRUST = JSON.stringify(
  {
    Version: "2012-10-17",
    Statement: [
      {
        Effect: "Allow",
        Principal: { AWS: "arn:aws:iam::210987654321:root" },
        Action: "sts:AssumeRole",
      },
    ],
  },
  null,
  2,
);

const BUCKET_POLICY = JSON.stringify(
  {
    Version: "2012-10-17",
    Statement: [
      {
        Sid: "KurraListBucket",
        Effect: "Allow",
        Principal: { AWS: "arn:aws:iam::123456789012:role/kurra" },
        Action: ["s3:ListBucket"],
        Resource: "arn:aws:s3:::acme-kurra",
      },
    ],
  },
  null,
  2,
);

export interface Bucket {
  tenant_id: string;
  bucket: string;
  region: string;
  auth_mode: "assume_role" | "static";
  endpoint?: string;
  public_endpoint?: string;
  force_path_style?: boolean;
  role_arn?: string;
  external_id?: string;
  access_key_id?: string;
  created_at: string;
  trust_policy?: string;
  bucket_policy?: string;
  can_presign: boolean;
  has_content: boolean;
}

export const assumeRoleBucket = (over: Partial<Bucket> = {}): Bucket => ({
  tenant_id: "t1",
  bucket: "acme-kurra",
  region: "eu-west-1",
  auth_mode: "assume_role",
  role_arn: "arn:aws:iam::123456789012:role/kurra",
  external_id: "ext-1",
  created_at: at,
  trust_policy: TRUST,
  bucket_policy: BUCKET_POLICY,
  can_presign: true,
  has_content: false,
  ...over,
});

export const staticBucket = (over: Partial<Bucket> = {}): Bucket => ({
  tenant_id: "t1",
  bucket: "acme-kurra",
  region: "us-east-1",
  auth_mode: "static",
  endpoint: "https://s3.example.com",
  force_path_style: true,
  access_key_id: "AKIAEXAMPLE",
  created_at: at,
  can_presign: true,
  has_content: false,
  ...over,
});

export interface ConnectionTest {
  ok: boolean;
  reason?: string;
  can_presign: boolean;
  public_endpoint: {
    status: string;
    host?: string;
    message: string;
    probe_url?: string;
    probe_expires_at?: string;
    curl_command?: string;
  };
}

export const passingTest = (): ConnectionTest => ({
  ok: true,
  can_presign: true,
  public_endpoint: {
    status: "signed",
    host: "storage.example.com",
    message:
      "Kurra signed a test URL for storage.example.com but did not fetch it: the network between clients and storage is not something Kurra can judge. Run the curl command from a client network; 200 means clients can download directly from the storage medium.",
    probe_url: "https://storage.example.com/acme-kurra/probe?X-Amz-Signature=abc",
    probe_expires_at: new Date(Date.now() + 5 * 60_000).toISOString(),
    curl_command:
      "curl -sS -o /dev/null -w '%{http_code}\\n' 'https://storage.example.com/acme-kurra/probe?X-Amz-Signature=abc'",
  },
});

export interface StorageWorld {
  /** The saved configuration; null answers 404 `bucket_not_configured`. */
  bucket: Bucket | null;
  /** The answer to the next PUT instead of saving. */
  putError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
  test: ConnectionTest;
  puts: Record<string, unknown>[];
  tests: number;
  deletes: number;
}

export const newStorageWorld = (
  init: Partial<StorageWorld> = {},
): StorageWorld => ({
  bucket: null,
  test: passingTest(),
  puts: [],
  tests: 0,
  deletes: 0,
  ...init,
});

export async function mockStorage(
  page: Page,
  world: StorageWorld,
  options: { me?: unknown } = {},
) {
  await mockShell(page, { me: options.me ?? adminMe });
  await page.route(
    (url) => /^\/api\/v1\/tenants\/t1\/bucket(\/test-connection)?$/.test(url.pathname),
    (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const method = req.method();
      if (path.endsWith("/test-connection")) {
        world.tests++;
        return route.fulfill({ json: world.test });
      }
      if (method === "PUT") {
        const body = req.postDataJSON() as Record<string, unknown>;
        world.puts.push(body);
        if (world.putError) {
          const { status, ...error } = world.putError;
          return route.fulfill({ status, json: { error } });
        }
        // The answer is the configuration, never the secret.
        const { secret_access_key: secret, ...rest } = body;
        void secret;
        const saved =
          body.auth_mode === "static"
            ? staticBucket(rest as Partial<Bucket>)
            : assumeRoleBucket(rest as Partial<Bucket>);
        saved.has_content = world.bucket?.has_content ?? false;
        world.bucket = saved;
        return route.fulfill({ json: saved });
      }
      if (method === "DELETE") {
        world.deletes++;
        world.bucket = null;
        return route.fulfill({ status: 204 });
      }
      return world.bucket
        ? route.fulfill({ json: world.bucket })
        : route.fulfill({
          status: 404,
          json: {
            error: {
              code: "bucket_not_configured",
              message: "no storage configured",
            },
          },
        });
    },
  );
}
