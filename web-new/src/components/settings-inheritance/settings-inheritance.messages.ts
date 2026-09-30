// Default English copy (CC-36).
export type SettingsInheritanceMessages = {
  inheritedChip: string;
  overriddenChip: string;
  overriddenUnsavedChip: string;
  lockedChip: string;
  overrideAction: string;
  overrideActionLabel: (setting: string) => string;
  resetAction: string;
  resetActionLabel: (setting: string) => string;
  inheritedValueHelp: (formatted: string) => string;
  appliesTo: (total: number, overriding: number) => string;
  compareLabel: string;
  columnSetting: string;
  columnOrganization: string;
  columnTenant: string;
  columnSource: string;
  sourceOrganization: string;
  sourceTenant: string;
  unsavedChanges: string;
  discardLabel: string;
  saveLabel: string;
  resetToast: (setting: string) => string;
  undoLabel: string;
  lockedReason: string;
};

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

export const settingsInheritanceMessages: SettingsInheritanceMessages = {
  inheritedChip: "Inherited from Organization",
  overriddenChip: "Overridden",
  overriddenUnsavedChip: "Overridden (unsaved)",
  lockedChip: "Set by Organization",
  overrideAction: "Override",
  overrideActionLabel: (setting) => `Override ${setting}`,
  resetAction: "Reset to inherited",
  resetActionLabel: (setting) => `Reset ${setting} to inherited`,
  inheritedValueHelp: (formatted) => `Organization: ${formatted}`,
  appliesTo: (total, overriding) =>
    `Applies to ${plural(total, "tenant", "tenants")}, ${overriding} override`,
  compareLabel: "Compare with Organization",
  columnSetting: "Setting",
  columnOrganization: "Organization",
  columnTenant: "Tenant (effective)",
  columnSource: "Source",
  sourceOrganization: "Inherited",
  sourceTenant: "Overridden",
  unsavedChanges: "Unsaved changes",
  discardLabel: "Discard",
  saveLabel: "Save changes",
  resetToast: (setting) => `Reset ${setting} to inherited`,
  undoLabel: "Undo",
  lockedReason: "Set by Organization",
};
