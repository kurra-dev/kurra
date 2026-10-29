import type {
  TenantSigningKey,
  TenantSigningKeyRegistry,
} from "../../lib/types-registries";

export type TenantKeyStatus = "active" | "expired" | "revoked";

/** A key as a table row, which needs an id: the key's type and fingerprint, which is what makes it one key. */
export type TenantKeyRow = TenantSigningKey & { id: string };

export const toRow = (key: TenantSigningKey): TenantKeyRow => ({
  ...key,
  id: `${key.key_type}/${key.fingerprint}`,
});

/** The registrations that still verify: not revoked on their registry. */
export const liveRegistrations = (
  key: Pick<TenantSigningKey, "registries">,
): TenantSigningKeyRegistry[] =>
  key.registries.filter((r) => r.revoked_at === null);

/** What names the key in the list: the first label a registry gave it, else its key id. */
export function tenantKeyName(
  key: Pick<TenantSigningKey, "registries" | "key_id">,
): string {
  return key.registries.find((r) => r.label)?.label || key.key_id;
}

/** Revoked once every registration is; expired when its own validity ended; else active. */
export function tenantKeyStatus(
  key: Pick<TenantSigningKey, "registries" | "expires_at_key">,
  now: number = Date.now(),
): TenantKeyStatus {
  if (liveRegistrations(key).length === 0) return "revoked";
  if (key.expires_at_key && new Date(key.expires_at_key).getTime() < now)
    return "expired";
  return "active";
}

const STATUS_ORDER: Record<TenantKeyStatus, number> = {
  active: 0,
  expired: 1,
  revoked: 2,
};

/** Active keys first, then expired, then revoked; each group by name. */
export function sortTenantKeys(
  keys: readonly TenantSigningKey[],
  now: number = Date.now(),
): TenantSigningKey[] {
  return [...keys].sort((a, b) => {
    const byStatus =
      STATUS_ORDER[tenantKeyStatus(a, now)] -
      STATUS_ORDER[tenantKeyStatus(b, now)];
    if (byStatus !== 0) return byStatus;
    return tenantKeyName(a).localeCompare(tenantKeyName(b));
  });
}

/**
 * Whether the search text finds the key: in its name, key id or fingerprint (spaces ignored, so a fingerprint pasted
 * in groups still matches), or in the name or slug of a registry it is on.
 */
export function matchesTenantKeyQuery(
  key: TenantSigningKey,
  q: string | undefined,
): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  const compact = needle.replace(/\s+/g, "");
  const fields = [tenantKeyName(key), key.key_id, key.fingerprint];
  return (
    fields.some(
      (v) =>
        v.toLowerCase().includes(needle) || v.toLowerCase().includes(compact),
    ) ||
    key.registries.some((r) =>
      [r.display_name, r.slug].some((v) => v.toLowerCase().includes(needle)),
    )
  );
}

/** The key a `?key=` value names: its fingerprint, compared without case or spaces. */
export function findTenantKey(
  keys: readonly TenantSigningKey[],
  fingerprint: string | undefined,
): TenantSigningKey | undefined {
  const want = (fingerprint ?? "").replace(/\s+/g, "").toUpperCase();
  if (!want) return undefined;
  return keys.find((k) => k.fingerprint.toUpperCase() === want);
}
