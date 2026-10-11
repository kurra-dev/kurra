import type { SettingDefinition } from "./settings-inheritance.types";

export const MAX_SETTING_GROUPS = 5 as const;
export const MAX_ROWS_PER_GROUP = 8 as const;

export function defineSetting(setting: SettingDefinition): SettingDefinition {
  return setting;
}
