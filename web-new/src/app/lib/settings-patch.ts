// What changed between two copies of the organization's settings map, as the body of PATCH
// /organizations/{o}/settings: a key whose value changed or is new carries its value, a key that is gone carries null
// (the server removes it), and a key that did not change is left out, so a writer never touches keys it does not own.
import type { SettingsMap } from "./types-policies";

/** A patch value: the new value, or null to remove the key. */
export type SettingsPatch = Record<string, unknown>;

function same(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== "object" || typeof b !== "object" || !a || !b) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const left = a as Record<string, unknown>;
  const right = b as Record<string, unknown>;
  const keys = Object.keys(left);
  return (
    keys.length === Object.keys(right).length &&
    keys.every((k) => k in right && same(left[k], right[k]))
  );
}

export function diffSettings(
  before: SettingsMap,
  after: SettingsMap,
): SettingsPatch {
  const patch: SettingsPatch = {};
  for (const [key, value] of Object.entries(after))
    if (!(key in before) || !same(before[key], value)) patch[key] = value;
  for (const key of Object.keys(before)) if (!(key in after)) patch[key] = null;
  return patch;
}

/** Applies a patch to a map the way the server does: null removes the key, anything else sets it. */
export function applyPatch(
  settings: SettingsMap,
  patch: SettingsPatch,
): SettingsMap {
  const next: SettingsMap = { ...settings };
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete next[key];
    else next[key] = value;
  }
  return next;
}
