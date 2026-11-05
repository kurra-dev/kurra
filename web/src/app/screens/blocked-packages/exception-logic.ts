import type { BlockRequest } from "../../lib/queries/governance-exceptions";
import type { GovernanceException } from "../../lib/types-shell";
import type { BlockedEntry, BlockGate } from "../../lib/types-blocked";

export const REASON_MAX = 1000;

export type ExceptionScope =
  | "all"
  | "advisory"
  | "license"
  | "min_age"
  | "reputation"
  | "signature"
  | "attestation";
export type ExceptionExpiry =
  "never" | "30d" | "90d" | "1y" | "custom-days" | "custom-date";
export const EXPIRY_CHOICES: readonly ExceptionExpiry[] = [
  "never",
  "30d",
  "90d",
  "1y",
  "custom-days",
  "custom-date",
];
export const CUSTOM_DAYS_MIN = 1;
export const CUSTOM_DAYS_MAX = 3650;
export const DEFAULT_EXPIRY: ExceptionExpiry = "90d";

/**
 * What can be done about an entry of each gate. One row per gate the server names, so a new gate fails the build here
 * until someone decides. Release age resolves by itself once `available_at` passes.
 */
const GATE_ACTIONS: Record<
  BlockGate,
  { exception: boolean; recheck: boolean }
> = {
  governance: { exception: true, recheck: true },
  advisory: { exception: true, recheck: true },
  advisory_unavailable: { exception: true, recheck: true },
  license: { exception: true, recheck: true },
  reputation: { exception: true, recheck: true },
  min_age: { exception: true, recheck: false },
  signature: { exception: true, recheck: true },
  attestation: { exception: true, recheck: true },
};

const actionsOf = (gate: string) =>
  (GATE_ACTIONS as Record<string, { exception: boolean; recheck: boolean }>)[
    gate
  ];

/** Whether an exception can cover this gate (a gate this app doesn't know cannot). */
export const exceptionSupported = (gate: string): boolean =>
  actionsOf(gate)?.exception === true;

/** Whether a re-check can run for this gate. */
export const recheckSupported = (gate: string): boolean =>
  actionsOf(gate)?.recheck === true;

/** The narrower scope that matches the gate, or null when only "all" fits it. */
export function narrowScope(
  gate: string,
):
  | "advisory"
  | "license"
  | "min_age"
  | "reputation"
  | "signature"
  | "attestation"
  | null {
  if (gate === "advisory") return "advisory";
  if (gate === "license") return "license";
  if (gate === "min_age") return "min_age";
  if (gate === "reputation") return "reputation";
  if (gate === "signature") return "signature";
  if (gate === "attestation") return "attestation";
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
  /** The "Custom number of days" value; null while empty. */
  expiryDays: number | null;
  /** The "Custom date" instant (RFC 3339); null while empty. */
  expiryDate: string | null;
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
    expiryDays: null,
    expiryDate: null,
    reason: "",
  };
}

/** The scope sent to the server for the form's choice. */
export function effectiveScope(gate: string, mode: ScopeMode): ExceptionScope {
  const narrow = narrowScope(gate);
  return mode === "check" && narrow ? narrow : "all";
}

const DAY_MS = 86_400_000;

export interface CustomExpiry {
  days?: number | null;
  date?: string | null;
}

/**
 * The expiry as an RFC 3339 instant: counted from `now` for the presets and custom days; undefined for never. A custom
 * date is the start of the chosen day, and the exception lasts through that day.
 */
export function expiresAt(
  choice: ExceptionExpiry,
  now: Date,
  custom: CustomExpiry = {},
): string | undefined {
  if (choice === "custom-date") {
    const at = custom.date ? Date.parse(custom.date) : NaN;
    return Number.isNaN(at) ? undefined : new Date(at + DAY_MS).toISOString();
  }
  const days =
    choice === "30d"
      ? 30
      : choice === "90d"
        ? 90
        : choice === "1y"
          ? 365
          : choice === "custom-days"
            ? (custom.days ?? 0)
            : 0;
  return days === 0
    ? undefined
    : new Date(now.getTime() + days * DAY_MS).toISOString();
}

export type ExpiryProblem = "days-invalid" | "date-required" | "date-past";

/** What is wrong with the chosen expiry, if anything: custom days must be whole and in range, a custom date today or later. */
export function expiryProblem(
  form: Pick<ExceptionForm, "expiry" | "expiryDays" | "expiryDate">,
  now: Date,
): ExpiryProblem | undefined {
  if (form.expiry === "custom-days") {
    const d = form.expiryDays;
    return d !== null &&
      Number.isInteger(d) &&
      d >= CUSTOM_DAYS_MIN &&
      d <= CUSTOM_DAYS_MAX
      ? undefined
      : "days-invalid";
  }
  if (form.expiry === "custom-date") {
    const at = form.expiryDate ? Date.parse(form.expiryDate) : NaN;
    if (Number.isNaN(at)) return "date-required";
    return at + DAY_MS > now.getTime() ? undefined : "date-past";
  }
  return undefined;
}

export interface ExceptionBody {
  ecosystem: string;
  hosted?: boolean;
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
  const expires = expiresAt(form.expiry, now, {
    days: form.expiryDays,
    date: form.expiryDate,
  });
  return {
    ecosystem: entry.ecosystem,
    ...(entry.hosted ? { hosted: true } : {}),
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
  entry: Pick<BlockedEntry, "ecosystem" | "name" | "version"> & {
    hosted?: boolean;
  },
  reason: string,
): BlockRequest {
  return {
    ecosystem: entry.ecosystem,
    ...(entry.hosted ? { hosted: true } : {}),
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
  "reason-required" | "reason-too-long" | "no-advisories" | ExpiryProblem;

/** The first thing wrong with the form, by field. */
export function validateException(
  entry: BlockedEntry,
  form: ExceptionForm,
  now: Date = new Date(),
): Partial<Record<"reason" | "advisories" | "expires", ExceptionProblem>> {
  const out: Partial<
    Record<"reason" | "advisories" | "expires", ExceptionProblem>
  > = {};
  const expiry = expiryProblem(form, now);
  if (expiry) out.expires = expiry;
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

/**
 * The exception covering an entry: the one for its exact version, else the whole-package one. A hosted package's
 * exceptions never cover the mirrors' package of that name, nor the other way round.
 */
export function matchOverride(
  overrides: readonly GovernanceException[],
  entry: Pick<BlockedEntry, "ecosystem" | "name" | "version" | "hosted">,
): GovernanceException | undefined {
  const mine = overrides.filter(
    (o) =>
      o.decision === "allow" &&
      o.ecosystem === entry.ecosystem &&
      (o.hosted === true) === (entry.hosted === true) &&
      o.name === entry.name,
  );
  const version = entry.version ?? "";
  return (
    mine.find((o) => version !== "" && o.version === version) ??
    mine.find((o) => !o.version)
  );
}
