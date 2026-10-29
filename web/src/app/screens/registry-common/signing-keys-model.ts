import { APP_BASE } from "../../lib/paths";
import type {
  Registry,
  SigningKey,
  SigningKeyType,
} from "../../lib/types-registries";

/** Mirrors of these ecosystems check what their upstream publishes against keys the tenant registers. */
const MIRROR_KEY_ECOSYSTEMS: ReadonlySet<string> = new Set([
  "apt",
  "rpm",
  "apk",
  "maven",
  "helm",
  "docker",
]);

/**
 * Whether the registry can hold signing keys: any hosted registry (the keys verify what is uploaded to it), or a
 * mirror of an ecosystem whose upstream publishes no key list of its own (internal/api/registry_signing_keys.go).
 */
export function signingKeysApply(
  registry: Pick<Registry, "kind" | "ecosystem">,
): boolean {
  return (
    registry.kind === "hosted" || MIRROR_KEY_ECOSYSTEMS.has(registry.ecosystem)
  );
}

/**
 * The kinds of key the registry takes, the one to offer first at the front. An apk registry signs with RSA keys named
 * by file, a docker mirror checks cosign keys and Notation certificates, a helm mirror of an OCI registry takes those
 * as well as OpenPGP, and every other registry takes OpenPGP keys only.
 */
export function signingKeyTypesFor(
  registry: Pick<Registry, "kind" | "ecosystem" | "addressing">,
): SigningKeyType[] {
  if (registry.ecosystem === "apk") return ["rsa"];
  if (registry.kind === "mirror") {
    if (registry.ecosystem === "docker") return ["cosign", "notation"];
    if (registry.ecosystem === "helm" && registry.addressing === "hostname")
      return ["openpgp", "cosign", "notation"];
  }
  return ["openpgp"];
}

const norm = (v: string | undefined) =>
  (v ?? "").replace(/\s+/g, "").toUpperCase();

/**
 * The registered key a verified file names. A file records the key as the server saw it: the full fingerprint, the
 * 16-digit key id, or (for an apk key) the key's name, so all three are tried. An id shorter than 16 digits is
 * never matched against the end of a fingerprint.
 */
export function findSigningKey(
  keys: readonly SigningKey[],
  id: string | undefined,
): SigningKey | undefined {
  const want = norm(id);
  if (!want) return undefined;
  return keys.find((k) => {
    const fingerprint = norm(k.fingerprint);
    return (
      fingerprint === want ||
      norm(k.key_id) === want ||
      norm(k.label) === want ||
      (want.length >= 16 && fingerprint.endsWith(want))
    );
  });
}

/** Active keys first, then the revoked ones, each group newest first. */
export function sortSigningKeys(keys: readonly SigningKey[]): SigningKey[] {
  return [...keys].sort((a, b) => {
    const revoked =
      Number(a.revoked_at !== null) - Number(b.revoked_at !== null);
    return revoked !== 0 ? revoked : b.added_at.localeCompare(a.added_at);
  });
}

/** What names the key in a list: its label, else its key id. */
export const signingKeyName = (k: Pick<SigningKey, "label" | "key_id">) =>
  k.label || k.key_id;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * The registry a stored file belongs to, from the front of its storage key (a registry's objects live under its id).
 * Undefined when the key does not begin with one.
 */
export function registryIdOfStorageKey(
  storageKey: string | undefined,
): string | undefined {
  const first = storageKey?.split("/")[0];
  return first && UUID.test(first) ? first : undefined;
}

/** Where one registry's signing keys are managed, with one of its keys marked: its Edit page, which has them below its form. */
export const registryKeysUrl = (
  kind: Registry["kind"],
  registryId: string,
  keyId?: string,
) => {
  const id = encodeURIComponent(registryId);
  const key = keyId ? `&key=${encodeURIComponent(keyId)}` : "";
  const list = kind === "hosted" ? "hosted" : "mirrors";
  return `${APP_BASE}/registry/${list}?edit=${id}${key}`;
};

/** A hosted registry's signing keys, on its Edit page, with one of its keys marked. */
export const hostedKeyUrl = (registryId: string, keyId: string) =>
  registryKeysUrl("hosted", registryId, keyId);
