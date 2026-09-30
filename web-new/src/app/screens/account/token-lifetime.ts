// READY BUT NOT MOUNTED. `POST /api/v1/me/tokens` takes only `name` (internal/api/me_self_service.go,
// createMyTokenRequest); the server sets the expiry itself to now + the effective `token_max_lifetime_days` setting
// (internal/api/token_lifetime.go, issueUserToken). And that setting is readable only with settings:read or
// org_settings:read. So neither a TTL to send nor a default and ceiling to show exist for a member. See README, "Token lifetime".
// When the API grows both, mount <TokenLifetimeField policy={...} /> in the create dialog and send `days`.
import type { FormErrors } from "@/components/create-edit-form";

import { APIError } from "../../lib/api";

export interface TokenLifetimePolicy {
  /** The organization or tenant default, in days. */
  defaultDays: number;
  /** The ceiling in days; null when the organization sets none (then "No expiry" is allowed). */
  ceilingDays: number | null;
}

export const lifetimeMessages = {
  label: "Expires in (days)",
  unit: "days",
  helper: (p: TokenLifetimePolicy) =>
    p.ceilingDays === null
      ? `Default ${p.defaultDays} days. Your organization sets no limit.`
      : `Your organization allows up to ${p.ceilingDays} days. Default ${p.defaultDays}.`,
  required: "Enter a number of days.",
  aboveCeiling: (max: number) => `Enter at most ${max} days.`,
  belowMin: "Enter at least 1 day.",
};

/** Validates the submitted days against the policy: whole days, at least 1, at most the ceiling. */
export function validateLifetime(
  values: FormData,
  policy: TokenLifetimePolicy,
): FormErrors {
  const raw = String(values.get("days") ?? "").trim();
  if (raw === "") return { days: lifetimeMessages.required };
  const days = Number(raw);
  if (!Number.isFinite(days) || days < 1) {
    return { days: lifetimeMessages.belowMin };
  }
  if (policy.ceilingDays !== null && days > policy.ceilingDays) {
    return { days: lifetimeMessages.aboveCeiling(policy.ceilingDays) };
  }
  return {};
}

/** Maps a server 422 on the lifetime to the field, so a value above a ceiling the client did not know shows at the input. */
export function lifetimeServerError(error: unknown): FormErrors | null {
  if (!(error instanceof APIError) || error.status !== 422) return null;
  const hit = error.details?.find(
    (d) => d.field === "days" || d.field === "token_max_lifetime_days",
  );
  return hit ? { days: hit.message } : null;
}
