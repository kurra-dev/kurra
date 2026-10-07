// Turns the model's states into the groups settings-inheritance renders.
import {
  defineSetting,
  type SettingDefinition,
  type SettingGroup,
  type SettingState,
  type SettingValue,
} from "@/components/settings-inheritance";

import type { PoliciesMessages } from "./policies.messages";
import {
  choiceControl,
  daysControl,
  floorControl,
  optionalChoiceControl,
  overridesControl,
  severityControl,
  switchControl,
} from "./policy-controls";
import {
  BYPASS_MODES,
  ECOSYSTEMS,
  MIN_AGE_ECOSYSTEMS,
  MIN_AGE_IDS,
  MIN_AGE_KEYS,
  NOT_SET,
  SOURCES,
  UNKNOWN_ACTIONS,
  daysOf,
  decodeOverrides,
  ecoFloor,
  ecoId,
  isSeverity,
  overridesOf,
  settingId,
  type Field,
} from "./policy-model";
import type { SettingsMap } from "../../lib/types-policies";

type States = Record<string, SettingState>;

/** The per-ecosystem list as one line, for the value shown under a row. */
const overridesText = (v: SettingValue, m: PoliciesMessages): string => {
  const map = decodeOverrides(v);
  const parts = MIN_AGE_ECOSYSTEMS.filter((e) => (map[e] ?? 0) > 0).map((e) =>
    m.minAgeOverrideEntry(m.ecosystemName(e), map[e]!),
  );
  return parts.length ? parts.join(", ") : m.minAgeOverridesNone;
};

const overridesLabels = (m: PoliciesMessages, reason: string) => ({
  ecosystemName: m.ecosystemName,
  daysLabel: (eco: string) => m.minAgeOverrideDaysLabel(m.ecosystemName(eco)),
  removeLabel: m.minAgeOverrideRemove,
  removeBlocked: m.minAgeOverrideRemoveBlocked,
  addLabel: m.minAgeOverrideAddLabel,
  none: m.minAgeOverridesNone,
  unit: m.minAgeDaysUnit,
  reason,
});

export function tenantGroups(
  states: States,
  org: SettingsMap,
  withSources: boolean,
  withMinAge: boolean,
  m: PoliciesMessages,
): SettingGroup[] {
  const onOff = (v: SettingValue): string => (v ? m.on : m.off);
  const allowed = (v: SettingValue): string =>
    v ? m.ecosystemAllowed : m.ecosystemOff;
  const reasonFor = (s: SettingState) =>
    s.kind === "locked" ? m.lockedReason : m.inheritedReason;
  const groups: SettingGroup[] = [];
  const bool = (
    id: string,
    label: string,
    help: string,
    fmt: (v: SettingValue) => string = onOff,
  ): SettingDefinition => {
    const state = states[id]!;
    return defineSetting({
      id,
      label,
      help,
      state,
      format: fmt,
      control: switchControl(reasonFor(state)),
    });
  };
  const sev = (id: string, label: string, help: string, orgKey: string) => {
    const state = states[id]!;
    const floor = isSeverity(org[orgKey]) ? org[orgKey] : undefined;
    return defineSetting({
      id,
      label,
      help: floor ? `${help} ${m.floorNote(m.severityLabel(floor))}` : help,
      state,
      format: (v) => m.severityLabel(String(v)),
      control: severityControl({
        ...(floor ? { min: floor } : {}),
        reason: reasonFor(state),
        severityLabel: m.severityLabel,
        belowMinimum: m.belowMinimum,
      }),
    });
  };
  if (withSources) {
    for (const s of SOURCES) {
      const f = (field: Field) => settingId(s.id, field);
      const name = m.sourceName(s.id);
      groups.push({
        id: s.id,
        title: m.sourceGroup(s.id),
        settings: [
          bool(f("enabled"), m.enabledLabel(name), m.enabledHelp(s.id)),
          sev(
            f("quarantine"),
            m.quarantineLabel(name),
            m.quarantineHelp,
            s.quarantineKey,
          ),
          sev(f("block"), m.blockLabel(name), m.blockHelp, s.blockKey),
          bool(f("firstPull"), m.firstPullLabel(name), m.firstPullHelp(s.id)),
          bool(f("failClosed"), m.failClosedLabel(name), m.failClosedHelp),
        ],
      });
    }
  }
  if (withMinAge) {
    const orgDays = daysOf(org[MIN_AGE_KEYS.days]);
    const orgOv = overridesOf(org[MIN_AGE_KEYS.overrides]);
    const reason = (id: string) => reasonFor(states[id]!);
    groups.push({
      id: "minage",
      title: m.groupMinAge,
      settings: [
        defineSetting({
          id: MIN_AGE_IDS.days,
          label: m.minAgeDaysLabel,
          help: [
            m.minAgeDaysHelp,
            m.minAgeCoverage,
            ...(orgDays > 0 ? [m.minAgeFloorNote(orgDays)] : []),
          ].join(" "),
          state: states[MIN_AGE_IDS.days]!,
          format: (v) => m.minAgeDaysValue(Number(v)),
          control: daysControl({
            min: orgDays,
            reason: reason(MIN_AGE_IDS.days),
            unit: m.minAgeDaysUnit,
          }),
        }),
        defineSetting({
          id: MIN_AGE_IDS.overrides,
          label: m.minAgeOverridesLabel,
          help: m.minAgeOverridesHelp,
          state: states[MIN_AGE_IDS.overrides]!,
          format: (v) => overridesText(v, m),
          control: overridesControl({
            floors: Object.fromEntries(
              MIN_AGE_ECOSYSTEMS.map((e) => [e, ecoFloor(org, e)]),
            ),
            fixed: Object.keys(orgOv),
            ...overridesLabels(m, reason(MIN_AGE_IDS.overrides)),
          }),
        }),
        defineSetting({
          id: MIN_AGE_IDS.unknown,
          label: m.minAgeUnknownLabel,
          help: m.minAgeUnknownHelp,
          state: states[MIN_AGE_IDS.unknown]!,
          format: (v) => m.minAgeActionLabel(String(v)),
          control: choiceControl(
            UNKNOWN_ACTIONS,
            m.minAgeActionLabel,
            reason(MIN_AGE_IDS.unknown),
          ),
        }),
        defineSetting({
          id: MIN_AGE_IDS.bypass,
          label: m.minAgeBypassLabel,
          help: m.minAgeBypassHelp,
          state: states[MIN_AGE_IDS.bypass]!,
          format: (v) => m.minAgeBypassValue(String(v)),
          control: choiceControl(
            BYPASS_MODES,
            m.minAgeBypassValue,
            reason(MIN_AGE_IDS.bypass),
          ),
        }),
      ],
    });
  }
  groups.push({
    id: "eco",
    title: m.groupEcosystems,
    settings: ECOSYSTEMS.map((e) =>
      bool(
        ecoId(e),
        m.ecosystemLabel(m.ecosystemName(e)),
        m.ecosystemHelp(m.ecosystemName(e)),
        allowed,
      ),
    ),
  });
  return groups;
}

