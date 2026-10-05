// Pure rules for the personal token form: which permissions a token may be given, the starting points, and what
// happens to a selection when registries are chosen.
import type { PermissionInfo } from "../../lib/types-roles";

export type PresetId = "pull" | "publish" | "none";

export const DEFAULT_PRESET: PresetId = "pull";

/** Installing or pulling: every `<ecosystem>:pull` key, and Helm's read key. */
const isPull = (p: PermissionInfo) =>
  p.registry_scoped === true &&
  (p.key.endsWith(":pull") || p.key === "helm:read");

// The action part of a registry permission that puts something into a registry.
const PUBLISH_ACTIONS: ReadonlySet<string> = new Set([
  "publish",
  "push",
  "write",
  "unpublish",
]);

const isPublish = (p: PermissionInfo) =>
  p.registry_scoped === true &&
  PUBLISH_ACTIONS.has(p.key.split(":").pop() ?? "");

/**
 * What a token can be given: what the person holds themselves and, once registries are chosen, only permissions that
 * act on a single registry. The server enforces both; the form never offers what it would refuse.
 */
export function grantable(
  catalog: readonly PermissionInfo[],
  held: ReadonlySet<string>,
  registryLimited: boolean,
): PermissionInfo[] {
  return catalog.filter(
    (p) => held.has(p.key) && (!registryLimited || p.registry_scoped === true),
  );
}

/** The permissions a starting point selects, out of those the person holds. */
export function presetKeys(
  id: PresetId,
  catalog: readonly PermissionInfo[],
  held: ReadonlySet<string>,
): Set<string> {
  const mine = grantable(catalog, held, false);
  switch (id) {
    case "pull":
      return new Set(mine.filter(isPull).map((p) => p.key));
    case "publish":
      return new Set(
        mine.filter((p) => isPull(p) || isPublish(p)).map((p) => p.key),
      );
    case "none":
      return new Set();
  }
}

/** Splits a selection into what the offered permissions still allow and what they don't. */
export function reconcile(
  selected: ReadonlySet<string>,
  offered: readonly PermissionInfo[],
): { kept: string[]; dropped: string[] } {
  const allowed = new Set(offered.map((p) => p.key));
  const kept: string[] = [];
  const dropped: string[] = [];
  for (const key of [...selected].sort()) {
    (allowed.has(key) ? kept : dropped).push(key);
  }
  return { kept, dropped };
}
