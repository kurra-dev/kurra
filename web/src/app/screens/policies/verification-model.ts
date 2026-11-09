// The pure part of the upstream verification and build attestation policies: which keys they own, how a settings map
// becomes inheritance rows, and how edited rows become the next map. The merge rules mirror internal/tenancy
// (signature.go, attestation.go): modes are floors where the stricter wins; the attestation scope adds the organization's
// and the tenant's lists together; the publisher lists both apply, so a tenant list can only narrow.
import type {
  SettingState,
  SettingValue,
} from "@/components/settings-inheritance";

import { coveredBy } from "../../lib/control-coverage";
import type { SettingsMap, TenantWithSettings } from "../../lib/types-policies";

type States = Record<string, SettingState>;
export type Result<T> = { ok: true; value: T } | { ok: false; message: string };

export const MODES = ["off", "warn", "require"] as const;
export type Mode = (typeof MODES)[number];

/** Strictest last: a higher rank refuses more. Anything that is not a mode ranks below every mode. */
export const modeRank = (v: unknown): number =>
  typeof v === "string" ? MODES.indexOf(v as Mode) : -1;

export const modeOf = (v: unknown): Mode | undefined =>
  modeRank(v) >= 0 ? (v as Mode) : undefined;

/** The ecosystems whose files carry an upstream verification record (a signature or a checksum). */
export const SIGNATURE_ECOSYSTEMS: readonly string[] =
  coveredBy("registry_signature");

/** The ecosystems whose files can carry a build attestation. */
export const ATTESTATION_ECOSYSTEMS: readonly string[] =
  coveredBy("build_attestation");

/** Server limits on a pattern list (internal/tenancy/attestation.go). */
export const MAX_PATTERNS = 200;
export const MAX_PATTERN_LENGTH = 256;

export const VERIFICATION_KEYS = {
  sigMode: "signature_policy",
  sigOverrides: "signature_policy_overrides",
  attMode: "attestation_policy",
  attOverrides: "attestation_policy_overrides",
  attScope: "attestation_scope",
  attPublishers: "attestation_publishers",
} as const;

export const VERIFICATION_IDS = {
  sigMode: "sig.mode",
  sigOverrides: "sig.overrides",
  attMode: "att.mode",
  attOverrides: "att.overrides",
  attScope: "att.scope",
  attPublishers: "att.publishers",
} as const;

type VerificationField = keyof typeof VERIFICATION_KEYS;
const FIELDS = Object.keys(VERIFICATION_KEYS) as VerificationField[];

/** The ecosystems a row's override map may name. */
export const ecosystemsOf = (id: string): readonly string[] =>
  id === VERIFICATION_IDS.sigOverrides
    ? SIGNATURE_ECOSYSTEMS
    : ATTESTATION_ECOSYSTEMS;

const isModeRow = (id: string) =>
  id === VERIFICATION_IDS.sigMode || id === VERIFICATION_IDS.attMode;
const isOverridesRow = (id: string) =>
  id === VERIFICATION_IDS.sigOverrides || id === VERIFICATION_IDS.attOverrides;
const isListRow = (id: string) =>
  id === VERIFICATION_IDS.attScope || id === VERIFICATION_IDS.attPublishers;

const keyOfId = (id: string): string | undefined =>
  FIELDS.map((f) => [VERIFICATION_IDS[f], VERIFICATION_KEYS[f]] as const).find(
    ([i]) => i === id,
  )?.[1];

/** True for a row this module owns. */
export const isVerificationId = (id: string): boolean =>
  keyOfId(id) !== undefined;

const stricter = (a: Mode, b: Mode): Mode =>
  modeRank(a) >= modeRank(b) ? a : b;

/* ---- per-ecosystem modes ---------------------------------------------------------------------------------------- */

/** The per-ecosystem modes of a settings value: only listed ecosystems, only modes that refuse something. */
export function modeOverridesOf(
  v: unknown,
  ecosystems: readonly string[],
): Record<string, Mode> {
  const out: Record<string, Mode> = {};
  if (typeof v !== "object" || v === null || Array.isArray(v)) return out;
  for (const e of ecosystems) {
    const mode = modeOf((v as Record<string, unknown>)[e]);
    if (mode && mode !== "off") out[e] = mode;
  }
  return out;
}

/** The row value for a set of per-ecosystem modes: canonical JSON, so equal sets compare equal. */
export const encodeModes = (
  map: Readonly<Record<string, string>>,
  ecosystems: readonly string[],
): string =>
  JSON.stringify(
    ecosystems.filter((e) => map[e] !== undefined).map((e) => [e, map[e]]),
  );

