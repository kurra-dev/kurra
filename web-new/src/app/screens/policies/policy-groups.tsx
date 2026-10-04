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
  floorControl,
  severityControl,
  switchControl,
} from "./policy-controls";
import {
  ECOSYSTEMS,
  SOURCES,
  ecoId,
  isSeverity,
  settingId,
  type Field,
} from "./policy-model";
import type { SettingsMap } from "../../lib/types-policies";

type States = Record<string, SettingState>;

export function tenantGroups(
  states: States,
  org: SettingsMap,
  withSources: boolean,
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
