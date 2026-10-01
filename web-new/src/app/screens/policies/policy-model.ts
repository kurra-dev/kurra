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

export interface SourceDef {
  id: "npm" | "osv";
  name: string;
  scope: string;
  enabledKey: string;
  quarantineKey: string;
  blockKey: string;
  firstPullKey: string;
  failClosedKey: string;
}

export const SOURCES: readonly SourceDef[] = [
  {
    id: "npm",
    name: "npm advisories",
    scope: "registry.npmjs.org's own advisory feed",
    enabledKey: "npm_advisory_quarantine_enabled",
    quarantineKey: "npm_advisory_quarantine_severity",
    blockKey: "npm_advisory_block_severity",
    firstPullKey: "npm_advisory_quarantine_block_first_pull",
    failClosedKey: "npm_advisory_quarantine_fail_closed",
  },
  {
    id: "osv",
    name: "OSV.dev",
    scope: "Cargo, Go, Maven and NuGet",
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

/** Every settings key the page writes: anything else in a map is carried through untouched. */
export const OWNED_KEYS: readonly string[] = [
  DISABLED_KEY,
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
  return out;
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
  return out;
}

const savedValue = (s: SettingState): SettingValue =>
  s.kind === "inherited" ? s.inherited : s.value;

export type Result<T> = { ok: true; value: T } | { ok: false; message: string };

export interface PolicyMessages {
  belowFloor: (label: string, floor: string) => string;
  blockBelowQuarantine: (source: string) => string;
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const severityLabel = (v: SettingValue) =>
  v === NO_FLOOR ? "No minimum" : cap(String(v));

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
            `${s.name}: ${f === "block" ? "Block at" : "Quarantine at"}`,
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
        return { ok: false, message: m.blockBelowQuarantine(s.name) };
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
    if (c.id.startsWith("eco.")) return c.value === true;
    const field = c.id.split(".")[1];
    if (field === "quarantine" || field === "block") {
      return severityRank(c.value) > severityRank(before);
    }
    return before === true && c.value === false;
  });
}
