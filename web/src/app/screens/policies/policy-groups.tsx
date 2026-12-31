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
  modeControl,
  modeOverridesControl,
  optionalChoiceControl,
  overridesControl,
  patternListControl,
  severityControl,
  switchControl,
} from "./policy-controls";
import {
  ATTESTATION_ECOSYSTEMS,
  SIGNATURE_ECOSYSTEMS,
  VERIFICATION_IDS,
  VERIFICATION_KEYS,
  decodeModes,
  decodePatterns,
  modeFloor,
  modeOf,
  modeOverridesOf,
  patternsOf,
} from "./verification-model";
import {
  ADVISORY_KEYS,
  BYPASS_MODES,
  ECOSYSTEMS,
  IMAGE_MODES,
  MIN_AGE_ECOSYSTEMS,
  MIN_AGE_IDS,
  MIN_AGE_KEYS,
  NOT_SET,
  REPUTATION_ACTIONS,
  REPUTATION_ID,
  UNKNOWN_ACTIONS,
  daysOf,
  decodeOverrides,
  ecoFloor,
  ecoId,
  isSeverity,
  overridesOf,
  settingId,
  uncoveredOverrides,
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

/** `help`, and a note naming what `stored` holds for an ecosystem the policy does not cover (the rows never offer one). */
const withUncoveredNote = (
  help: string,
  stored: unknown,
  covered: readonly string[],
  m: PoliciesMessages,
): string => {
  const names = uncoveredOverrides(stored, covered);
  return names.length ? `${help} ${m.uncoveredOverridesNote(names)}` : help;
};

const modeOverridesText = (
  v: SettingValue,
  ecosystems: readonly string[],
  m: PoliciesMessages,
): string => {
  const map = decodeModes(v, ecosystems);
  const parts = ecosystems
    .filter((e) => map[e] !== undefined)
    .map((e) =>
      m.verificationOverrideEntry(m.ecosystemName(e), m.modeLabel(map[e]!)),
    );
  return parts.length ? parts.join(", ") : m.verificationOverridesNone;
};

const patternsText = (v: SettingValue, none: string): string => {
  const list = decodePatterns(v);
  return list.length ? list.join(", ") : none;
};

/**
 * The upstream verification and build attestation groups. At tenant level `org` is the organization's map: a mode is
 * never less strict than its own, and the organization's patterns show in the lists it supplies. `stored` is the map
 * being edited.
 */
function verificationGroups(
  states: States,
  org: SettingsMap | null,
  stored: SettingsMap,
  m: PoliciesMessages,
  readOnlyReason: string,
): SettingGroup[] {
  const K = VERIFICATION_KEYS;
  const I = VERIFICATION_IDS;
  const tenant = org !== null;
  const reasonOf = (id: string) =>
    states[id]!.kind === "locked" ? m.lockedReason : readOnlyReason;
  const orgMap = org ?? {};
  const mode = (
    id: string,
    key: string,
    label: string,
    help: string,
  ): SettingDefinition => {
    const floor = tenant ? (modeOf(orgMap[key]) ?? "off") : undefined;
    return defineSetting({
      id,
      label,
      help,
      state: states[id]!,
      format: (v) => m.modeLabel(String(v)),
      control: modeControl({
        ...(floor ? { min: floor } : {}),
        reason: reasonOf(id),
        label: m.modeLabel,
        belowMinimum: m.modeBelowMinimum,
      }),
    });
  };
  const overrides = (
    id: string,
    key: string,
    baseKey: string,
    ecosystems: readonly string[],
    label: string,
    help: string,
  ): SettingDefinition => {
    const orgOv = modeOverridesOf(orgMap[key], ecosystems);
    return defineSetting({
      id,
      label,
      help: withUncoveredNote(help, stored[key], ecosystems, m),
      state: states[id]!,
      format: (v) => modeOverridesText(v, ecosystems, m),
      control: modeOverridesControl({
        ecosystems,
        floors: tenant
          ? Object.fromEntries(
              ecosystems.map((e) => [e, modeFloor(orgMap[baseKey], orgOv, e)]),
            )
          : {},
        fixed: tenant ? Object.keys(orgOv) : [],
        ecosystemName: m.ecosystemName,
        modeLabel: m.modeLabel,
        modeAriaLabel: (eco) =>
          m.verificationOverrideModeLabel(m.ecosystemName(eco)),
        removeLabel: m.verificationOverrideRemove,
        removeBlocked: m.verificationOverrideRemoveBlocked,
        addLabel: m.minAgeOverrideAddLabel,
        none: m.verificationOverridesNone,
        belowMinimum: m.modeBelowMinimum,
        reason: reasonOf(id),
      }),
    });
  };
  const list = (
    id: string,
    key: string,
    label: string,
    help: string,
    none: string,
    {
      fixedFromOrg,
      baseline,
    }: { fixedFromOrg: boolean; baseline: (formatted: string) => string },
  ): SettingDefinition => {
    const orgPatterns = patternsOf(orgMap[key]);
    return defineSetting({
      id,
      label,
      help,
      baseline,
      state: states[id]!,
      format: (v) => patternsText(v, none),
      control: patternListControl({
        fixed: tenant && fixedFromOrg ? orgPatterns : [],
        fieldLabel: m.patternFieldLabel,
        placeholder: m.patternPlaceholder,
        addButton: m.patternAdd,
        removeLabel: m.patternRemove,
        removeBlocked: m.patternRemoveBlocked,
        none,
        tooLong: m.patternTooLong,
        tooMany: m.patternListTooLong,
        duplicate: m.patternDuplicate,
        reason: reasonOf(id),
      }),
    });
  };
  return [
    {
      id: "verification",
      title: m.groupVerification,
      settings: [
        mode(
          I.sigMode,
          K.sigMode,
          m.verificationModeLabel,
          m.verificationModeHelp,
        ),
        overrides(
          I.sigOverrides,
          K.sigOverrides,
          K.sigMode,
          SIGNATURE_ECOSYSTEMS,
          m.verificationOverridesLabel,
          m.verificationOverridesHelp,
        ),
      ],
    },
    {
      id: "attestation",
      title: m.groupAttestation,
      settings: [
        mode(
          I.attMode,
          K.attMode,
          m.attestationModeLabel,
          m.attestationModeHelp,
        ),
        overrides(
          I.attOverrides,
          K.attOverrides,
          K.attMode,
          ATTESTATION_ECOSYSTEMS,
          m.attestationOverridesLabel,
          m.attestationOverridesHelp,
        ),
        list(
          I.attScope,
          K.attScope,
          m.attestationScopeLabel,
          tenant ? m.attestationScopeHelp : m.attestationScopeOrgHelp,
          m.patternsNone,
          { fixedFromOrg: true, baseline: m.scopeBaseline },
        ),
        list(
          I.attPublishers,
          K.attPublishers,
          m.attestationPublishersLabel,
          tenant ? m.attestationPublishersHelp : m.attestationPublishersOrgHelp,
          m.attestationPublishersNone,
          { fixedFromOrg: false, baseline: m.publishersBaseline },
        ),
      ],
    },
  ];
}

export function tenantGroups(
  states: States,
  org: SettingsMap,
  own: SettingsMap,
  withSources: boolean,
  withVerification: boolean,
  m: PoliciesMessages,
  /** Container images are checked from their SBOMs: the organization has SBOMs as well as advisory blocking. */
  withImages = false,
  /** Why the form can't be edited, for a role without the write permission. */
  readOnlyReason = m.readOnlyNoWrite,
): SettingGroup[] {
  const onOff = (v: SettingValue): string => (v ? m.on : m.off);
  const allowed = (v: SettingValue): string =>
    v ? m.ecosystemAllowed : m.ecosystemOff;
  const reasonFor = (s: SettingState) =>
    s.kind === "locked" ? m.lockedReason : readOnlyReason;
  const groups: SettingGroup[] = [];
  const bool = (
    id: string,
    label: string,
    help: string,
    fmt: (v: SettingValue) => string = onOff,
    baseline?: (formatted: string) => string,
  ): SettingDefinition => {
    const state = states[id]!;
    return defineSetting({
      id,
      label,
      help,
      ...(baseline ? { baseline } : {}),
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
      help,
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
    groups.push({
      id: "advisory",
      title: m.groupAdvisories,
      settings: [
        bool(settingId("enabled"), m.enabledLabel, m.enabledHelp),
        sev(settingId("block"), m.blockLabel, m.blockHelp, ADVISORY_KEYS.block),
        bool(settingId("firstPull"), m.firstPullLabel, m.firstPullHelp),
        bool(settingId("failClosed"), m.failClosedLabel, m.failClosedHelp),
        ...(withImages
          ? [
              defineSetting({
                id: settingId("imageMode"),
                label: m.imageModeLabel,
                help: m.imageModeHelp,
                state: states[settingId("imageMode")]!,
                format: (v) => m.imageModeValue(String(v)),
                control: choiceControl(
                  IMAGE_MODES,
                  m.imageModeValue,
                  reasonFor(states[settingId("imageMode")]!),
                ),
              }),
              bool(
                settingId("imageBlockUnknown"),
                m.imageBlockUnknownLabel,
                m.imageBlockUnknownHelp,
              ),
            ]
          : []),
      ],
    });
  }
  const orgDays = daysOf(org[MIN_AGE_KEYS.days]);
  const orgOv = overridesOf(org[MIN_AGE_KEYS.overrides]);
  const reason = (id: string) => reasonFor(states[id]!);
  groups.push({
    id: "minage",
    title: m.groupMinAge,
    settings: [
      defineSetting({
        id: REPUTATION_ID,
        label: m.reputationLabel,
        help: m.reputationHelp,
        state: states[REPUTATION_ID]!,
        format: (v) => m.reputationValue(String(v)),
        control: choiceControl(
          REPUTATION_ACTIONS,
          m.reputationValue,
          reason(REPUTATION_ID),
        ),
      }),
      defineSetting({
        id: MIN_AGE_IDS.days,
        label: m.minAgeDaysLabel,
        help: `${m.minAgeDaysHelp} ${m.minAgeCoverage}`,
        state: states[MIN_AGE_IDS.days]!,
        format: (v) => m.minAgeDaysValue(Number(v)),
        control: daysControl({
          min: orgDays,
          reason: reason(MIN_AGE_IDS.days),
          unit: m.minAgeDaysUnit,
          notSet: NOT_SET,
        }),
      }),
      defineSetting({
        id: MIN_AGE_IDS.overrides,
        label: m.minAgeOverridesLabel,
        help: withUncoveredNote(
          m.minAgeOverridesHelp,
          own[MIN_AGE_KEYS.overrides],
          MIN_AGE_ECOSYSTEMS,
          m,
        ),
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
  if (withVerification)
    groups.push(...verificationGroups(states, org, own, m, readOnlyReason));
  groups.push({
    id: "eco",
    title: m.groupEcosystems,
    settings: ECOSYSTEMS.map((e) =>
      bool(
        ecoId(e),
        m.ecosystemLabel(m.ecosystemName(e)),
        m.ecosystemHelp(m.ecosystemName(e)),
        allowed,
        m.ecosystemBaseline,
      ),
    ),
  });
  return groups;
}

export function organizationGroups(
  states: States,
  org: SettingsMap,
  withSources: boolean,
  withVerification: boolean,
  m: PoliciesMessages,
  /** Why the form can't be edited, for a role without the write permission. */
  readOnlyReason = m.readOnlyOrgNoWrite,
): SettingGroup[] {
  const groups: SettingGroup[] = [];
  const floor = (id: string, label: string) =>
    defineSetting({
      id,
      label,
      help: m.floorHelp,
      state: states[id]!,
      format: (v) => m.severityLabel(String(v)),
      control: floorControl(readOnlyReason, m.severityLabel),
    });
  if (withSources) {
    groups.push({
      id: "advisory",
      title: m.groupAdvisories,
      settings: [floor(settingId("block"), m.floorBlockLabel)],
    });
  }
  groups.push({
    id: "minage",
    title: m.groupMinAge,
    settings: [
      defineSetting({
        id: REPUTATION_ID,
        label: m.reputationLabel,
        help: m.reputationOrgHelp,
        state: states[REPUTATION_ID]!,
        format: (v) => m.reputationValue(String(v)),
        control: optionalChoiceControl(
          NOT_SET,
          REPUTATION_ACTIONS,
          m.reputationValue,
          readOnlyReason,
        ),
      }),
      defineSetting({
        id: MIN_AGE_IDS.days,
        label: m.minAgeDaysLabel,
        help: `${m.minAgeDaysOrgHelp} ${m.minAgeCoverage}`,
        state: states[MIN_AGE_IDS.days]!,
        format: (v) =>
          v === NOT_SET ? m.minAgeDaysNotSet : m.minAgeDaysValue(Number(v)),
        control: daysControl({
          min: 0,
          reason: readOnlyReason,
          unit: m.minAgeDaysUnit,
          notSet: NOT_SET,
        }),
      }),
      defineSetting({
        id: MIN_AGE_IDS.overrides,
        label: m.minAgeOverridesLabel,
        help: withUncoveredNote(
          m.minAgeOverridesHelp,
          org[MIN_AGE_KEYS.overrides],
          MIN_AGE_ECOSYSTEMS,
          m,
        ),
        state: states[MIN_AGE_IDS.overrides]!,
        format: (v) => overridesText(v, m),
        control: overridesControl({
          floors: {},
          fixed: [],
          ...overridesLabels(m, readOnlyReason),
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
          readOnlyReason,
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
          readOnlyReason,
        ),
      }),
    ],
  });
  if (withVerification)
    groups.push(...verificationGroups(states, null, org, m, readOnlyReason));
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
        control: switchControl(readOnlyReason),
      }),
    ),
  });
  return groups;
}
