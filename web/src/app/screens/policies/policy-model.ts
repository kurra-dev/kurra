// The pure part of Policies: which settings keys the page owns, how a settings map becomes inheritance rows, and how
// edited rows become the next map to PUT. The merge rules mirror internal/tenancy (EffectiveSettings): the
// organization's value wins per key, except the severity key, where it is a floor the tenant may only tighten.
import type {
  SettingChange,
  SettingState,
  SettingValue,
} from "@/components/settings-inheritance";

import { COVERAGE_ECOSYSTEMS, coveredBy } from "../../lib/control-coverage";
import type { SettingsMap, TenantWithSettings } from "../../lib/types-policies";
import {
  VERIFICATION_OWNED_KEYS,
  applyOrgVerification,
  applyTenantVerification,
  orgVerificationStates,
  resetVerification,
  tenantVerificationStates,
  verificationWeakens,
  type VerificationMessages,
} from "./verification-model";

export const SEVERITIES = ["low", "moderate", "high", "critical"] as const;
export type Severity = (typeof SEVERITIES)[number];

const RANK: Record<Severity, number> = {
  low: 0,
  moderate: 1,
  high: 2,
  critical: 3,
};

export const isSeverity = (v: unknown): v is Severity =>
  typeof v === "string" && v in RANK;

/** Lower is stricter (catches more). "No floor" and anything unknown rank below every real value. */
export const severityRank = (v: SettingValue): number =>
  isSeverity(v) ? RANK[v] : -1;

/** The organization's floor, or the tenant's own value if that is already stricter (tenancy.floorMergeSeverity). */
export function floorMerge(floor: unknown, own: unknown): Severity | undefined {
  if (!isSeverity(floor)) return isSeverity(own) ? own : undefined;
  if (!isSeverity(own)) return floor;
  return RANK[own] < RANK[floor] ? floor : own;
}

/** What a threshold shows (and is written as) when nothing sets it: a real enforcement posture, not a silent no-op. */
export const DEFAULT_BLOCK: Severity = "high";
/** The org-level value that means "no floor": the key is removed. */
export const NO_FLOOR = "none";

/** The one set of advisory settings: it applies to every advisory source (npm advisories and OSV data). */
export const ADVISORY_KEYS = {
  enabled: "advisory_block_enabled",
  block: "advisory_block_severity",
  firstPull: "advisory_block_first_pull",
  failClosed: "advisory_fail_closed",
  imageMode: "advisory_image_mode",
  imageBlockUnknown: "advisory_image_block_unknown_severity",
} as const;

/** What a container image's packages are checked against advisories for; unset means report. */
export const IMAGE_MODES = ["off", "report", "block"] as const;
export const DEFAULT_IMAGE_MODE = "report";
const isImageMode = (v: unknown): v is (typeof IMAGE_MODES)[number] =>
  (IMAGE_MODES as readonly unknown[]).includes(v);

/** Ecosystems with one fixed public upstream and no upstream row of their own: the only ones a denylist can switch off. */
export const ECOSYSTEMS = [
  "npm",
  "pypi",
  "nuget",
  "go",
  "cargo",
  "maven",
  "rubygems",
] as const;

export const DISABLED_KEY = "disabled_ecosystems";

/** Setting ids: `advisory.<field>` and `eco.<ecosystem>`. */
export type Field = keyof typeof ADVISORY_KEYS;
export const settingId = (field: Field) => `advisory.${field}`;
export const ecoId = (eco: string) => `eco.${eco}`;

const keyOf = (field: Field) => ADVISORY_KEYS[field];

/**
 * Minimum release age. Every key merges toward the stricter side (tenancy/minage.go): the organization sets a floor and
 * a tenant can only match or tighten it.
 */
export const MIN_AGE_KEYS = {
  days: "min_age_days",
  overrides: "min_age_overrides",
  unknown: "min_age_unknown_action",
  bypass: "min_age_security_fix_bypass",
} as const;

export const MIN_AGE_IDS = {
  days: "minage.days",
  overrides: "minage.overrides",
  unknown: "minage.unknown",
  bypass: "minage.bypass",
} as const;

