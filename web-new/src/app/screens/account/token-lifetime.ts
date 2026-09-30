import type { FormErrors } from "@/components/create-edit-form";

import { APIError } from "../../lib/api";
import type { Me } from "../../lib/types";

export interface TokenLifetimePolicy {
  /** What the server applies when no days are sent; null when none is configured (the field is then optional, blank is "No expiry"). */
  defaultDays: number | null;
  /** The ceiling in days; null when none is configured (or the server does not say). */
  ceilingDays: number | null;
}

/** The policy from `GET /me`'s `token_lifetime`; absent means no expiry is configured, or an older server. */
export function policyFromMe(me: Me): TokenLifetimePolicy {
  const l = me.token_lifetime;
  return l
    ? { defaultDays: l.default_days, ceilingDays: l.max_days }
    : { defaultDays: null, ceilingDays: null };
}

/** The whole days to send, or undefined when the field is blank (then the server applies its own default). */
export function daysToSend(values: FormData): number | undefined {
  const raw = String(values.get("days") ?? "").trim();
  return raw === "" ? undefined : Number(raw);
}

export const lifetimeMessages = {
  label: "Expires in (days)",
  unit: "days",
  helper: (p: TokenLifetimePolicy) =>
    p.defaultDays === null || p.ceilingDays === null
      ? "Optional. Leave blank for a token that does not expire."
      : `Your organization allows up to ${p.ceilingDays} days. Default ${p.defaultDays}.`,
  noExpiry: "No expiry",
  whole: "Enter a whole number of days.",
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
  if (raw === "") {
    return policy.defaultDays === null
      ? {}
      : { days: lifetimeMessages.required };
  }
  const days = Number(raw);
  if (!Number.isFinite(days) || days < 1) {
    return { days: lifetimeMessages.belowMin };
  }
  if (!Number.isInteger(days)) return { days: lifetimeMessages.whole };
  if (policy.ceilingDays !== null && days > policy.ceilingDays) {
    return { days: lifetimeMessages.aboveCeiling(policy.ceilingDays) };
  }
  return {};
}

/** Maps a server 422 on the lifetime to the field, so a value above a ceiling the client did not know shows at the input. */
export function lifetimeServerError(error: unknown): FormErrors | null {
  if (!(error instanceof APIError) || error.status !== 422) return null;
  const hit = error.details?.find(
    (d) => d.field === "expires_in_days" || d.field === "days",
  );
  return hit ? { days: hit.message } : null;
}
