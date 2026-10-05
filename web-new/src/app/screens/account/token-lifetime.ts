import type { FormErrors } from "@/components/create-edit-form";

import { APIError } from "../../lib/api";
import type { Me } from "../../lib/types";
import type { LifetimeMessages } from "./account.messages";

/** What the server applies when a token's lifetime is not chosen, if `GET /me` does not say. */
export const FALLBACK_DEFAULT_DAYS = 90;

export interface TokenLifetimePolicy {
  /** What the server applies when no days are sent. */
  defaultDays: number;
  /** The longest allowed, in days. Null when none is set: any lifetime is allowed, and a token may never expire. */
  ceilingDays: number | null;
}

/** The policy from `GET /me`'s `token_lifetime`. */
export function policyFromMe(me: Me): TokenLifetimePolicy {
  const l = me.token_lifetime;
  return {
    defaultDays: l?.default_days ?? FALLBACK_DEFAULT_DAYS,
    ceilingDays: l?.max_days ?? null,
  };
}

/** A token may be given no expiry only while no maximum is set. */
export const mayNeverExpire = (policy: TokenLifetimePolicy): boolean =>
  policy.ceilingDays === null;

/** What the form chose: a whole number of days, or no expiry. */
export interface LifetimeChoice {
  days?: number | undefined;
  neverExpires?: boolean | undefined;
}

/** Reads the lifetime fields of the create form. The `never` checkbox beats a leftover value in `days`. */
export function lifetimeFromForm(
  values: FormData,
  policy: TokenLifetimePolicy,
): LifetimeChoice {
  if (mayNeverExpire(policy) && values.get("never") === "true") {
    return { neverExpires: true };
  }
  const raw = String(values.get("days") ?? "").trim();
  return raw === "" ? {} : { days: Number(raw) };
}

/** Whether `days` is acceptable under the policy, as the message to show, or null. Blank is an error: the field has a default. */
export function validateDays(
  days: number | null,
  policy: TokenLifetimePolicy,
  m: LifetimeMessages,
): string | null {
  if (days === null) return m.required;
  if (!Number.isFinite(days) || days < 1) return m.belowMin;
  if (!Number.isInteger(days)) return m.whole;
  if (policy.ceilingDays !== null && days > policy.ceilingDays) {
    return m.aboveCeiling(policy.ceilingDays);
  }
  return null;
}

/** Validates the submitted lifetime against the policy: whole days, at least 1, at most the ceiling. */
export function validateLifetime(
  values: FormData,
  policy: TokenLifetimePolicy,
  m: LifetimeMessages,
): FormErrors {
  if (lifetimeFromForm(values, policy).neverExpires) return {};
  const raw = String(values.get("days") ?? "").trim();
  const message = validateDays(raw === "" ? null : Number(raw), policy, m);
  return message ? { days: message } : {};
}

/** The helper line under the lifetime field: the default and, when there is one, the limit. */
export function lifetimeHelper(
  policy: TokenLifetimePolicy,
  m: LifetimeMessages,
): string {
  return policy.ceilingDays === null
    ? m.helperDefault(policy.defaultDays)
    : m.helperCapped(policy.ceilingDays, policy.defaultDays);
}

/**
 * Maps a server 422 on the lifetime to the field, so a value above a ceiling the client did not know shows at the
 * input. The server's own wording is not shown.
 */
export function lifetimeServerError(
  error: unknown,
  m: LifetimeMessages,
): FormErrors | null {
  if (!(error instanceof APIError) || error.status !== 422) return null;
  const hit = error.details?.find(
    (d) =>
      d.field === "expires_in_days" ||
      d.field === "days" ||
      d.field === "never_expires",
  );
  return hit ? { days: m.serverRejected } : null;
}