/** Ecosystems that state a publish time, so the only ones an age policy can cover (the server's control coverage table). */
export const MIN_AGE_ECOSYSTEMS: readonly string[] = coveredBy("minimum_age");

export const UNKNOWN_ACTIONS = ["block", "allow"] as const;
export const BYPASS_MODES = ["off", "auto"] as const;
/** The organization-level value that means "not set": the key is removed. */
export const NOT_SET = "unset";
/** The minimum age when neither the tenant nor the organization sets one (tenancy.DefaultMinAgeDays). */
export const DEFAULT_MIN_AGE_DAYS = 7;

/** What a name the reputation check judges a likely typosquat gets. The organization's block is a floor. */
export const REPUTATION_KEY = "reputation_action";
export const REPUTATION_ID = "reputation.action";
export const REPUTATION_ACTIONS = ["warn", "block"] as const;
export const DEFAULT_REPUTATION_ACTION = "warn";
const isReputationAction = (v: unknown): v is "warn" | "block" =>
  v === "warn" || v === "block";

/** Every settings key the page writes: anything else in a map is carried through untouched. */
export const OWNED_KEYS: readonly string[] = [
  DISABLED_KEY,
  REPUTATION_KEY,
  ...Object.values(MIN_AGE_KEYS),
  ...Object.values(ADVISORY_KEYS),
  ...VERIFICATION_OWNED_KEYS,
];

const BOOLEAN_FIELDS: readonly Field[] = [
  "enabled",
  "firstPull",
  "failClosed",
  "imageBlockUnknown",
];
const SEVERITY_FIELDS: readonly Field[] = ["block"];
/** Plain-override choices, like the switches: the organization's value is locked in. */
const CHOICE_FIELDS: readonly Field[] = ["imageMode"];

export const disabledList = (m: SettingsMap): string[] | undefined =>
  Array.isArray(m[DISABLED_KEY])
    ? (m[DISABLED_KEY] as unknown[]).filter(
        (v): v is string => typeof v === "string",
      )
    : undefined;

type States = Record<string, SettingState>;

/** A positive day count; anything else (0, unset, malformed) is 0. This is the floor an organization's value sets. */
export const daysOf = (v: unknown): number =>
  typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 0;

/** A stored day count the server accepts (0 or more, where 0 turns the check off), or undefined when there is none. */
export const storedDays = (v: unknown): number | undefined =>
  typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : undefined;

const isMinAgeEco = (e: string) =>
  (MIN_AGE_ECOSYSTEMS as readonly string[]).includes(e);

/** The per-ecosystem days of a settings value: only ecosystems an age policy covers, only values above zero. */
export function overridesOf(v: unknown): Record<string, number> {
  const out: Record<string, number> = {};
  if (typeof v !== "object" || v === null || Array.isArray(v)) return out;
  for (const e of MIN_AGE_ECOSYSTEMS) {
    const n = daysOf((v as Record<string, unknown>)[e]);
    if (n > 0) out[e] = n;
  }
  return out;
}

/**
 * The ecosystems a stored per-ecosystem setting (a number of days, or a mode) names that its control does not cover. The
 * server keeps such an entry and it does nothing there; the rows above never offer one, so the page has to name it.
 * Entries that would change nothing anyway (0 days, mode off) are not listed. Known ecosystems come in the server's order.
 */
export function uncoveredOverrides(
  v: unknown,
  covered: readonly string[],
): string[] {
  if (typeof v !== "object" || v === null || Array.isArray(v)) return [];
  const order = (e: string) => {
    const i = COVERAGE_ECOSYSTEMS.indexOf(e);
    return i < 0 ? COVERAGE_ECOSYSTEMS.length : i;
  };
  return Object.entries(v as Record<string, unknown>)
    .filter(
      ([e, n]) =>
        !covered.includes(e) &&
        (typeof n === "number"
          ? n > 0
          : typeof n === "string" && n !== "" && n !== "off"),
    )
    .map(([e]) => e)
    .sort((a, b) => order(a) - order(b) || a.localeCompare(b));
}

