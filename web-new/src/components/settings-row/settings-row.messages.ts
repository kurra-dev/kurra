import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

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

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSettingsRowMessages(): SettingsRowMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      inheritedChipLabel: t({
        id: "settings-row.inherited-chip-label",
        message: "Inherited from organization",
        comment:
          "Chip on a tenant setting whose value comes from the organization the tenant belongs to.",
      }),
      overriddenChipLabel: t({
        id: "settings-row.overridden-chip-label",
        message: "Overridden",
        comment:
          "Chip on a tenant setting that has its own value instead of the organization's.",
      }),
      overrideLabel: t({
        id: "settings-row.override-label",
        message: "Override",
        comment:
          "Button that gives a tenant setting its own value instead of the organization's. A verb.",
      }),
      overrideName: (setting) =>
        t({
          id: "settings-row.override-name",
          message: `Override ${setting}`,
          comment:
            "Accessible name of the Override button. The placeholder is the setting name. Must start with the visible text Override.",
        }),
      resetLabel: t({
        id: "settings-row.reset-label",
        message: "Reset to inherited value",
        comment:
          "Button that removes a tenant's own value so the setting follows the organization again.",
      }),
      resetTooltip: (value) =>
        t({
          id: "settings-row.reset-tooltip",
          message: `Resets to the organization’s value: ${value}`,
          comment:
            "Tooltip on the reset button. The placeholder is the organization's current value, for example 30 days.",
        }),
      resetAnnouncement: (value) =>
        t({
          id: "settings-row.reset-announcement",
          message: `Reset to inherited value: ${value}`,
          comment:
            "Announced to screen readers after a setting is reset. The placeholder is the value the setting now has.",
        }),
      inheritedReason: t({
        id: "settings-row.inherited-reason",
        message:
          "This value is inherited from the organization. Choose Override to set a value for this tenant.",
        comment:
          "Why an inherited setting can't be edited, and how to change that. Override is the name of a button.",
      }),
      unsavedLabel: t({
        id: "settings-row.unsaved-label",
        message: "Unsaved change",
        comment: "Status on a setting that was edited and not yet saved.",
      }),
      lockedLabel: (feature) =>
        t({
          id: "settings-row.locked-label",
          message: `Requires ${feature}`,
          comment:
            "Shown on a setting the current plan doesn't include. The placeholder is the name of the plan that unlocks it, for example Enterprise.",
        }),
    }),
    [t],
  );
}
