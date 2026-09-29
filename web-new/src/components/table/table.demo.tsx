import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { CountBadge } from "@/components/count-badge";
import { CopyControl } from "@/components/copy-control";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { EcosystemTile, type Ecosystem } from "@/components/ecosystem-tile";
import { InlineEdit } from "@/components/inline-edit";
import { VerdictPill, type Verdict } from "@/components/verdict-pill";

import type { TableColumn } from "./index";

export type PackageRow = {
  id: string;
  name: string;
  version: string;
  verdict: Verdict;
  reason?: string;
  ecosystem: Ecosystem;
  upstream: string;
  fetched: string;
  digest: string;
  size: number | null;
  license: string;
};

const VERDICT_LABEL: Record<Verdict, string> = {
  allowed: "Allowed",
  quarantined: "Quarantined",
  blocked: "Blocked",
  scanning: "Scanning",
};

export const PACKAGES: PackageRow[] = [
  {
    id: "lodash-es@4.17.22",
    name: "lodash-es",
    version: "4.17.22",
    verdict: "quarantined",
    reason: "flagged by typosquat heuristic, awaiting review",
    ecosystem: "npm",
    upstream: "npmjs",
    fetched: "2h ago",
    digest:
      "sha256:9f2c41d07a3be5c6d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5ce41a",
    size: 1_433_600,
    license: "MIT",
  },
  {
    id: "requests@2.32.3",
    name: "requests",
    version: "2.32.3",
    verdict: "allowed",
    ecosystem: "pypi",
    upstream: "pypi",
    fetched: "5m ago",
    digest:
      "sha256:1c7ab2d07a3be5c6d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5c03fd",
    size: 131_072,
    license: "Apache-2.0",
  },
  {
    id: "log4j-core@2.14.1",
    name: "log4j-core",
    version: "2.14.1",
    verdict: "blocked",
    reason: "GHSA-jfh8-c2jp-5v3q critical, fixed in 2.17.1",
    ecosystem: "maven",
    upstream: "maven-central",
    fetched: "1d ago",
    digest:
      "sha256:77d20a5be1f0c9a3d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5cb8c4",
    size: 1_782_579,
    license: "Apache-2.0",
  },
  {
    id: "golang.org/x/net@v0.29.0",
    name: "golang.org/x/net",
    version: "v0.29.0",
    verdict: "scanning",
    ecosystem: "go",
    upstream: "proxy.golang.org",
    fetched: "3d ago",
    digest:
      "sha256:5be1f0a7c3d2e9f60a1b2c3d4e5f60718293a4b5c6d7e8f9a0b1c2d3e4f5c9a3",
    size: null,
    license: "BSD-3-Clause",
  },
];

export function packageRows(count: number): PackageRow[] {
  return Array.from({ length: count }, (_, i) => {
    const base = PACKAGES[i % PACKAGES.length] as PackageRow;
    return {
      ...base,
      id: `${base.id}#${i}`,
      name: i < PACKAGES.length ? base.name : `${base.name}-${i}`,
    };
  });
}

const sizeText = (n: number | null) =>
  n === null
    ? null
    : n >= 1_048_576
      ? `${(n / 1_048_576).toFixed(1)} MB`
      : `${Math.round(n / 1024)} KB`;