/** The row value for a set of overrides: canonical JSON, so equal sets compare equal. */
export const encodeOverrides = (m: Readonly<Record<string, number>>): string =>
  JSON.stringify(
    MIN_AGE_ECOSYSTEMS.filter((e) => m[e] !== undefined).map((e) => [e, m[e]]),
  );

/** The inverse of encodeOverrides. A draft keeps a row at 0 while it is being edited. */
export function decodeOverrides(v: unknown): Record<string, number> {
  const out: Record<string, number> = {};
  if (typeof v !== "string") return out;
  try {
    const list: unknown = JSON.parse(v);
    if (!Array.isArray(list)) return out;
    for (const entry of list as unknown[]) {
      if (!Array.isArray(entry)) continue;
      const [e, n] = entry as [unknown, unknown];
      if (typeof e === "string" && isMinAgeEco(e) && typeof n === "number")
        out[e] = n >= 0 && Number.isFinite(n) ? n : 0;
    }
  } catch {
    return {};
  }
  return out;
}

/** The fewest days a tenant may set for an ecosystem: the organization's base days or its override, whichever is larger. */
export const ecoFloor = (org: SettingsMap, eco: string): number =>
  Math.max(
    daysOf(org[MIN_AGE_KEYS.days]),
    overridesOf(org[MIN_AGE_KEYS.overrides])[eco] ?? 0,
  );

const isAction = (v: unknown): v is "block" | "allow" =>
  v === "block" || v === "allow";
const isBypass = (v: unknown): v is "off" | "auto" =>
  v === "off" || v === "auto";

/** Whether the organization holds its tenants to a setting's strict value: it set it, or it requires an age and has not set the loose one. */
const orgHoldsStrict = (
  org: SettingsMap,
  key: string,
  strict: string,
  loose: string,
): boolean =>
  org[key] === strict ||
  (org[key] !== loose &&
    (daysOf(org[MIN_AGE_KEYS.days]) > 0 ||
      Object.values(overridesOf(org[MIN_AGE_KEYS.overrides])).some(
        (n) => n > 0,
      )));

/** The organization's security-fix bypass of off is locked in; anything else leaves the tenant on the default, automatic. */
const orgLocksBypass = (org: SettingsMap) => org[MIN_AGE_KEYS.bypass] === "off";

/** The four release age rows of a tenant. The organization's block and off are locked in, and so is block while it requires an age; the days default to the organization's, else 7. */
function tenantMinAgeStates(own: SettingsMap, org: SettingsMap): States {
  const orgDays = storedDays(org[MIN_AGE_KEYS.days]);
  const ownDays = storedDays(own[MIN_AGE_KEYS.days]);
  const inheritedDays = orgDays ?? DEFAULT_MIN_AGE_DAYS;
  const orgOv = overridesOf(org[MIN_AGE_KEYS.overrides]);
  const ownOv = overridesOf(own[MIN_AGE_KEYS.overrides]);
  const merged: Record<string, number> = { ...orgOv };
  for (const [e, n] of Object.entries(ownOv))
    merged[e] = Math.max(n, merged[e] ?? 0);
  const out: States = {
    [MIN_AGE_IDS.days]:
      ownDays !== undefined
        ? {
            kind: "overridden",
            value: Math.max(ownDays, orgDays ?? 0),
            inherited: inheritedDays,
            ...(ownDays < (orgDays ?? 0) ? { ignored: ownDays } : {}),
          }
        : { kind: "inherited", inherited: inheritedDays },
    [MIN_AGE_IDS.overrides]: Object.keys(ownOv).length
      ? {
          kind: "overridden",
          value: encodeOverrides(merged),
          inherited: encodeOverrides(orgOv),
        }
      : { kind: "inherited", inherited: encodeOverrides(orgOv) },
  };
  const enumState = (
    key: string,
    strict: string,
    loose: string,
    valid: (v: unknown) => boolean,
  ): SettingState => {
    if (orgHoldsStrict(org, key, strict, loose))
      return { kind: "locked", value: strict, lockedBy: "organization" };
    const inherited = org[key] === loose ? loose : strict;
    return valid(own[key])
      ? { kind: "overridden", value: own[key] as string, inherited }
      : { kind: "inherited", inherited };
  };
  out[MIN_AGE_IDS.unknown] = enumState(
    MIN_AGE_KEYS.unknown,
    "block",
    "allow",
    isAction,
  );
  out[MIN_AGE_IDS.bypass] = orgLocksBypass(org)
    ? { kind: "locked", value: "off", lockedBy: "organization" }
    : isBypass(own[MIN_AGE_KEYS.bypass])
      ? {
          kind: "overridden",
          value: own[MIN_AGE_KEYS.bypass] as string,
          inherited: "auto",
        }
      : { kind: "inherited", inherited: "auto" };
  return out;
}

