// Shapes of the unified registries API (internal/api/registries.go, ever_hosted.go, upstream_credentials.go,
// registry_reservations.go and enterprise/upstreamaccess), from the generated schema. One resource covers every
// ecosystem: a registry is a mirror of an upstream or a hosted origin kurra stores and serves itself.
import { allOf, type Schema } from "./api-types";
import type { Body } from "./request-body";

/** registries.Registry. Optional fields are omitted by the server when empty. */
export type Registry = Schema<"Registry">;

export type RegistryKind = Registry["kind"];
/** `removed` is a soft delete (restorable until its retention ends); `purged` means the content is gone. */
export type RegistryState = Registry["state"];
/** `path`: served at <base>/<ecosystem>/<slug>/. `hostname`: served on its own host, <slug>.<base domain>. */
export type RegistryAddressing = Registry["addressing"];

export const REGISTRY_STATES = allOf<RegistryState>()([
  "active",
  "removed",
  "purged",
]);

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
  "homebrew",
] as const;
export type RegistryEcosystem = (typeof REGISTRY_ECOSYSTEMS)[number];

/**
 * How a registry delivers artifact bytes: streamed through kurra, or a redirect to a presigned storage URL. The spec
 * types the delivery fields as plain strings, so this is the console's own vocabulary for them.
 */
export type DeliveryMode = "proxy" | "redirect";
/** Where a registry's delivery mode comes from (plain string in the spec). */
export type DeliverySource = "registry" | "tenant" | "default";

/** registries.Delivery: the configured mode and the mode actually used. Computed on every response, read only. */
export type RegistryDelivery = Schema<"RegistryDelivery">;

/** What the redirect delivery mode can do for one ecosystem and kind. Read only. */
export type DeliveryCapability = Schema<"DeliveryCapability">;

/** One row of GET /api/v1/delivery-capabilities. Helm appears twice: classic (path) and OCI (hostname). */
export type DeliveryCapabilityEntry = Schema<"DeliveryCapabilityEntry">;

/** GET /api/v1/discovery: the registry base domain (empty when the deployment has none) and the scheme clients use for it. */
export type Discovery = Schema<"Discovery">;

/** GET /api/v1/tenants/{id}/registry-hostnames/challenge: the TXT record that shows which tenant claims a custom hostname. */
export type HostnameChallenge = Schema<"HostnameChallenge">;

/** The credential schemes the console offers; the spec types `scheme` as a plain string. */
export type CredentialScheme = "basic" | "bearer" | "raw";

/** upstreamcred.Credential: metadata only, the secret is write-only and never returned. */
export type UpstreamCredential = Schema<"UpstreamCredential">;

/** A registry that references a credential: its id and lifecycle state, nothing more. */
export type CredentialRegistryRef = Schema<"UpstreamCredentialRegistryRef">;

/** The page metadata of GET .../upstream-credentials. */
export type CredentialListMeta = Schema<"UpstreamCredentialListMeta">;

/** The result of POST .../upstream-credentials/{id}/verify: always a 200, `ok` says whether the upstream accepted it. */
export type VerifyCredentialResult = Schema<"VerifyUpstreamCredentialResponse">;

/** The body of POST .../upstream-credentials. `secret` is write-only. */
export type CreateUpstreamCredentialInput = Body<
  Schema<"CreateUpstreamCredentialRequest">,
  "name" | "scheme" | "secret" | "allowed_upstreams"
> & { scheme: CredentialScheme };

/** The body of PATCH .../upstream-credentials/{id}: only the fields present change; a `secret` rotates it. */
export type UpdateUpstreamCredentialInput = Body<
  Schema<"UpdateUpstreamCredentialRequest">
> & { scheme?: CredentialScheme };

/**
 * The body of POST .../registries. `slug` is required unless `hostname` is given, which derives it; the server checks that,
 * the type cannot say it.
 */
export type CreateRegistryInput = Body<
  Schema<"CreateRegistryRequest">,
  "ecosystem" | "kind"
> & { kind: RegistryKind };

/** The body of PATCH .../registries/{id}: only the fields present change. */
export type UpdateRegistryInput = Body<Schema<"UpdateRegistryRequest">>;

/** enterprise/upstreamaccess: GET .../registries/{id}/access/allowlist. */
export type AllowlistEntry = Schema<"UpstreamAllowlistEntry">;

/** reservations.EverHosted: a name once published to a hosted registry of the tenant. Mirrors refuse to serve it. */
export type EverHostedName = Schema<"EverHosted">;

/** reservations.Reservation: a name pattern only this hosted registry may publish. */
export type Reservation = Schema<"Reservation">;

/** signingkeys.Key: a public key registered on a registry. The server never holds a private key. */
export type SigningKey = Schema<"RegistrySigningKey">;

/** The kinds of key a registry can take; see `signingKeyTypesFor`. */
export type SigningKeyType = NonNullable<
  Schema<"AddSigningKeyRequest">["key_type"]
>;

/** One public key as the tenant holds it: the same fingerprint on several registries is one entry listing them. */
export type TenantSigningKey = Schema<"TenantSigningKey">;

/** One registry a `TenantSigningKey` is registered on, with the id of its row there (the one to revoke). */
export type TenantSigningKeyRegistry = Schema<"TenantSigningKeyRegistry">;

/** The 201 of POST .../signing-keys: the keys added plus advisory warnings. */
export interface AddSigningKeyResult {
  data: SigningKey[];
  warnings?: string[];
}

/** reservations.Warning: what the guardrail reports when it lets an action through. */
export type GuardrailWarning = Schema<"GuardrailWarning">;

/** The 201 of POST .../reservations: the reservation plus advisory warnings. */
export type ReservationResult = Schema<"ReservationResult">;
