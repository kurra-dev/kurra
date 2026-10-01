// Turns the model's states into the groups settings-inheritance renders.
import {
  defineSetting,
  type SettingDefinition,
  type SettingGroup,
  type SettingState,
  type SettingValue,
} from "@/components/settings-inheritance";

import { policiesMessages as t } from "./policies.messages";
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
  severityLabel,
  type Field,
} from "./policy-model";
import type { SettingsMap } from "../../lib/types-policies";

type States = Record<string, SettingState>;

const onOff = (v: SettingValue): string => (v ? t.on : t.off);
const allowed = (v: SettingValue): string =>
  v ? t.ecosystemAllowed : t.ecosystemBlocked;
const INHERITED = t.inheritedReason;
const LOCKED = t.lockedReason;
const reasonFor = (s: SettingState) =>
  s.kind === "locked" ? LOCKED : INHERITED;

export function tenantGroups(
  states: States,
  org: SettingsMap,
  withSources: boolean,
): SettingGroup[] {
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
      help: floor ? `${help} ${t.floorNote(severityLabel(floor))}` : help,
      state,
      format: severityLabel,
      control: severityControl({ min: floor, reason: reasonFor(state) }),
    });
  };
  if (withSources) {
    for (const s of SOURCES) {
      const f = (field: Field) => settingId(s.id, field);
      groups.push({
        id: s.id,
        title: t.sourceGroup(s.name, s.scope),
        settings: [
          bool(f("enabled"), t.enabledLabel(s.name), t.enabledHelp),
          sev(
            f("quarantine"),
            t.quarantineLabel(s.name),
            t.quarantineHelp,
            s.quarantineKey,
          ),
          sev(f("block"), t.blockLabel(s.name), t.blockHelp, s.blockKey),
          bool(f("firstPull"), t.firstPullLabel(s.name), t.firstPullHelp),
          bool(f("failClosed"), t.failClosedLabel(s.name), t.failClosedHelp),
        ],
      });
    }
  }
  groups.push({
    id: "eco",
    title: t.groupEcosystems,
    settings: ECOSYSTEMS.map((e) =>
      bool(ecoId(e), t.ecosystemLabel(e), t.ecosystemHelp(e), allowed),
    ),
  });
  return groups;
}

export function organizationGroups(
  states: States,
  withSources: boolean,
): SettingGroup[] {
  const groups: SettingGroup[] = [];
  const floor = (id: string, label: string) =>
    defineSetting({
      id,
      label,
      help: t.floorHelp,
      state: states[id]!,
      format: severityLabel,
      control: floorControl(LOCKED),
    });
  if (withSources) {
    for (const s of SOURCES) {
      groups.push({
        id: s.id,
        title: t.sourceGroup(s.name, s.scope),
        settings: [
          floor(settingId(s.id, "quarantine"), t.floorQuarantineLabel(s.name)),
          floor(settingId(s.id, "block"), t.floorBlockLabel(s.name)),
        ],
      });
    }
  }
  groups.push({
    id: "eco",
    title: t.groupEcosystems,
    settings: ECOSYSTEMS.map((e) =>
      defineSetting({
        id: ecoId(e),
        label: t.ecosystemLabel(e),
        help: t.ecosystemOrgHelp(e),
        state: states[ecoId(e)]!,
        format: allowed,
        control: switchControl(LOCKED),
      }),
    ),
  });
  return groups;
}