/** The tenant's reputation row: the organization's block is locked in, otherwise the default is warn. */
function tenantReputationState(
  own: SettingsMap,
  org: SettingsMap,
): SettingState {
  if (org[REPUTATION_KEY] === "block")
    return { kind: "locked", value: "block", lockedBy: "organization" };
  return isReputationAction(own[REPUTATION_KEY])
    ? {
        kind: "overridden",
        value: own[REPUTATION_KEY] as string,
        inherited: DEFAULT_REPUTATION_ACTION,
      }
    : { kind: "inherited", inherited: DEFAULT_REPUTATION_ACTION };
}

/** The organization's four release age rows, with how many tenants set their own. */
function orgMinAgeStates(
  org: SettingsMap,
  tenants: readonly TenantWithSettings[],
): States {
  const total = tenants.length;
  const count = (set: (s: SettingsMap) => boolean) => ({
    total,
    overriding: tenants.filter((x) => set(x.settings ?? {})).length,
  });
  const action = org[MIN_AGE_KEYS.unknown];
  const bypass = org[MIN_AGE_KEYS.bypass];
  return {
    [MIN_AGE_IDS.days]: {
      kind: "source",
      value: storedDays(org[MIN_AGE_KEYS.days]) ?? NOT_SET,
      tenants: count((s) => storedDays(s[MIN_AGE_KEYS.days]) !== undefined),
    },
    [MIN_AGE_IDS.overrides]: {
      kind: "source",
      value: encodeOverrides(overridesOf(org[MIN_AGE_KEYS.overrides])),
      tenants: count(
        (s) => Object.keys(overridesOf(s[MIN_AGE_KEYS.overrides])).length > 0,
      ),
    },
    [MIN_AGE_IDS.unknown]: {
      kind: "source",
      value: isAction(action) ? action : NOT_SET,
      tenants: count((s) => isAction(s[MIN_AGE_KEYS.unknown])),
    },
    [MIN_AGE_IDS.bypass]: {
      kind: "source",
      value: isBypass(bypass) ? bypass : NOT_SET,
      tenants: count((s) => isBypass(s[MIN_AGE_KEYS.bypass])),
    },
  };
}

/** The tenant's own rows: every value is the tenant's, the organization's, or the default, in that order of precedence. */
export function tenantStates(own: SettingsMap, org: SettingsMap): States {
  const out: States = {};
  for (const f of BOOLEAN_FIELDS) {
    const k = keyOf(f);
    const orgVal = org[k];
    const id = settingId(f);
    if (typeof orgVal === "boolean") {
      out[id] = { kind: "locked", value: orgVal, lockedBy: "organization" };
    } else if (typeof own[k] === "boolean") {
      out[id] = {
        kind: "overridden",
        value: own[k] as boolean,
        inherited: false,
      };
    } else out[id] = { kind: "inherited", inherited: false };
  }
  for (const f of CHOICE_FIELDS) {
    const k = keyOf(f);
    const id = settingId(f);
    if (isImageMode(org[k])) {
      out[id] = { kind: "locked", value: org[k], lockedBy: "organization" };
    } else if (isImageMode(own[k])) {
      out[id] = {
        kind: "overridden",
        value: own[k],
        inherited: DEFAULT_IMAGE_MODE,
      };
    } else out[id] = { kind: "inherited", inherited: DEFAULT_IMAGE_MODE };
  }
  for (const f of SEVERITY_FIELDS) {
    const k = keyOf(f);
    const floor = isSeverity(org[k]) ? org[k] : undefined;
    const inherited = floor ?? DEFAULT_BLOCK;
    const effective = floorMerge(floor, own[k]) ?? inherited;
    out[settingId(f)] = isSeverity(own[k])
      ? {
          kind: "overridden",
          value: effective,
          inherited,
          ...(effective !== own[k] ? { ignored: own[k] } : {}),
        }
      : { kind: "inherited", inherited };
  }
  const orgList = disabledList(org);
  const ownList = disabledList(own);
  for (const eco of ECOSYSTEMS) {
    out[ecoId(eco)] = orgList
      ? {
          kind: "locked",
          value: !orgList.includes(eco),
          lockedBy: "organization",
        }
      : ownList?.includes(eco)
        ? { kind: "overridden", value: false, inherited: true }
        : { kind: "inherited", inherited: true };
  }
  return {
    ...out,
    [REPUTATION_ID]: tenantReputationState(own, org),
    ...tenantMinAgeStates(own, org),
    ...tenantVerificationStates(own, org),
  };
}