function RowActions({ name }: { name: string }) {
  return (
    <DropdownMenu>
      <DropdownMenuRowActionsTrigger rowName={name} />
      <DropdownMenuContent align="end">
        <DropdownMenuItem>Approve version</DropdownMenuItem>
        <DropdownMenuItem>Block version</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export const packageColumns: TableColumn<PackageRow>[] = [
  {
    id: "verdict",
    header: "Verdict",
    kind: "status",
    priority: 1,
    statusLabel: (r) => VERDICT_LABEL[r.verdict],
    cell: (r) => <VerdictPill variant="glyph" verdict={r.verdict} />,
  },
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => (
      <span className="flex min-w-0 items-baseline gap-2 text-mono">
        <span className="truncate">{r.name}</span>
        <span className="shrink-0 text-fg-muted">{r.version}</span>
      </span>
    ),
  },
  {
    id: "ecosystem",
    header: "Ecosystem",
    priority: 2,
    width: 88,
    cell: (r) => <EcosystemTile variant="glyph" ecosystem={r.ecosystem} />,
  },
  {
    id: "upstream",
    header: "Upstream",
    priority: 2,
    sortable: true,
    width: 140,
    cell: (r) => r.upstream,
  },
  {
    id: "fetched",
    header: "Last fetched",
    priority: 2,
    sortable: true,
    width: 96,
    cell: (r) => r.fetched,
  },
  {
    id: "digest",
    header: "Digest",
    priority: 3,
    width: 160,
    mono: true,
    truncate: "middle",
    cell: (r) => r.digest,
  },
  {
    id: "size",
    header: "Size",
    kind: "numeric",
    priority: 3,
    width: 80,
    cell: (r) => sizeText(r.size),
  },
  {
    id: "license",
    header: "License",
    priority: 3,
    hiddenByDefault: true,
    width: 110,
    cell: (r) => r.license,
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <RowActions name={`${r.name} ${r.version}`} />,
  },
];

export function PackageFacts({ row }: { row: PackageRow }) {
  return (
    <dl className="m-0 grid grid-cols-3 gap-3">
      <div>
        <dt className="text-small-strong text-fg-muted">Digest</dt>
        <dd className="m-0 text-mono">{row.digest.slice(0, 19)}</dd>
      </div>
      <div>
        <dt className="text-small-strong text-fg-muted">Size</dt>
        <dd className="m-0 text-mono">{sizeText(row.size) ?? "–"}</dd>
      </div>
      <div>
        <dt className="text-small-strong text-fg-muted">License</dt>
        <dd className="m-0 text-mono">{row.license}</dd>
      </div>
    </dl>
  );
}

export const packageLabel = (r: PackageRow) => `${r.name} ${r.version}`;

// Upstreams (registry).
export type UpstreamRow = {
  id: string;
  name: string;
  health: "allowed" | "quarantined" | "blocked";
  ecosystem: Ecosystem;
  url: string;
  credential: string;
  lastSuccess: string;
  cached: number;
  kind: string;
};

export const UPSTREAMS: UpstreamRow[] = [
  {
    id: "u1",
    name: "npmjs",
    health: "allowed",
    ecosystem: "npm",
    url: "https://registry.npmjs.org",
    credential: "npm-read",
    lastSuccess: "1m ago",
    cached: 48_213,
    kind: "Mirror",
  },
  {
    id: "u2",
    name: "pypi",
    health: "allowed",
    ecosystem: "pypi",
    url: "https://pypi.org/simple",
    credential: "pypi-read",
    lastSuccess: "3m ago",
    cached: 12_044,
    kind: "Mirror",
  },
  {
    id: "u3",
    name: "maven-central",
    health: "blocked",
    ecosystem: "maven",
    url: "https://repo.maven.apache.org/maven2",
    credential: "",
    lastSuccess: "2d ago",
    cached: 9_871,
    kind: "Published",
  },
];

const HEALTH_LABEL = {
  allowed: "Healthy",
  quarantined: "Degraded",
  blocked: "Unreachable",
} as const;

export const upstreamColumns: TableColumn<UpstreamRow>[] = [
  {
    id: "health",
    header: "Health",
    kind: "status",
    priority: 1,
    statusLabel: (r) => HEALTH_LABEL[r.health],
    cell: (r) => <VerdictPill variant="glyph" verdict={r.health} />,
  },
  {
    id: "name",
    header: "Name",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  {
    id: "ecosystem",
    header: "Ecosystem",
    priority: 2,
    width: 88,
    cell: (r) => <EcosystemTile variant="glyph" ecosystem={r.ecosystem} />,
  },
  {
    id: "url",
    header: "URL",
    priority: 2,
    mono: true,
    truncate: "middle",
    cell: (r) => r.url,
  },
  {
    id: "credential",
    header: "Credential",
    priority: 2,
    cell: (r) => r.credential,
  },
  {
    id: "success",
    header: "Last success",
    priority: 3,
    width: 110,
    cell: (r) => r.lastSuccess,
  },
  {
    id: "cached",
    header: "Cached packages",
    kind: "numeric",
    priority: 3,
    width: 120,
    cell: (r) => r.cached,
  },
  {
    id: "kind",
    header: "Kind",
    priority: 3,
    width: 90,
    cell: (r) => r.kind,
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <RowActions name={r.name} />,
  },
];

// Tokens (never a secret: the prefix only, in mono).
export type TokenRow = {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  expires: string;
  lastUsed: string;
  created: string;
  createdBy: string;
};

export const TOKENS: TokenRow[] = [
  {
    id: "t1",
    name: "ci-deploy",
    prefix: "kt_9f2c",
    scopes: ["registry:read", "registry:write"],
    expires: "in 30 days",
    lastUsed: "4m ago",
    created: "2026-08-01",
    createdBy: "dana",
  },
  {
    id: "t2",
    name: "audit-export",
    prefix: "kt_71ab",
    scopes: ["compliance:read"],
    expires: "in 6 days",
    lastUsed: "9d ago",
    created: "2026-07-14",
    createdBy: "ravi",
  },
];

export const tokenColumns: TableColumn<TokenRow>[] = [
  {
    id: "name",
    header: "Name",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  {
    id: "prefix",
    header: "Prefix",
    priority: 1,
    mono: true,
    width: 110,
    cell: (r) => r.prefix,
  },
  {
    id: "scopes",
    header: "Scopes",
    priority: 2,
    cell: (r) => (
      <span className="flex min-w-0 gap-1">
        {r.scopes.map((s) => {
          const [ns = "", perm = ""] = s.split(":");
          return (
            <Chip key={s} variant="scoped" label={ns} mono>
              {perm}
            </Chip>
          );
        })}
      </span>
    ),
  },
  {
    id: "expires",
    header: "Expires",
    priority: 2,
    width: 110,
    cell: (r) => r.expires,
  },
  {
    id: "used",
    header: "Last used",
    priority: 2,
    width: 110,
    cell: (r) => r.lastUsed,
  },
  {
    id: "created",
    header: "Created",
    priority: 3,
    width: 110,
    cell: (r) => r.created,
  },
  {
    id: "by",
    header: "Created by",
    priority: 3,
    width: 110,
    cell: (r) => r.createdBy,
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <RowActions name={r.name} />,
  },
];

// Credentials, Members, Tenants, Governance, Activity.
export type MemberRow = {
  id: string;
  name: string;
  email: string;
  role: string;
  joined: string;
};
export const MEMBERS: MemberRow[] = [
  {
    id: "m1",
    name: "Dana Whitfield",
    email: "dana@example.com",
    role: "Owner",
    joined: "2025-11-02",
  },
  {
    id: "m2",
    name: "Ravi Patel",
    email: "ravi@example.com",
    role: "Reviewer",
    joined: "2026-01-19",
  },
  {
    id: "m3",
    name: "Mei Tanaka",
    email: "mei@example.com",
    role: "Viewer",
    joined: "2026-05-30",
  },
];
export const memberColumns: TableColumn<MemberRow>[] = [
  {
    id: "name",
    header: "Member",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  { id: "email", header: "Email", priority: 2, cell: (r) => r.email },
  {
    id: "role",
    header: "Role",
    priority: 2,
    width: 110,
    sortable: true,
    cell: (r) => r.role,
  },
  {
    id: "joined",
    header: "Joined",
    priority: 3,
    width: 120,
    cell: (r) => r.joined,
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <RowActions name={r.name} />,
  },
];

export type CredentialRow = {
  id: string;
  name: string;
  upstream: string;
  state: "allowed" | "blocked";
  rotated: string;
  usedBy: number;
};
export const CREDENTIALS: CredentialRow[] = [
  {
    id: "c1",
    name: "npm-read",
    upstream: "npmjs",
    state: "allowed",
    rotated: "12d ago",
    usedBy: 3,
  },
  {
    id: "c2",
    name: "pypi-read",
    upstream: "pypi",
    state: "blocked",
    rotated: "190d ago",
    usedBy: 1,
  },
];
export const credentialColumns: TableColumn<CredentialRow>[] = [
  {
    id: "state",
    header: "Status",
    kind: "status",
    priority: 1,
    statusLabel: (r) => (r.state === "allowed" ? "Valid" : "Expired"),
    cell: (r) => <VerdictPill variant="glyph" verdict={r.state} />,
  },
  {
    id: "name",
    header: "Credential",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  { id: "upstream", header: "Upstream", priority: 2, cell: (r) => r.upstream },
  {
    id: "rotated",
    header: "Last rotated",
    priority: 2,
    width: 120,
    cell: (r) => r.rotated,
  },
  {
    id: "used",
    header: "Used by",
    kind: "numeric",
    priority: 3,
    width: 90,
    cell: (r) => r.usedBy,
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <RowActions name={r.name} />,
  },
];

export type TenantRow = {
  id: string;
  name: string;
  members: number;
  upstreams: number;
};
export const TENANTS: TenantRow[] = [
  { id: "tn1", name: "platform-team", members: 12, upstreams: 4 },
  { id: "tn2", name: "data-science", members: 5, upstreams: 2 },
];
export function tenantColumns(): TableColumn<TenantRow>[] {
  return [
    {
      id: "name",
      header: "Tenant",
      priority: 1,
      identity: true,
      cell: (r) => <InlineEdit label="tenant name" defaultValue={r.name} />,
    },
    {
      id: "members",
      header: "Members",
      kind: "numeric",
      priority: 2,
      width: 100,
      cell: (r) => r.members,
    },
    {
      id: "upstreams",
      header: "Upstreams",
      kind: "numeric",
      priority: 2,
      width: 100,
      cell: (r) => r.upstreams,
    },
    {
      id: "actions",
      header: "Actions",
      kind: "actions",
      priority: 1,
      cell: (r) => <RowActions name={r.name} />,
    },
  ];
}

export type ReviewRow = PackageRow & { requested: string };
export const REVIEWS: ReviewRow[] = PACKAGES.filter(
  (p) => p.verdict !== "allowed",
).map((p) => ({ ...p, requested: "today" }));

export type ActivityRow = {
  id: string;
  result: "allowed" | "blocked";
  action: string;
  at: string;
  actor: string;
  object: string;
  ip: string;
};
export const ACTIVITY: ActivityRow[] = [
  {
    id: "a1",
    result: "allowed",
    action: "Approved version",
    at: "2026-09-29T10:14:07Z",
    actor: "dana",
    object: "lodash-es 4.17.22",
    ip: "203.0.113.7",
  },
  {
    id: "a2",
    result: "blocked",
    action: "Blocked version",
    at: "2026-09-29T09:58:31Z",
    actor: "ravi",
    object: "log4j-core 2.14.1",
    ip: "198.51.100.23",
  },
];
export const activityColumns: TableColumn<ActivityRow>[] = [
  {
    id: "result",
    header: "Result",
    kind: "status",
    priority: 1,
    statusLabel: (r) => (r.result === "allowed" ? "Succeeded" : "Denied"),
    cell: (r) => <VerdictPill variant="glyph" verdict={r.result} />,
  },
  {
    id: "action",
    header: "Action",
    priority: 1,
    identity: true,
    cell: (r) => r.action,
  },
  {
    id: "at",
    header: "Timestamp",
    priority: 1,
    mono: true,
    width: 190,
    cell: (r) => r.at.replace("T", " "),
  },
  {
    id: "actor",
    header: "Actor",
    priority: 2,
    width: 110,
    cell: (r) => r.actor,
  },
  { id: "object", header: "Object", priority: 2, cell: (r) => r.object },
  {
    id: "ip",
    header: "IP address",
    priority: 3,
    mono: true,
    width: 130,
    cell: (r) => r.ip,
  },
];

// Usage: the only table that carries a sparkline, so comfortable density (E-02).
export type UsageRow = {
  id: string;
  upstream: string;
  requests: number;
  trend: number[];
};
export const USAGE: UsageRow[] = [
  {
    id: "us1",
    upstream: "npmjs",
    requests: 182_004,
    trend: [4, 6, 5, 8, 9, 7, 10],
  },
  {
    id: "us2",
    upstream: "pypi",
    requests: 61_300,
    trend: [3, 3, 4, 2, 5, 4, 6],
  },
];
export const usageColumns: TableColumn<UsageRow>[] = [
  {
    id: "upstream",
    header: "Upstream",
    priority: 1,
    identity: true,
    cell: (r) => r.upstream,
  },
  {
    id: "requests",
    header: "Requests",
    kind: "numeric",
    priority: 1,
    width: 110,
    cell: (r) => r.requests,
  },
  {
    id: "trend",
    header: "Last 7 days",
    priority: 2,
    sparkline: true,
    width: 120,
    cell: (r) => (
      <svg
        width="96"
        height="24"
        viewBox="0 0 96 24"
        aria-hidden="true"
        className="text-brand"
      >
        <polyline
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
          points={r.trend.map((v, i) => `${i * 16},${24 - v * 2}`).join(" ")}
        />
      </svg>
    ),
  },
];

export function Counted({
  children,
  count,
}: {
  children: ReactNode;
  count: number;
}) {
  return (
    <span className="inline-flex items-center gap-2">
      {children}
      <CountBadge count={count} />
    </span>
  );
}

export function TokenPrefix({
  prefix,
  name,
}: {
  prefix: string;
  name: string;
}) {
  return (
    <span className="inline-flex items-center gap-1 text-mono">
      {prefix}
      <CopyControl value={prefix} noun={`${name} prefix`} />
    </span>
  );
}

export function useSelection(initial: readonly string[] = []) {
  return useState<readonly string[]>(initial);
}