export function organizationGroups(
  states: States,
  withSources: boolean,
  withMinAge: boolean,
  m: PoliciesMessages,
): SettingGroup[] {
  const groups: SettingGroup[] = [];
  const floor = (id: string, label: string) =>
    defineSetting({
      id,
      label,
      help: m.floorHelp,
      state: states[id]!,
      format: (v) => m.severityLabel(String(v)),
      control: floorControl(m.lockedReason, m.severityLabel),
    });
  if (withSources) {
    for (const s of SOURCES) {
      const name = m.sourceName(s.id);
      groups.push({
        id: s.id,
        title: m.sourceGroup(s.id),
        settings: [
          floor(settingId(s.id, "quarantine"), m.floorQuarantineLabel(name)),
          floor(settingId(s.id, "block"), m.floorBlockLabel(name)),
        ],
      });
    }
  }
  if (withMinAge) {
    groups.push({
      id: "minage",
      title: m.groupMinAge,
      settings: [
        defineSetting({
          id: MIN_AGE_IDS.days,
          label: m.minAgeDaysLabel,
          help: `${m.minAgeDaysOrgHelp} ${m.minAgeCoverage}`,
          state: states[MIN_AGE_IDS.days]!,
          format: (v) => m.minAgeDaysValue(Number(v)),
          control: daysControl({
            min: 0,
            reason: m.lockedReason,
            unit: m.minAgeDaysUnit,
          }),
        }),
        defineSetting({
          id: MIN_AGE_IDS.overrides,
          label: m.minAgeOverridesLabel,
          help: m.minAgeOverridesHelp,
          state: states[MIN_AGE_IDS.overrides]!,
          format: (v) => overridesText(v, m),
          control: overridesControl({
            floors: {},
            fixed: [],
            ...overridesLabels(m, m.lockedReason),
          }),
        }),
        defineSetting({
          id: MIN_AGE_IDS.unknown,
          label: m.minAgeUnknownLabel,
          help: m.minAgeUnknownHelp,
          state: states[MIN_AGE_IDS.unknown]!,
          format: (v) => m.minAgeActionLabel(String(v)),
          control: optionalChoiceControl(
            NOT_SET,
            UNKNOWN_ACTIONS,
            m.minAgeActionLabel,
            m.lockedReason,
          ),
        }),
        defineSetting({
          id: MIN_AGE_IDS.bypass,
          label: m.minAgeBypassLabel,
          help: m.minAgeBypassHelp,
          state: states[MIN_AGE_IDS.bypass]!,
          format: (v) => m.minAgeBypassValue(String(v)),
          control: optionalChoiceControl(
            NOT_SET,
            BYPASS_MODES,
            m.minAgeBypassValue,
            m.lockedReason,
          ),
        }),
      ],
    });
  }
  groups.push({
    id: "eco",
    title: m.groupEcosystems,
    settings: ECOSYSTEMS.map((e) =>
      defineSetting({
        id: ecoId(e),
        label: m.ecosystemLabel(m.ecosystemName(e)),
        help: m.ecosystemOrgHelp(m.ecosystemName(e)),
        state: states[ecoId(e)]!,
        format: (v) => (v ? m.ecosystemAllowed : m.ecosystemOff),
        control: switchControl(m.lockedReason),
      }),
    ),
  });
  return groups;
}