/** The organization's rows: the severity floor and the ecosystem denylist, with how many tenants set their own. */
export function orgStates(
  org: SettingsMap,
  tenants: readonly TenantWithSettings[],
): States {
  const out: States = {};
  const total = tenants.length;
  for (const f of SEVERITY_FIELDS) {
    const k = keyOf(f);
    out[settingId(f)] = {
      kind: "source",
      value: isSeverity(org[k]) ? org[k] : NO_FLOOR,
      tenants: {
        total,
        overriding: tenants.filter((x) => isSeverity(x.settings?.[k])).length,
      },
    };
  }
  const orgList = disabledList(org);
  for (const eco of ECOSYSTEMS) {
    out[ecoId(eco)] = {
      kind: "source",
      value: !(orgList ?? []).includes(eco),
      tenants: {
        total,
        overriding: tenants.filter((x) =>
          (disabledList(x.settings ?? {}) ?? []).includes(eco),
        ).length,
      },
    };
  }
  const reputation = org[REPUTATION_KEY];
  return {
    ...out,
    [REPUTATION_ID]: {
      kind: "source",
      value: isReputationAction(reputation) ? reputation : NOT_SET,
      tenants: {
        total,
        overriding: tenants.filter((x) =>
          isReputationAction(x.settings?.[REPUTATION_KEY]),
        ).length,
      },
    },
    ...orgMinAgeStates(org, tenants),
    ...orgVerificationStates(org, tenants),
  };
}

const savedValue = (s: SettingState): SettingValue =>
  s.kind === "inherited" ? s.inherited : s.value;

export type Result<T> = { ok: true; value: T } | { ok: false; message: string };

export interface PolicyMessages extends VerificationMessages {
  belowFloor: (floor: Severity) => string;
  /** `ecosystem` is null for the base days. */
  minAgeBelowFloor: (ecosystem: string | null, floor: number) => string;
}

/**
 * The tenant's next own map. Turning a source on also writes the threshold when the tenant has none, so what the
 * rows show is what the server enforces. Fails (nothing written) on a value below the organization's floor. A stored
 * value the organization's minimum overrules is dropped: it does nothing, and the server refuses a map that holds it.
 */
