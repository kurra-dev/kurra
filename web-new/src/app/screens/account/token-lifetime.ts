import type { FormErrors } from "@/components/create-edit-form";

import { APIError } from "../../lib/api";
import type { Me } from "../../lib/types";
import type { LifetimeMessages } from "./account.messages";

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

/** Validates the submitted days against the policy: whole days, at least 1, at most the ceiling. */
export function validateLifetime(
  values: FormData,
  policy: TokenLifetimePolicy,
  m: LifetimeMessages,
): FormErrors {
  const raw = String(values.get("days") ?? "").trim();
  if (raw === "") {
    return policy.defaultDays === null ? {} : { days: m.required };
  }
  const days = Number(raw);
  if (!Number.isFinite(days) || days < 1) {
    return { days: m.belowMin };
  }
  if (!Number.isInteger(days)) return { days: m.whole };
  if (policy.ceilingDays !== null && days > policy.ceilingDays) {
    return { days: m.aboveCeiling(policy.ceilingDays) };
  }
  return {};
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
    (d) => d.field === "expires_in_days" || d.field === "days",
  );
  return hit ? { days: m.serverRejected } : null;
}
