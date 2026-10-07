import type { BlockRequest } from "../../lib/queries/governance-exceptions";
import type { GovernanceException } from "../../lib/types-shell";
import type { BlockedEntry } from "../../lib/types-blocked";

export const REASON_MAX = 1000;

export type ExceptionScope =
  "all" | "advisory" | "license" | "min_age" | "reputation";
export type ExceptionExpiry = "never" | "30d" | "90d" | "1y";
export const EXPIRY_CHOICES: readonly ExceptionExpiry[] = [
  "never",
  "30d",
  "90d",
  "1y",
];
export const DEFAULT_EXPIRY: ExceptionExpiry = "90d";

const GATES_WITH_EXCEPTION = new Set([
  "advisory",
  "advisory_unavailable",
  "license",
  "governance",
  "reputation",
  "min_age",
]);

/** Whether an exception can cover this gate (every gate the server names; a gate this app doesn't know cannot). */
export const exceptionSupported = (gate: string): boolean =>
  GATES_WITH_EXCEPTION.has(gate);

const GATES_WITH_RECHECK = new Set([
  "governance",
  "advisory",
  "advisory_unavailable",
  "license",
  "reputation",
]);

/** Whether a re-check can run for this gate (release age resolves by itself once `available_at` passes). */
export const recheckSupported = (gate: string): boolean =>
  GATES_WITH_RECHECK.has(gate);

/** The narrower scope that matches the gate, or null when only "all" fits it. */
export function narrowScope(
  gate: string,
): "advisory" | "license" | "min_age" | "reputation" | null {
  if (gate === "advisory") return "advisory";
  if (gate === "license") return "license";
  if (gate === "min_age") return "min_age";
  if (gate === "reputation") return "reputation";
  return null;
}

export type AppliesTo = "version" | "package";
export type ScopeMode = "check" | "all";

export interface ExceptionForm {
  appliesTo: AppliesTo;
  scopeMode: ScopeMode;
  /** Accept only the listed advisories (otherwise any advisory is accepted). */
  limitAdvisories: boolean;
  advisoryIDs: readonly string[];
  expiry: ExceptionExpiry;
  reason: string;
}

/** The form's starting state for an entry. */
export function initialForm(entry: BlockedEntry): ExceptionForm {
  return {
    appliesTo: entry.version ? "version" : "package",
    scopeMode: narrowScope(entry.gate) ? "check" : "all",
    limitAdvisories: entry.reference_ids.length > 0,
    advisoryIDs: entry.reference_ids,
    expiry: DEFAULT_EXPIRY,
    reason: "",
  };
}

/** The scope sent to the server for the form's choice. */
export function effectiveScope(gate: string, mode: ScopeMode): ExceptionScope {
  const narrow = narrowScope(gate);
  return mode === "check" && narrow ? narrow : "all";
}

const DAY_MS = 86_400_000;

/** The expiry as an RFC 3339 instant counted from `now`; undefined for never. */
export function expiresAt(
  choice: ExceptionExpiry,
  now: Date,
): string | undefined {
  const days =
    choice === "30d" ? 30 : choice === "90d" ? 90 : choice === "1y" ? 365 : 0;
  return days === 0
    ? undefined
    : new Date(now.getTime() + days * DAY_MS).toISOString();
}

export interface ExceptionBody {
  ecosystem: string;
  name: string;
  version?: string;
  decision: "allow";
  reason: string;
  scope: ExceptionScope;
  accepted_advisory_ids?: string[];
  expires_at?: string;
}

/** The POST body for the form: an empty version means every version, and the advisory list only goes with that scope. */
export function buildExceptionBody(
  entry: BlockedEntry,
  form: ExceptionForm,
  now: Date,
): ExceptionBody {
  const scope = effectiveScope(entry.gate, form.scopeMode);
  const expires = expiresAt(form.expiry, now);
  return {
    ecosystem: entry.ecosystem,
    name: entry.name,
    ...(form.appliesTo === "version" && entry.version
      ? { version: entry.version }
      : {}),
    decision: "allow",
    reason: form.reason.trim(),
    scope,
    ...(scope === "advisory" &&
    form.limitAdvisories &&
    form.advisoryIDs.length > 0
      ? { accepted_advisory_ids: [...form.advisoryIDs] }
      : {}),
    ...(expires ? { expires_at: expires } : {}),
  };
}

/** The POST body that blocks the entry's version; an entry without a version blocks every version. */
export function buildBlockBody(
  entry: Pick<BlockedEntry, "ecosystem" | "name" | "version">,
  reason: string,
): BlockRequest {
  return {
    ecosystem: entry.ecosystem,
    name: entry.name,
    ...(entry.version ? { version: entry.version } : {}),
    decision: "block",
    reason: reason.trim(),
  };
}

/** What is wrong with a block reason, if anything. */
export function blockReasonProblem(
  reason: string,
): "reason-required" | "reason-too-long" | undefined {
  const r = reason.trim();
  if (!r) return "reason-required";
  return r.length > REASON_MAX ? "reason-too-long" : undefined;
}

export type ExceptionProblem =
  "reason-required" | "reason-too-long" | "no-advisories";

/** The first thing wrong with the form, by field. */
export function validateException(
  entry: BlockedEntry,
  form: ExceptionForm,
): Partial<Record<"reason" | "advisories", ExceptionProblem>> {
  const out: Partial<Record<"reason" | "advisories", ExceptionProblem>> = {};
  const reason = form.reason.trim();
  if (!reason) out.reason = "reason-required";
  else if (reason.length > REASON_MAX) out.reason = "reason-too-long";
  if (
    effectiveScope(entry.gate, form.scopeMode) === "advisory" &&
    entry.reference_ids.length > 0 &&
    form.limitAdvisories &&
    form.advisoryIDs.length === 0
  )
    out.advisories = "no-advisories";
  return out;
}

/** The exception covering an entry: the one for its exact version, else the whole-package one. */
export function matchOverride(
  overrides: readonly GovernanceException[],
  entry: Pick<BlockedEntry, "ecosystem" | "name" | "version">,
): GovernanceException | undefined {
  const mine = overrides.filter(
    (o) =>
      o.decision === "allow" &&
      o.ecosystem === entry.ecosystem &&
      o.name === entry.name,
  );
  const version = entry.version ?? "";
  return (
    mine.find((o) => version !== "" && o.version === version) ??
    mine.find((o) => !o.version)
  );
}