export function applyTenantChanges(
  own: SettingsMap,
  org: SettingsMap,
  states: States,
  changes: readonly SettingChange[],
  m: PolicyMessages,
): Result<SettingsMap> {
  const byId = new Map(changes.map((c) => [c.id, c.value]));
  let next: SettingsMap = { ...own };
  for (const [id, st] of Object.entries(states)) {
    if (st.kind === "overridden" && st.ignored !== undefined && !byId.has(id))
      next = resetTenantSetting(next, id);
  }
  let list = disabledList(own);
  let listTouched = false;

  for (const f of [...BOOLEAN_FIELDS, ...SEVERITY_FIELDS, ...CHOICE_FIELDS]) {
    const v = byId.get(settingId(f));
    if (v !== undefined) next[keyOf(f)] = v;
  }
  const enabling = byId.get(settingId("enabled")) === true;
  for (const f of SEVERITY_FIELDS) {
    const k = keyOf(f);
    if (enabling && !isSeverity(next[k])) {
      const st = states[settingId(f)]!;
      next[k] = savedValue(st);
    }
  }
  for (const f of SEVERITY_FIELDS) {
    const k = keyOf(f);
    const floor = org[k];
    if (
      byId.has(settingId(f)) &&
      isSeverity(floor) &&
      isSeverity(next[k]) &&
      RANK[next[k]] < RANK[floor]
    ) {
      return { ok: false, message: m.belowFloor(floor) };
    }
  }

  for (const eco of ECOSYSTEMS) {
    const v = byId.get(ecoId(eco));
    if (v === undefined) continue;
    list = [...(list ?? [])];
    listTouched = true;
    const at = list.indexOf(eco);
    if (v === false && at < 0) list.push(eco);
    if (v === true && at >= 0) list.splice(at, 1);
  }
  if (listTouched)
    setOrDelete(next, DISABLED_KEY, list?.length ? list : undefined);

  const days = byId.get(MIN_AGE_IDS.days);
  if (days !== undefined) {
    const n = storedDays(days);
    const floor = daysOf(org[MIN_AGE_KEYS.days]);
    if (n !== undefined && n < floor)
      return { ok: false, message: m.minAgeBelowFloor(null, floor) };
    setOrDelete(next, MIN_AGE_KEYS.days, n);
  }
  const overrides = byId.get(MIN_AGE_IDS.overrides);
  if (overrides !== undefined) {
    const ownOv = overridesOf(own[MIN_AGE_KEYS.overrides]);
    const orgOv = overridesOf(org[MIN_AGE_KEYS.overrides]);
    const written: Record<string, number> = {};
    // Only what the tenant sets itself: an ecosystem the organization alone raises is not copied into the tenant.
    for (const [eco, n] of Object.entries(decodeOverrides(overrides))) {
      if (n <= 0 || (ownOv[eco] === undefined && n <= (orgOv[eco] ?? 0)))
        continue;
      const floor = ecoFloor(org, eco);
      if (n < floor)
        return { ok: false, message: m.minAgeBelowFloor(eco, floor) };
      written[eco] = n;
    }
    setOrDelete(
      next,
      MIN_AGE_KEYS.overrides,
      Object.keys(written).length ? written : undefined,
    );
  }
  // A looser value stored before the organization's rule is refused on save, so it is dropped.
  const unknown = byId.get(MIN_AGE_IDS.unknown);
  if (unknown !== undefined) next[MIN_AGE_KEYS.unknown] = unknown;
  if (
    next[MIN_AGE_KEYS.unknown] === "allow" &&
    orgHoldsStrict(org, MIN_AGE_KEYS.unknown, "block", "allow")
  )
    delete next[MIN_AGE_KEYS.unknown];
  const bypass = byId.get(MIN_AGE_IDS.bypass);
  if (bypass !== undefined) next[MIN_AGE_KEYS.bypass] = bypass;
  if (next[MIN_AGE_KEYS.bypass] === "auto" && orgLocksBypass(org))
    delete next[MIN_AGE_KEYS.bypass];
  const reputation = byId.get(REPUTATION_ID);
  if (reputation !== undefined) next[REPUTATION_KEY] = reputation;
  if (next[REPUTATION_KEY] === "warn" && org[REPUTATION_KEY] === "block")
    delete next[REPUTATION_KEY];
  const verification = applyTenantVerification(next, own, org, byId, m);
  if (!verification.ok) return verification;
  return { ok: true, value: next };
}

function setOrDelete(map: SettingsMap, key: string, value: unknown) {
  if (value === undefined) delete map[key];
  else map[key] = value;
}

