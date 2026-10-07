// The pure part of Policies: which settings keys the page owns, how a settings map becomes inheritance rows, and how
// edited rows become the next map to PUT. The merge rules mirror internal/tenancy (EffectiveSettings): the
// organization's value wins per key, except the four severity keys, where it is a floor the tenant may only tighten.
import type {
  SettingChange,
  SettingState,
  SettingValue,
} from "@/components/settings-inheritance";

import type { SettingsMap, TenantWithSettings } from "../../lib/types-policies";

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
export const DEFAULT_QUARANTINE: Severity = "high";
export const DEFAULT_BLOCK: Severity = "critical";
/** The org-level value that means "no floor": the key is removed. */
export const NO_FLOOR = "none";

export type SourceId = "npm" | "osv";

export interface SourceDef {
  id: SourceId;
  enabledKey: string;
  quarantineKey: string;
  blockKey: string;
  firstPullKey: string;
  failClosedKey: string;
}

export const SOURCES: readonly SourceDef[] = [
  {
    id: "npm",
    enabledKey: "npm_advisory_quarantine_enabled",
    quarantineKey: "npm_advisory_quarantine_severity",
    blockKey: "npm_advisory_block_severity",
    firstPullKey: "npm_advisory_quarantine_block_first_pull",
    failClosedKey: "npm_advisory_quarantine_fail_closed",
  },
  {
    id: "osv",
    enabledKey: "osv_quarantine_enabled",
    quarantineKey: "osv_quarantine_severity",
    blockKey: "osv_block_severity",
    firstPullKey: "osv_quarantine_block_first_pull",
    failClosedKey: "osv_quarantine_fail_closed",
  },
];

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

/** Setting ids: `<source>.<field>` and `eco.<ecosystem>`. */
export type Field =
  "enabled" | "quarantine" | "block" | "firstPull" | "failClosed";
export const settingId = (source: string, field: Field) => `${source}.${field}`;
export const ecoId = (eco: string) => `eco.${eco}`;

const keyOf = (s: SourceDef, field: Field) =>
  ({
    enabled: s.enabledKey,
    quarantine: s.quarantineKey,
    block: s.blockKey,
    firstPull: s.firstPullKey,
    failClosed: s.failClosedKey,
  })[field];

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

/** Ecosystems that state a publish time, so the only ones an age policy can cover. */
export const MIN_AGE_ECOSYSTEMS = [
  "npm",
  "pypi",
  "maven",
  "nuget",
  "go",
  "cargo",
  "rubygems",
  "composer",
] as const;

export const UNKNOWN_ACTIONS = ["block", "allow"] as const;
export const BYPASS_MODES = ["off", "auto"] as const;
/** The organization-level value that means "not set": the key is removed. */
export const NOT_SET = "unset";

/** Every settings key the page writes: anything else in a map is carried through untouched. */
export const OWNED_KEYS: readonly string[] = [
  DISABLED_KEY,
  ...Object.values(MIN_AGE_KEYS),
  ...SOURCES.flatMap((s) => [
    s.enabledKey,
    s.quarantineKey,
    s.blockKey,
    s.firstPullKey,
    s.failClosedKey,
  ]),
];

const BOOLEAN_FIELDS: readonly Field[] = ["enabled", "firstPull", "failClosed"];
const SEVERITY_FIELDS: readonly Field[] = ["quarantine", "block"];

export const disabledList = (m: SettingsMap): string[] | undefined =>
  Array.isArray(m[DISABLED_KEY])
    ? (m[DISABLED_KEY] as unknown[]).filter(
        (v): v is string => typeof v === "string",
      )
    : undefined;

type States = Record<string, SettingState>;

/** A day count the server accepts (a number, 0 or more); anything else counts as no value. */
export const daysOf = (v: unknown): number =>
  typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 0;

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

