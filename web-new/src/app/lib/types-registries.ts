// Response shapes of the unified registries API (internal/api/registries.go, ever_hosted.go,
// upstream_credentials.go, registry_reservations.go and enterprise/upstreamaccess). One resource covers
// every ecosystem: a registry is a mirror of an upstream or a hosted origin kurra stores and serves itself.

export type RegistryKind = "mirror" | "hosted";
/** `removed` is a soft delete (restorable until its retention ends); `purged` means the content is gone. */
export type RegistryState = "active" | "removed" | "purged";
/** `path`: served at <base>/<ecosystem>/<slug>/. `hostname`: served on its own host, <slug>.<base domain>. */
export type RegistryAddressing = "path" | "hostname";

export const REGISTRY_STATES: readonly RegistryState[] = [
  "active",
  "removed",
  "purged",
];

/** Every ecosystem a registry can have, in the order the pages offer them (registries.Ecosystems). */
export const REGISTRY_ECOSYSTEMS = [
  "npm",
  "pypi",
  "maven",
  "nuget",
  "go",
  "cargo",
  "rubygems",
  "composer",
  "terraform",
  "apt",
  "rpm",
  "apk",
  "docker",
  "helm",
] as const;
export type RegistryEcosystem = (typeof REGISTRY_ECOSYSTEMS)[number];

/** How a registry delivers artifact bytes: streamed through kurra, or a redirect to a presigned storage URL. */
export type DeliveryMode = "proxy" | "redirect";
/** Where a registry's delivery mode comes from. */
export type DeliverySource = "registry" | "tenant" | "default";

/** registries.Delivery: the configured mode and the mode actually used. Computed on every response, read only. */
export interface RegistryDelivery {
  mode: DeliveryMode;
  source: DeliverySource;
  effective: DeliveryMode;
  /** Why `effective` differs from `mode`. */
  reason?: string;
}

/** What the redirect delivery mode can do for one ecosystem and kind. Read only. */
export interface DeliveryCapability {
  /** False: proxy only, for the reason in `proxy_only_reason`. */
  redirect: boolean;
  proxy_only_reason?: string;
  redirectable_routes?: string[];
  always_proxied?: string[];
  warnings?: string[];
}

/** One row of GET /api/v1/delivery-capabilities. Helm appears twice: classic (path) and OCI (hostname). */
export interface DeliveryCapabilityEntry {
  ecosystem: string;
  kind: RegistryKind;
  addressing: RegistryAddressing;
  capability: DeliveryCapability;
}

/** registries.Registry. Optional fields are omitted by the server when empty. */
export interface Registry {
  id: string;
  tenant_id: string;
  ecosystem: string;
  kind: RegistryKind;
  addressing: RegistryAddressing;
  /** Immutable and never reused, even after the registry is removed. */
  slug: string;
  display_name: string;
  /** The full public host of a hostname-addressed registry. */
  hostname?: string;
  /**
   * Kind- and ecosystem-specific (PyPI attestations, Maven policies, apt/RPM/apk signing, Docker blob_fetch_mode, ...).
   * Every registry also accepts `delivery_mode` ("proxy" or "redirect"); unset inherits from the tenant.
   */
  settings: Record<string, unknown>;
  /** Mirrors only. */
  upstream_url?: string;
  /** Mirrors only: an upstream credential of this tenant. */
  upstream_credential_id?: string;
  /** How many days a removed registry stays restorable. */
  retention_days: number;
  /** Set on the default mirrors kurra creates for every tenant. */
  seed_key?: string;
  /** Hosted only. */
  strict_mode?: boolean;
  state: RegistryState;
  created_at: string;
  updated_at: string;
  /** Set while removed or purged. */
  deleted_at?: string;
  purged_at?: string;
  content_deleted_at?: string;
  /** A Docker Hub mirror with no credential (anonymous pull limit). */
  credential_recommended?: boolean;
  /** Present when the server could compute the tenant's delivery environment. */
  delivery?: RegistryDelivery;
  delivery_capability?: DeliveryCapability;
  warnings?: string[];
}

