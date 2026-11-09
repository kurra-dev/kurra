import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type SettingsInheritanceMessages = {
  stricterChip: string;
  sameChip: string;
  ignoredChip: string;
  lockedChip: string;
  resetAction: string;
  resetActionLabel: (setting: string) => string;
  resetTooltip: (formatted: string) => string;
  baselineHelp: (formatted: string) => string;
  ignoredHelp: (own: string, applied: string) => string;
  appliesTo: (total: number, overriding: number) => string;
  unsavedChanges: string;
  discardLabel: string;
  saveLabel: string;
  resetToast: (setting: string) => string;
  undoLabel: string;
  /** Why a setting the organization has locked can't be edited. */
  lockedReason: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSettingsInheritanceMessages(): SettingsInheritanceMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      stricterChip: t({
        id: "settings-inheritance.stricter-chip",
        message: "Stricter here",
        comment:
          "Chip on a tenant setting whose own value is stricter than the organization's minimum.",
      }),
      sameChip: t({
        id: "settings-inheritance.same-chip",
        message: "Same as organization",
        comment:
          "Chip on a tenant setting that stores its own value, equal to the organization's minimum.",
      }),
      ignoredChip: t({
        id: "settings-inheritance.ignored-chip",
        message: "Below organization minimum",
        comment:
          "Chip on a tenant setting whose own value is less strict than the organization's minimum, so the minimum applies instead.",
      }),
      lockedChip: t({
        id: "settings-inheritance.locked-chip",
        message: "Set by organization",
        comment:
          "Chip on a tenant setting the organization controls. The tenant can't change it.",
      }),
      resetAction: t({
        id: "settings-inheritance.use-minimum-action",
        message: "Use organization minimum",
        comment:
          "Button that removes a tenant's own value so the organization's minimum applies again. A verb phrase.",
      }),
      resetActionLabel: (setting) =>
        t({
          id: "settings-inheritance.use-minimum-action-label",
          message: `Use organization minimum for ${setting}`,
          comment:
            "Accessible name of the button that removes the tenant's own value. The placeholder is the setting name. Must start with the visible text.",
        }),
      resetTooltip: (formatted) =>
        t({
          id: "settings-inheritance.use-minimum-tooltip",
          message: `Removes this tenant's value, so the organization minimum applies: ${formatted}`,
          comment:
            "Tooltip on the button that removes a tenant's own value. The placeholder is the organization's value, for example 30 days.",
        }),
      baselineHelp: (formatted) =>
        t({
          id: "settings-inheritance.baseline-help",
          message: `Organization minimum: ${formatted}`,
          comment:
            "Line under a tenant setting. The organization's value is the least strict value a tenant may use. The placeholder is the value, for example Moderate or 30 days.",
        }),
      ignoredHelp: (own, applied) =>
        t({
          id: "settings-inheritance.ignored-help",
          message: `This tenant's ${own} is ignored; ${applied} applies.`,
          comment:
            "Warning under a tenant setting whose own value the organization's minimum overrules. The first placeholder is the tenant's value, the second the value that applies.",
        }),
      appliesTo: (total, overriding) =>
        t({
          id: "settings-inheritance.applies-to-own",
          message: `Applies to ${plural(total, {
            one: "# tenant",
            other: "# tenants",
          })}, ${plural(overriding, {
            one: "# sets its own value",
            other: "# set their own value",
          })}`,
          comment:
            "Line under an organization setting. The first number is how many tenants the setting applies to. The second is how many of them store a value of their own, which can only be stricter.",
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
          id: "settings-inheritance.use-minimum-toast",
          message: `${setting} now uses the organization minimum`,
          comment:
            "Notification after a tenant's own value is removed. The placeholder is the setting name, which starts the sentence.",
        }),
      undoLabel: t({
        id: "settings-inheritance.undo-label",
        message: "Undo",
        comment:
          "Button in the notification that puts the tenant's own value back. A verb.",
      }),
      lockedReason: t({
        id: "settings-inheritance.locked-reason",
        message: "Set by the organization. Tenants can't change it.",
        comment:
          "Why a setting the organization controls can't be edited in a tenant.",
      }),
    }),
    [t],
  );
}
