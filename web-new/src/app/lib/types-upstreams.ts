// Response shapes of the tenant upstream endpoints (internal/api/admin.go: upstreams, apt-upstreams,
// composer-upstreams, rpm-upstreams) and of GET .../credentials, copied from web/src/lib/types.ts.

/** The five ecosystems a tenant configures upstream rows for; every other ecosystem has one fixed public registry. */
export type UpstreamEcosystem = "docker" | "helm" | "apt" | "composer" | "rpm";

export const UPSTREAM_ECOSYSTEMS: readonly UpstreamEcosystem[] = [
  "docker",
  "helm",
  "apt",
  "composer",
  "rpm",
];

/** Composer and RPM rows: a mirror pulls through `upstream_base`, a published one is self-hosted (enterprise). */
export type SlugUpstreamKind = "mirror" | "published";

export type UpstreamHealthStatus = "ok" | "degraded" | "down" | "unknown";

/** A rolling success/failure rate from real traffic (never a probe); only docker and helm mirrors carry it. */
export interface UpstreamHealth {
  status: UpstreamHealthStatus;
  successes: number;
  failures: number;
  window_secs: number;
}

/** GET .../upstreams: hostname-addressed docker and helm mirrors. */
export interface OciUpstream {
  id: string;
  tenant_id: string;
  name: string;
  hostname: string;
  upstream_host: string;
  ecosystem: "docker" | "helm";
  created_at: string;
  health?: UpstreamHealth;
}

/** GET .../apt-upstreams, .../composer-upstreams and .../rpm-upstreams: slug-addressed (`kind` absent on apt). */
export interface SlugUpstream {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  upstream_base: string;
  kind?: SlugUpstreamKind;
  created_at: string;
}

export type CredentialScheme = "bearer" | "basic" | "raw";

/** GET .../credentials (the secret is write-only and never returned). */
export interface UpstreamCredential {
  id: string;
  tenant_id: string;
  ecosystem: string;
  /** Present for docker, helm, apt, composer and rpm; absent for a fixed-upstream ecosystem. */
  upstream_id?: string;
  scheme: CredentialScheme;
  username?: string;
  created_at: string;
}

/** One row of the page, whichever store it came from. */
export interface UpstreamRow {
  id: string;
  ecosystem: UpstreamEcosystem;
  name: string;
  /** Docker/helm: the hostname clients connect to. Apt/composer/rpm: the per-tenant slug in the path. */
  address: string;
  kind: SlugUpstreamKind;
  /** Docker/helm: `upstream_host`. Others: `upstream_base` (empty for a published row). */
  target: string;
  created_at: string;
  health?: UpstreamHealth;
}

/** The create bodies, one per store. */
export type CreateUpstreamInput =
  | {
      ecosystem: "docker" | "helm";
      name: string;
      hostname: string;
      upstream_host: string;
    }
  | { ecosystem: "apt"; name: string; slug: string; upstream_base: string }
  | {
      ecosystem: "composer" | "rpm";
      name: string;
      slug: string;
      upstream_base: string;
      kind: SlugUpstreamKind;
    };