export type CredentialScheme = "basic" | "bearer" | "raw";

/** upstreamcred.Credential: metadata only, the secret is write-only and never returned. */
export interface UpstreamCredential {
  id: string;
  tenant_id: string;
  name: string;
  description?: string;
  scheme: CredentialScheme;
  username?: string;
  created_at: string;
  updated_at: string;
  /**
   * The fields below come from newer servers and are absent on older ones (feature-detect by presence, never by version).
   * When the secret was last set; a rename does not move it.
   */
  secret_rotated_at?: string;
  /** When a real upstream fetch last applied it (to the minute); absent until the first use. */
  last_used_at?: string;
  /** Every registry referencing it, in any state (removed and purged ones still block a delete). */
  registries?: CredentialRegistryRef[];
  /** How many of `registries` are active. */
  used_by_count?: number;
}

/** A registry that references a credential: its id and lifecycle state, nothing more. */
export interface CredentialRegistryRef {
  id: string;
  state: RegistryState;
}

/** The page metadata of GET .../upstream-credentials. `total` (the filtered count) only exists on newer servers. */
export interface CredentialListMeta {
  has_more?: boolean;
  next_cursor?: string;
  total?: number;
}

/** The result of POST .../upstream-credentials/{id}/verify: always a 200, `ok` says whether the upstream accepted it. */
export interface VerifyCredentialResult {
  ok: boolean;
  /** The upstream's HTTP status; absent when it was not reached. */
  status?: number;
  reachable: boolean;
  /** A fixed sentence from the server: never the secret, the URL or a raw network error. */
  message: string;
  checked_at: string;
}

/** The body of POST .../upstream-credentials. `secret` is write-only. */
export interface CreateUpstreamCredentialInput {
  name: string;
  description?: string;
  scheme: CredentialScheme;
  /** basic only. */
  username?: string;
  secret: string;
}

/** The body of PATCH .../upstream-credentials/{id}: only the fields present change; a `secret` rotates it. */
export interface UpdateUpstreamCredentialInput {
  name?: string;
  description?: string;
  scheme?: CredentialScheme;
  username?: string;
  secret?: string;
}

/** The body of POST .../registries. */
export interface CreateRegistryInput {
  ecosystem: string;
  kind: RegistryKind;
  slug: string;
  display_name?: string;
  settings?: Record<string, unknown>;
  upstream_url?: string;
  upstream_credential_id?: string;
  retention_days?: number;
}

/** The body of PATCH .../registries/{id}: only the fields present change. */
export interface UpdateRegistryInput {
  display_name?: string;
  /** Replaces the whole settings object. */
  settings?: Record<string, unknown>;
  upstream_url?: string;
  /** An empty string detaches the credential. */
  upstream_credential_id?: string;
  retention_days?: number;
  strict_mode?: boolean;
}

/** enterprise/upstreamaccess: GET .../registries/{id}/access/allowlist. */
export interface AllowlistEntry {
  cidr: string;
  upstream_id: string;
}

/** reservations.EverHosted: a name once published to a hosted registry of the tenant. Mirrors refuse to serve it. */
export interface EverHostedName {
  tenant_id: string;
  ecosystem: string;
  /** Normalised; a Maven name is groupId:artifactId. */
  name: string;
  first_published_at: string;
  first_registry_id: string;
}

/** reservations.Reservation: a name pattern only this hosted registry may publish. */
export interface Reservation {
  id: string;
  tenant_id: string;
  registry_id: string;
  ecosystem: string;
  pattern: string;
  normalized_pattern: string;
  created_at: string;
  created_by: string;
}

/** reservations.Warning: what the guardrail reports when it lets an action through. */
export interface GuardrailWarning {
  kind: "probe_unavailable" | "public_name" | "public_prefix";
  ecosystem: string;
  name: string;
  mirror_registry_ids?: string[];
  message: string;
}

/** The 201 of POST .../reservations: the reservation plus advisory warnings. */
export interface ReservationResult extends Reservation {
  warnings?: GuardrailWarning[];
}
