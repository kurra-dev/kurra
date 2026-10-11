import type {
  ConfirmImpact,
  ConfirmMode,
  ConfirmTarget,
} from "./confirm-dialog.types";

/** G-58 thresholds. */
export const CONFIRM_THRESHOLDS = {
  tenants: 1,
  cachedItems: 100,
  credentialWindowMs: 86_400_000,
} as const;

/** Pure. More than 1 tenant, more than 100 cached items, or a credential used in the last 24 hours. */
export function requiresTypedName(impact: ConfirmImpact, now: number): boolean {
  if (impact.tenantCount > CONFIRM_THRESHOLDS.tenants) return true;
  if (impact.cachedItemCount > CONFIRM_THRESHOLDS.cachedItems) return true;
  const used = impact.credentialLastUsedAt;
  if (used === null) return false;
  const at = Date.parse(used);
  if (Number.isNaN(at)) return true;
  return now - at <= CONFIRM_THRESHOLDS.credentialWindowMs;
}

/** Pure. `many` is always typed; `single` follows the G-58 test; `typed: "always"` forces typed. */
export function resolveConfirmMode(
  target: ConfirmTarget,
  impact: ConfirmImpact,
  now: number,
  typed: "auto" | "always" = "auto",
): ConfirmMode {
  if (typed === "always" || target.kind === "many") return "typed";
  return requiresTypedName(impact, now) ? "typed" : "one-click";
}

/** Pure. single: the name; many: the lowercased verb and the count, for example `revoke 3`. */
export function expectedConfirmText(target: ConfirmTarget): string {
  if (target.kind === "single") return target.name;
  return `${target.verb.trim().toLowerCase()} ${target.count}`;
}

/** Pure. Case-sensitive comparison after trimming both sides; no Unicode normalization. */
export function matchesConfirmText(expected: string, input: string): boolean {
  return expected.trim() === input.trim();
}