/** The tenant's own map with one row's override removed (it inherits again). */
export function resetTenantSetting(own: SettingsMap, id: string): SettingsMap {
  const next: SettingsMap = { ...own };
  for (const f of [...BOOLEAN_FIELDS, ...SEVERITY_FIELDS, ...CHOICE_FIELDS]) {
    if (settingId(f) === id) delete next[keyOf(f)];
  }
  for (const eco of ECOSYSTEMS) {
    if (ecoId(eco) !== id) continue;
    const list = (disabledList(own) ?? []).filter((x) => x !== eco);
    setOrDelete(next, DISABLED_KEY, list.length ? list : undefined);
  }
  for (const k of ["days", "overrides", "unknown", "bypass"] as const) {
    if (MIN_AGE_IDS[k] === id) delete next[MIN_AGE_KEYS[k]];
  }
  if (id === REPUTATION_ID) delete next[REPUTATION_KEY];
  resetVerification(next, id);
  return next;
}

/** The organization's next own map: a floor of "none" removes the key; the denylist key is removed when empty. */
export function applyOrgChanges(
  org: SettingsMap,
  changes: readonly SettingChange[],
): SettingsMap {
  const next: SettingsMap = { ...org };
  const byId = new Map(changes.map((c) => [c.id, c.value]));
  for (const f of SEVERITY_FIELDS) {
    const v = byId.get(settingId(f));
    if (v === undefined) continue;
    setOrDelete(next, keyOf(f), v === NO_FLOOR ? undefined : v);
  }
  let list: string[] | undefined;
  for (const eco of ECOSYSTEMS) {
    const v = byId.get(ecoId(eco));
    if (v === undefined) continue;
    list ??= [...(disabledList(org) ?? [])];
    const at = list.indexOf(eco);
    if (v === false && at < 0) list.push(eco);
    if (v === true && at >= 0) list.splice(at, 1);
  }
  if (list) setOrDelete(next, DISABLED_KEY, list.length ? list : undefined);

  const days = byId.get(MIN_AGE_IDS.days);
  if (days !== undefined)
    setOrDelete(next, MIN_AGE_KEYS.days, storedDays(days));
  const overrides = byId.get(MIN_AGE_IDS.overrides);
  if (overrides !== undefined) {
    const kept: Record<string, number> = {};
    for (const [eco, n] of Object.entries(decodeOverrides(overrides)))
      if (n > 0) kept[eco] = n;
    setOrDelete(
      next,
      MIN_AGE_KEYS.overrides,
      Object.keys(kept).length ? kept : undefined,
    );
  }
  for (const [id, key] of [
    [MIN_AGE_IDS.unknown, MIN_AGE_KEYS.unknown],
    [MIN_AGE_IDS.bypass, MIN_AGE_KEYS.bypass],
    [REPUTATION_ID, REPUTATION_KEY],
  ] as const) {
    const v = byId.get(id);
    if (v !== undefined) setOrDelete(next, key, v === NOT_SET ? undefined : v);
  }
  applyOrgVerification(next, byId);
  return next;
}

/** True when a change makes enforcement weaker (G-58 style risk: asks for a confirmation before it is saved). */
export function weakens(
  states: States,
  changes: readonly SettingChange[],
): boolean {
  return changes.some((c) => {
    const st = states[c.id];
    if (!st) return false;
    const before = savedValue(st);
    if (before === c.value) return false;
    const verification = verificationWeakens(c.id, before, c.value);
    if (verification !== undefined) return verification;
    if (c.id === MIN_AGE_IDS.days) {
      const daysAt = (v: SettingValue) => storedDays(v) ?? DEFAULT_MIN_AGE_DAYS;
      return daysAt(c.value) < daysAt(before);
    }
    if (c.id === REPUTATION_ID)
      return before === "block" && c.value !== "block";
    if (c.id === MIN_AGE_IDS.overrides) {
      const was = decodeOverrides(before);
      const now = decodeOverrides(c.value);
      return Object.entries(was).some(([eco, n]) => (now[eco] ?? 0) < n);
    }
    if (c.id === MIN_AGE_IDS.unknown)
      return before === "block" && c.value === "allow";
    // Not set means automatic.
    if (c.id === MIN_AGE_IDS.bypass)
      return before === "off" && c.value !== "off";
    if (c.id.startsWith("eco.")) return c.value === true;
    const field = c.id.split(".")[1];
    if (field === "block") {
      return severityRank(c.value) > severityRank(before);
    }
    return before === true && c.value === false;
  });
}
