// Default English copy (CC-36).
export type SettingsRowMessages = {
  inheritedChipLabel: string;
  overriddenChipLabel: string;
  overrideLabel: string;
  overrideName: (setting: string) => string;
  resetLabel: string;
  resetTooltip: (value: string) => string;
  resetAnnouncement: (value: string) => string;
  inheritedReason: string;
  unsavedLabel: string;
  lockedLabel: (feature: string) => string;
};

export const settingsRowMessages: SettingsRowMessages = {
  inheritedChipLabel: "Inherited from Organization",
  overriddenChipLabel: "Overridden",
  overrideLabel: "Override",
  overrideName: (setting) => `Override ${setting}`,
  resetLabel: "Reset to inherited",
  resetTooltip: (value) => `Resets to Organization value: ${value}`,
  resetAnnouncement: (value) => `Reset to inherited: ${value}`,
  inheritedReason: "Inherited from Organization. Choose Override to edit.",
  unsavedLabel: "Unsaved change",
  lockedLabel: (feature) => `Requires the ${feature} feature`,
};