/** The inverse of encodeModes. */
export function decodeModes(
  v: unknown,
  ecosystems: readonly string[],
): Record<string, Mode> {
  const out: Record<string, Mode> = {};
  if (typeof v !== "string") return out;
  try {
    const list: unknown = JSON.parse(v);
    if (!Array.isArray(list)) return out;
    for (const entry of list as unknown[]) {
      if (!Array.isArray(entry)) continue;
      const [e, mode] = entry as [unknown, unknown];
      if (typeof e === "string" && ecosystems.includes(e) && modeOf(mode))
        out[e] = mode as Mode;
    }
  } catch {
    return {};
  }
  return out;
}

/** The least strict mode a tenant may set for an ecosystem: the larger of the organization's base and its override. */
export const modeFloor = (
  base: unknown,
  orgOverrides: Readonly<Record<string, Mode>>,
  eco: string,
): Mode => stricter(modeOf(base) ?? "off", orgOverrides[eco] ?? "off");

/* ---- pattern lists ---------------------------------------------------------------------------------------------- */

/** Trimmed, non-empty, unique patterns, in order. */
export function normalizePatterns(list: readonly unknown[]): string[] {
  const out: string[] = [];
  for (const e of list) {
    if (typeof e !== "string") continue;
    const s = e.trim();
    if (s && !out.includes(s)) out.push(s);
  }
  return out;
}

/** The patterns a settings value holds; anything that is not a list is empty. */
export const patternsOf = (v: unknown): string[] =>
  Array.isArray(v) ? normalizePatterns(v) : [];

export const encodePatterns = (list: readonly string[]): string =>
  JSON.stringify(normalizePatterns(list));

export function decodePatterns(v: unknown): string[] {
  if (typeof v !== "string") return [];
  try {
    const list: unknown = JSON.parse(v);
    return Array.isArray(list) ? normalizePatterns(list) : [];
  } catch {
    return [];
  }
}

/** What is wrong with a pattern list the server would refuse, or null. */
export function patternListProblem(
  list: readonly string[],
): "too-many" | "too-long" | null {
  if (list.length > MAX_PATTERNS) return "too-many";
  if (list.some((p) => p.length > MAX_PATTERN_LENGTH)) return "too-long";
  return null;
}

/* ---- rows ------------------------------------------------------------------------------------------------------- */

const modeState = (own: SettingsMap, org: SettingsMap, key: string) => {
  const floor = modeOf(org[key]) ?? "off";
  const mine = modeOf(own[key]);
  const applied = mine ? stricter(mine, floor) : floor;
  return mine
    ? ({
        kind: "overridden",
        value: applied,
        inherited: floor,
        ...(applied !== mine ? { ignored: mine } : {}),
      } as const)
    : ({ kind: "inherited", inherited: floor } as const);
};

function overridesState(
  own: SettingsMap,
  org: SettingsMap,
  key: string,
  ecosystems: readonly string[],
): SettingState {
  const orgOv = modeOverridesOf(org[key], ecosystems);
  const ownOv = modeOverridesOf(own[key], ecosystems);
  const merged: Record<string, Mode> = { ...orgOv };
  for (const [e, mode] of Object.entries(ownOv))
    merged[e] = stricter(mode, merged[e] ?? "off");
  const inherited = encodeModes(orgOv, ecosystems);
  return Object.keys(ownOv).length
    ? { kind: "overridden", value: encodeModes(merged, ecosystems), inherited }
    : { kind: "inherited", inherited };
}

/** The tenant's six rows. */
export function tenantVerificationStates(
  own: SettingsMap,
  org: SettingsMap,
): States {
  const K = VERIFICATION_KEYS;
  const I = VERIFICATION_IDS;
  const orgScope = patternsOf(org[K.attScope]);
  const ownScope = patternsOf(own[K.attScope]);
  const scope = [...orgScope, ...ownScope.filter((p) => !orgScope.includes(p))];
  const orgPublishers = patternsOf(org[K.attPublishers]);
  const ownPublishers = patternsOf(own[K.attPublishers]);
  return {
    [I.sigMode]: modeState(own, org, K.sigMode),
    [I.sigOverrides]: overridesState(
      own,
      org,
      K.sigOverrides,
      SIGNATURE_ECOSYSTEMS,
    ),
    [I.attMode]: modeState(own, org, K.attMode),
    [I.attOverrides]: overridesState(
      own,
      org,
      K.attOverrides,
      ATTESTATION_ECOSYSTEMS,
    ),
    [I.attScope]:
      scope.length > orgScope.length
        ? {
            kind: "overridden",
            value: encodePatterns(scope),
            inherited: encodePatterns(orgScope),
          }
        : { kind: "inherited", inherited: encodePatterns(orgScope) },
    // The tenant's own list narrows the organization's: both apply, so it is shown on its own, not merged into it.
    [I.attPublishers]: ownPublishers.length
      ? {
          kind: "overridden",
          value: encodePatterns(ownPublishers),
          inherited: encodePatterns(orgPublishers),
        }
      : { kind: "inherited", inherited: encodePatterns(orgPublishers) },
  };
}

