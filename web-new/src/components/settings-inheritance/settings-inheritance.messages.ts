import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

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
  /** Why a setting the organization has locked can't be edited. */
  lockedReason: string;
  /** Why an inherited setting is read-only until Override is chosen. */
  inheritedReason: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSettingsInheritanceMessages(): SettingsInheritanceMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      inheritedChip: t({
        id: "settings-inheritance.inherited-chip",
        message: "Inherited from organization",
        comment:
          "Chip on a tenant setting that has no value of its own and follows the organization's value.",
      }),
      overriddenChip: t({
        id: "settings-inheritance.overridden-chip",
        message: "Overridden",
        comment:
          "Chip on a tenant setting that has its own value stored instead of the organization's.",
      }),
      overriddenUnsavedChip: t({
        id: "settings-inheritance.overridden-unsaved-chip",
        message: "Overridden, unsaved",
        comment:
          "Chip on a tenant setting that has been overridden in the form but not saved yet.",
      }),
      lockedChip: t({
        id: "settings-inheritance.locked-chip",
        message: "Set by organization",
        comment:
          "Chip on a tenant setting the organization controls. The tenant can't change it.",
      }),
      overrideAction: t({
        id: "settings-inheritance.override-action",
        message: "Override",
        comment:
          "Button that lets a tenant set its own value for an inherited setting. A verb.",
      }),
      overrideActionLabel: (setting) =>
        t({
          id: "settings-inheritance.override-action-label",
          message: `Override ${setting}`,
          comment:
            "Accessible name of the Override button. The placeholder is the setting name. Must start with the visible text Override.",
        }),
      resetAction: t({
        id: "settings-inheritance.reset-action",
        message: "Reset to inherited value",
        comment:
          "Button that removes a tenant's own value so the setting follows the organization again.",
      }),
      resetActionLabel: (setting) =>
        t({
          id: "settings-inheritance.reset-action-label",
          message: `Reset ${setting} to inherited value`,
          comment:
            "Accessible name of the reset button. The placeholder is the setting name.",
        }),
      inheritedValueHelp: (formatted) =>
        t({
          id: "settings-inheritance.inherited-value-help",
          message: `Organization value: ${formatted}`,
          comment:
            "Line under a tenant setting that shows what the organization has set. The placeholder is the value, for example Moderate or 30 days.",
        }),
      appliesTo: (total, overriding) =>
        t({
          id: "settings-inheritance.applies-to",
          message: `Applies to ${plural(total, {
            one: "# tenant",
            other: "# tenants",
          })}, ${plural(overriding, {
            one: "# override",
            other: "# overrides",
          })}`,
          comment:
            "Line under an organization setting. The first number is how many tenants the setting applies to. The second is how many of them have set their own value instead. Override is a noun here.",
        }),
      compareLabel: t({
        id: "settings-inheritance.compare-label",
        message: "Compare with organization",
        comment:
          "Toggle button that shows a table of the organization's values next to the values in effect for the tenant. A verb.",
      }),
      columnSetting: t({
        id: "settings-inheritance.column-setting",
        message: "Setting",
        comment: "Table column header: the name of the setting. A noun.",
      }),
      columnOrganization: t({
        id: "settings-inheritance.column-organization",
        message: "Organization",
        comment:
          "Table column header: the value the organization has set for the setting.",
      }),
      columnTenant: t({
        id: "settings-inheritance.column-tenant",
        message: "Effective in tenant",
        comment:
          "Table column header: the value that applies in the tenant after the organization's settings are taken into account.",
      }),
      columnSource: t({
        id: "settings-inheritance.column-source",
        message: "Source",
        comment:
          "Table column header: whether the value is inherited from the organization or overridden by the tenant.",
      }),
      sourceOrganization: t({
        id: "settings-inheritance.source-organization",
        message: "Inherited",
        comment: "Table cell: the value comes from the organization.",
      }),
      sourceTenant: t({
        id: "settings-inheritance.source-tenant",
        message: "Overridden",
        comment: "Table cell: the tenant has its own value.",
      }),
      unsavedChanges: t({
        id: "settings-inheritance.unsaved-changes",
        message: "Unsaved changes",
        comment:
          "Status in the footer bar while the form has changes that are not saved.",
      }),
      discardLabel: t({
        id: "settings-inheritance.discard-label",
        message: "Discard changes",
        comment:
          "Button in the footer bar that throws away the unsaved changes. Discard is a verb.",
      }),
      saveLabel: t({
        id: "settings-inheritance.save-label",
        message: "Save changes",
        comment: "Button in the footer bar that saves the changed settings.",
      }),
      resetToast: (setting) =>
        t({
          id: "settings-inheritance.reset-toast",
          message: `${setting} reset to inherited value`,
          comment:
            "Notification after a setting is reset. The placeholder is the setting name, which starts the sentence.",
        }),
      undoLabel: t({
        id: "settings-inheritance.undo-label",
        message: "Undo",
        comment:
          "Button in the reset notification that puts the tenant's own value back. A verb.",
      }),
      lockedReason: t({
        id: "settings-inheritance.locked-reason",
        message: "Set by the organization. Tenants can't change it.",
        comment:
          "Why a setting the organization controls can't be edited in a tenant.",
      }),
      inheritedReason: t({
        id: "settings-inheritance.inherited-reason",
        message:
          "This value comes from the organization, and organization settings take precedence over tenant settings. Choose Override to set a value for this tenant.",
        comment:
          "Why an inherited setting is read-only. Override is the name of a button. The organization's settings win over a tenant's, so an override has to stay within what the organization allows.",
      }),
    }),
    [t],
  );
}
