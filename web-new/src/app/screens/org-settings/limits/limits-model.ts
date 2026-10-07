// The organization's operational limits: two keys of its settings map. The bounds are the server's
// (internal/api/org_settings_patch.go, tenancy.ValidateTokenLifetimeSetting).
import type { SettingsMap } from "../../../lib/types-policies";
import type { SettingsPatch } from "../../../lib/settings-patch";

export const TOKEN_CEILING_KEY = "token_max_lifetime_days";
export const WI_TTL_KEY = "workload_identity_token_ttl_seconds";

export const TTL_MIN = 60;
export const TTL_MAX = 3600;
/** What the exchange uses when the key is unset (enterprise/workloadidentity DefaultTokenTTL). */
export const TTL_DEFAULT = 900;
/** What a person types, until saved: null is "no value" (the field is empty). */
export interface LimitsValues {
  ceilingDays: number | null;
  ttlSeconds: number | null;
}

const positive = (v: unknown): number | null =>
  typeof v === "number" && Number.isFinite(v) && v > 0 ? v : null;

/** The saved values. A stored value the server would not accept shows as unset (the server ignores it too). */
export function readLimits(settings: SettingsMap): LimitsValues {
  const ttl = positive(settings[WI_TTL_KEY]);
  return {
    ceilingDays: positive(settings[TOKEN_CEILING_KEY]),
    ttlSeconds: ttl !== null && ttl >= TTL_MIN && ttl <= TTL_MAX ? ttl : null,
  };
}

export type LimitsProblem = "ceiling" | "ttl";

export function validateLimits(values: LimitsValues): LimitsProblem[] {
  const problems: LimitsProblem[] = [];
  const { ceilingDays: days, ttlSeconds: ttl } = values;
  if (days !== null && (!Number.isInteger(days) || days < 1))
    problems.push("ceiling");
  if (
    ttl !== null &&
    (!Number.isInteger(ttl) || ttl < TTL_MIN || ttl > TTL_MAX)
  )
    problems.push("ttl");
  return problems;
}

/** Only the keys that changed; an emptied field removes its key (null), so the default applies again. */
export function limitsPatch(
  saved: LimitsValues,
  draft: LimitsValues,
): SettingsPatch {
  const patch: SettingsPatch = {};
  if (draft.ceilingDays !== saved.ceilingDays)
    patch[TOKEN_CEILING_KEY] = draft.ceilingDays;
  if (draft.ttlSeconds !== saved.ttlSeconds)
    patch[WI_TTL_KEY] = draft.ttlSeconds;
  return patch;
}

export const limitsChanged = (saved: LimitsValues, draft: LimitsValues) =>
  Object.keys(limitsPatch(saved, draft)).length > 0;