/** The organization's six rows, with how many tenants set their own. */
export function orgVerificationStates(
  org: SettingsMap,
  tenants: readonly TenantWithSettings[],
): States {
  const K = VERIFICATION_KEYS;
  const I = VERIFICATION_IDS;
  const total = tenants.length;
  const count = (set: (s: SettingsMap) => boolean) => ({
    total,
    overriding: tenants.filter((x) => set(x.settings ?? {})).length,
  });
  return {
    [I.sigMode]: {
      kind: "source",
      value: modeOf(org[K.sigMode]) ?? "off",
      tenants: count((s) => modeOf(s[K.sigMode]) !== undefined),
    },
    [I.sigOverrides]: {
      kind: "source",
      value: encodeModes(
        modeOverridesOf(org[K.sigOverrides], SIGNATURE_ECOSYSTEMS),
        SIGNATURE_ECOSYSTEMS,
      ),
      tenants: count(
        (s) =>
          Object.keys(modeOverridesOf(s[K.sigOverrides], SIGNATURE_ECOSYSTEMS))
            .length > 0,
      ),
    },
    [I.attMode]: {
      kind: "source",
      value: modeOf(org[K.attMode]) ?? "off",
      tenants: count((s) => modeOf(s[K.attMode]) !== undefined),
    },
    [I.attOverrides]: {
      kind: "source",
      value: encodeModes(
        modeOverridesOf(org[K.attOverrides], ATTESTATION_ECOSYSTEMS),
        ATTESTATION_ECOSYSTEMS,
      ),
      tenants: count(
        (s) =>
          Object.keys(
            modeOverridesOf(s[K.attOverrides], ATTESTATION_ECOSYSTEMS),
          ).length > 0,
      ),
    },
    [I.attScope]: {
      kind: "source",
      value: encodePatterns(patternsOf(org[K.attScope])),
      tenants: count((s) => patternsOf(s[K.attScope]).length > 0),
    },
    [I.attPublishers]: {
      kind: "source",
      value: encodePatterns(patternsOf(org[K.attPublishers])),
      tenants: count((s) => patternsOf(s[K.attPublishers]).length > 0),
    },
  };
}

/* ---- writing ---------------------------------------------------------------------------------------------------- */

export interface VerificationMessages {
  /** `ecosystem` is null for the base mode. */
  modeBelowFloor: (ecosystem: string | null, floor: Mode) => string;
  patternListTooLong: () => string;
  patternTooLong: () => string;
}

function setOrDelete(map: SettingsMap, key: string, value: unknown) {
  if (value === undefined) delete map[key];
  else map[key] = value;
}

const problemMessage = (
  p: "too-many" | "too-long",
  m: VerificationMessages,
): string => (p === "too-many" ? m.patternListTooLong() : m.patternTooLong());

/**
 * Applies the tenant's edits of these rows to `next` (a copy of the tenant's own map). Writes only what the tenant sets
 * itself: a per-ecosystem mode or a scope pattern the organization alone supplies is never copied in. Fails (nothing
 * written) on a mode below the organization's floor or a list the server would refuse.
 */
export function applyTenantVerification(
  next: SettingsMap,
  own: SettingsMap,
  org: SettingsMap,
  byId: ReadonlyMap<string, SettingValue>,
  m: VerificationMessages,
): Result<null> {
  const K = VERIFICATION_KEYS;
  const I = VERIFICATION_IDS;

  for (const [id, key] of [
    [I.sigMode, K.sigMode],
    [I.attMode, K.attMode],
  ] as const) {
    const v = byId.get(id);
    if (v === undefined) continue;
    const mode = modeOf(v);
    const floor = modeOf(org[key]) ?? "off";
    if (mode && modeRank(mode) < modeRank(floor))
      return { ok: false, message: m.modeBelowFloor(null, floor) };
    setOrDelete(next, key, mode && mode !== "off" ? mode : undefined);
  }

  for (const [id, key, baseKey, ecosystems] of [
    [I.sigOverrides, K.sigOverrides, K.sigMode, SIGNATURE_ECOSYSTEMS],
    [I.attOverrides, K.attOverrides, K.attMode, ATTESTATION_ECOSYSTEMS],
  ] as const) {
    const v = byId.get(id);
    if (v === undefined) continue;
    const ownOv = modeOverridesOf(own[key], ecosystems);
    const orgOv = modeOverridesOf(org[key], ecosystems);
    const base = org[baseKey];
    const written: Record<string, Mode> = {};
    for (const [eco, mode] of Object.entries(decodeModes(v, ecosystems))) {
      if (mode === "off") continue;
      const floor = modeFloor(base, orgOv, eco);
      if (modeRank(mode) < modeRank(floor))
        return { ok: false, message: m.modeBelowFloor(eco, floor) };
      // Only what the tenant sets itself: a mode the organization alone raises is not copied into the tenant.
      if (
        ownOv[eco] === undefined &&
        modeRank(mode) <= modeRank(orgOv[eco] ?? "off")
      )
        continue;
      written[eco] = mode;
    }
    setOrDelete(next, key, Object.keys(written).length ? written : undefined);
  }

  const scope = byId.get(I.attScope);
  if (scope !== undefined) {
    const orgScope = patternsOf(org[K.attScope]);
    const added = decodePatterns(scope).filter((p) => !orgScope.includes(p));
    const problem = patternListProblem([...orgScope, ...added]);
    if (problem) return { ok: false, message: problemMessage(problem, m) };
    setOrDelete(next, K.attScope, added.length ? added : undefined);
  }

  const publishers = byId.get(I.attPublishers);
  if (publishers !== undefined) {
    const mine = decodePatterns(publishers);
    const orgPublishers = patternsOf(org[K.attPublishers]);
    const problem = patternListProblem(mine);
    if (problem) return { ok: false, message: problemMessage(problem, m) };
    // A list identical to the organization's, with none of the tenant's own, changes nothing: it is not copied in.
    const same =
      mine.length === orgPublishers.length &&
      mine.every((p, i) => p === orgPublishers[i]);
    if (!(same && patternsOf(own[K.attPublishers]).length === 0))
      setOrDelete(next, K.attPublishers, mine.length ? mine : undefined);
  }
  return { ok: true, value: null };
}