/** The four release age rows of a tenant. The organization's block and off are locked in; its allow and auto are defaults. */
function tenantMinAgeStates(own: SettingsMap, org: SettingsMap): States {
  const orgDays = daysOf(org[MIN_AGE_KEYS.days]);
  const ownDays = daysOf(own[MIN_AGE_KEYS.days]);
  const orgOv = overridesOf(org[MIN_AGE_KEYS.overrides]);
  const ownOv = overridesOf(own[MIN_AGE_KEYS.overrides]);
  const merged: Record<string, number> = { ...orgOv };
  for (const [e, n] of Object.entries(ownOv))
    merged[e] = Math.max(n, merged[e] ?? 0);
  const out: States = {
    [MIN_AGE_IDS.days]:
      ownDays > 0
        ? {
            kind: "overridden",
            value: Math.max(ownDays, orgDays),
            inherited: orgDays,
          }
        : { kind: "inherited", inherited: orgDays },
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
    if (org[key] === strict)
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
  out[MIN_AGE_IDS.bypass] = enumState(
    MIN_AGE_KEYS.bypass,
    "off",
    "auto",
    isBypass,
  );
  return out;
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
      value: daysOf(org[MIN_AGE_KEYS.days]),
      tenants: count((s) => daysOf(s[MIN_AGE_KEYS.days]) > 0),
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
  for (const s of SOURCES) {
    for (const f of BOOLEAN_FIELDS) {
      const k = keyOf(s, f);
      const orgVal = org[k];
      const id = settingId(s.id, f);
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
    for (const f of SEVERITY_FIELDS) {
      const k = keyOf(s, f);
      const floor = isSeverity(org[k]) ? org[k] : undefined;
      const base = f === "quarantine" ? DEFAULT_QUARANTINE : DEFAULT_BLOCK;
      const inherited = floor ?? base;
      const effective = floorMerge(floor, own[k]);
      out[settingId(s.id, f)] = isSeverity(own[k])
        ? { kind: "overridden", value: effective ?? inherited, inherited }
        : { kind: "inherited", inherited };
    }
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
  return { ...out, ...tenantMinAgeStates(own, org) };
}

/** The organization's rows: the four severity floors and the ecosystem denylist, with how many tenants set their own. */
export function orgStates(
  org: SettingsMap,
  tenants: readonly TenantWithSettings[],
): States {
  const out: States = {};
  const total = tenants.length;
  for (const s of SOURCES) {
    for (const f of SEVERITY_FIELDS) {
      const k = keyOf(s, f);
      out[settingId(s.id, f)] = {
        kind: "source",
        value: isSeverity(org[k]) ? org[k] : NO_FLOOR,
        tenants: {
          total,
          overriding: tenants.filter((x) => isSeverity(x.settings?.[k])).length,
        },
      };
    }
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
  return { ...out, ...orgMinAgeStates(org, tenants) };
}

const savedValue = (s: SettingState): SettingValue =>
  s.kind === "inherited" ? s.inherited : s.value;

export type Result<T> = { ok: true; value: T } | { ok: false; message: string };

export interface PolicyMessages {
  belowFloor: (
    source: SourceId,
    field: "quarantine" | "block",
    floor: Severity,
  ) => string;
  blockBelowQuarantine: (source: SourceId) => string;
  /** `ecosystem` is null for the base days. */
  minAgeBelowFloor: (ecosystem: string | null, floor: number) => string;
}

/**
 * The tenant's next own map. Turning a source on also writes both thresholds when the tenant has none, so what the
 * rows show is what the server enforces. Fails (nothing written) on a value below the organization's floor, or a
 * block threshold below the quarantine one, which the server would silently ignore.
 */
export function applyTenantChanges(
  own: SettingsMap,
  org: SettingsMap,
  states: States,
  changes: readonly SettingChange[],
  m: PolicyMessages,
): Result<SettingsMap> {
  const next: SettingsMap = { ...own };
  const byId = new Map(changes.map((c) => [c.id, c.value]));
  let list = disabledList(own);
  let listTouched = false;

  for (const s of SOURCES) {
    for (const f of [...BOOLEAN_FIELDS, ...SEVERITY_FIELDS]) {
      const v = byId.get(settingId(s.id, f));
      if (v !== undefined) next[keyOf(s, f)] = v;
    }
    const enabling = byId.get(settingId(s.id, "enabled")) === true;
    for (const f of SEVERITY_FIELDS) {
      const k = keyOf(s, f);
      if (enabling && !isSeverity(next[k])) {
        const st = states[settingId(s.id, f)]!;
        next[k] = savedValue(st);
      }
    }
    for (const f of SEVERITY_FIELDS) {
      const k = keyOf(s, f);
      const floor = org[k];
      if (
        byId.has(settingId(s.id, f)) &&
        isSeverity(floor) &&
        isSeverity(next[k]) &&
        RANK[next[k]] < RANK[floor]
      ) {
        return {
          ok: false,
          message: m.belowFloor(
            s.id,
            f === "block" ? "block" : "quarantine",
            floor,
          ),
        };
      }
    }
    const touched = SEVERITY_FIELDS.some((f) => byId.has(settingId(s.id, f)));
    if (touched || enabling) {
      const shown = (f: Field) => {
        const v = savedValue(states[settingId(s.id, f)]!);
        return isSeverity(v) ? v : undefined;
      };
      const q =
        floorMerge(org[s.quarantineKey], next[s.quarantineKey]) ??
        shown("quarantine");
      const b = floorMerge(org[s.blockKey], next[s.blockKey]) ?? shown("block");
      if (q && b && RANK[b] < RANK[q]) {
        return { ok: false, message: m.blockBelowQuarantine(s.id) };
      }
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
    const n = daysOf(days);
    const floor = daysOf(org[MIN_AGE_KEYS.days]);
    if (n > 0 && n < floor)
      return { ok: false, message: m.minAgeBelowFloor(null, floor) };
    setOrDelete(next, MIN_AGE_KEYS.days, n > 0 ? n : undefined);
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
  for (const [id, key] of [
    [MIN_AGE_IDS.unknown, MIN_AGE_KEYS.unknown],
    [MIN_AGE_IDS.bypass, MIN_AGE_KEYS.bypass],
  ] as const) {
    const v = byId.get(id);
    if (v !== undefined) next[key] = v;
  }
  return { ok: true, value: next };
}

function setOrDelete(map: SettingsMap, key: string, value: unknown) {
  if (value === undefined) delete map[key];
  else map[key] = value;
}

/** The tenant's own map with one row's override removed (it inherits again). */
export function resetTenantSetting(own: SettingsMap, id: string): SettingsMap {
  const next: SettingsMap = { ...own };
  for (const s of SOURCES) {
    for (const f of [...BOOLEAN_FIELDS, ...SEVERITY_FIELDS]) {
      if (settingId(s.id, f) === id) delete next[keyOf(s, f)];
    }
  }
  for (const eco of ECOSYSTEMS) {
    if (ecoId(eco) !== id) continue;
    const list = (disabledList(own) ?? []).filter((x) => x !== eco);
    setOrDelete(next, DISABLED_KEY, list.length ? list : undefined);
  }
  for (const k of ["days", "overrides", "unknown", "bypass"] as const) {
    if (MIN_AGE_IDS[k] === id) delete next[MIN_AGE_KEYS[k]];
  }
  return next;
}

/** The organization's next own map: a floor of "none" removes the key; the denylist key is removed when empty. */
export function applyOrgChanges(
  org: SettingsMap,
  changes: readonly SettingChange[],
): SettingsMap {
  const next: SettingsMap = { ...org };
  const byId = new Map(changes.map((c) => [c.id, c.value]));
  for (const s of SOURCES) {
    for (const f of SEVERITY_FIELDS) {
      const v = byId.get(settingId(s.id, f));
      if (v === undefined) continue;
      setOrDelete(next, keyOf(s, f), v === NO_FLOOR ? undefined : v);
    }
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
    setOrDelete(next, MIN_AGE_KEYS.days, daysOf(days) || undefined);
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
  ] as const) {
    const v = byId.get(id);
    if (v !== undefined) setOrDelete(next, key, v === NOT_SET ? undefined : v);
  }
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
    if (c.id === MIN_AGE_IDS.days) return daysOf(c.value) < daysOf(before);
    if (c.id === MIN_AGE_IDS.overrides) {
      const was = decodeOverrides(before);
      const now = decodeOverrides(c.value);
      return Object.entries(was).some(([eco, n]) => (now[eco] ?? 0) < n);
    }
    if (c.id === MIN_AGE_IDS.unknown)
      return before === "block" && c.value === "allow";
    if (c.id === MIN_AGE_IDS.bypass)
      return before === "off" && c.value === "auto";
    if (c.id.startsWith("eco.")) return c.value === true;
    const field = c.id.split(".")[1];
    if (field === "quarantine" || field === "block") {
      return severityRank(c.value) > severityRank(before);
    }
    return before === true && c.value === false;
  });
}