/** Applies the organization's edits of these rows to `next` (a copy of its map): an empty or "off" value removes the key. */
export function applyOrgVerification(
  next: SettingsMap,
  byId: ReadonlyMap<string, SettingValue>,
): void {
  const K = VERIFICATION_KEYS;
  const I = VERIFICATION_IDS;
  for (const [id, key] of [
    [I.sigMode, K.sigMode],
    [I.attMode, K.attMode],
  ] as const) {
    const v = byId.get(id);
    if (v === undefined) continue;
    const mode = modeOf(v);
    setOrDelete(next, key, mode && mode !== "off" ? mode : undefined);
  }
  for (const [id, key, ecosystems] of [
    [I.sigOverrides, K.sigOverrides, SIGNATURE_ECOSYSTEMS],
    [I.attOverrides, K.attOverrides, ATTESTATION_ECOSYSTEMS],
  ] as const) {
    const v = byId.get(id);
    if (v === undefined) continue;
    const kept: Record<string, Mode> = {};
    for (const [eco, mode] of Object.entries(decodeModes(v, ecosystems)))
      if (mode !== "off") kept[eco] = mode;
    setOrDelete(next, key, Object.keys(kept).length ? kept : undefined);
  }
  for (const [id, key] of [
    [I.attScope, K.attScope],
    [I.attPublishers, K.attPublishers],
  ] as const) {
    const v = byId.get(id);
    if (v === undefined) continue;
    const list = decodePatterns(v);
    setOrDelete(next, key, list.length ? list : undefined);
  }
}

/** Removes the tenant's override of one of these rows (it inherits again). */
export function resetVerification(next: SettingsMap, id: string): void {
  const key = keyOfId(id);
  if (key) delete next[key];
}

/**
 * Whether an edit of one of these rows makes enforcement weaker, or undefined when `id` is not one of them. A lower
 * mode weakens; so does taking a scope pattern out. A publisher list weakens when it accepts a publisher it did not
 * before (a pattern added) or stops narrowing (cleared).
 */
export function verificationWeakens(
  id: string,
  before: SettingValue,
  value: SettingValue,
): boolean | undefined {
  if (isModeRow(id)) return modeRank(value) < modeRank(before);
  if (isOverridesRow(id)) {
    const e = ecosystemsOf(id);
    const was = decodeModes(before, e);
    const now = decodeModes(value, e);
    return Object.entries(was).some(
      ([eco, mode]) => modeRank(now[eco] ?? "off") < modeRank(mode),
    );
  }
  if (id === VERIFICATION_IDS.attScope) {
    const now = decodePatterns(value);
    return decodePatterns(before).some((p) => !now.includes(p));
  }
  if (id === VERIFICATION_IDS.attPublishers) {
    const was = decodePatterns(before);
    const now = decodePatterns(value);
    // An empty list accepts every publisher, so a first entry narrows it.
    if (was.length === 0) return false;
    return now.length === 0 || now.some((p) => !was.includes(p));
  }
  return undefined;
}

/** True for a row that holds a list rather than a single value. */
export const isListId = isListRow;
export const isOverridesId = isOverridesRow;
export const isModeId = isModeRow;

/** Every settings key these rows write. */
export const VERIFICATION_OWNED_KEYS: readonly string[] =
  Object.values(VERIFICATION_KEYS);
