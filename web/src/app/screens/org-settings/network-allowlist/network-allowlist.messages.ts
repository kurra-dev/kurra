import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import { DESCRIPTION_MAX, type PrefixProblem } from "./network-allowlist-model";

/** Copy of the Network allowlist section of Organization > Settings. */
export function useAllowlistMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      loading: t({
        id: "org-settings.allowlist.loading",
        message: "Loading the allowlist",
        comment: "Status text while the network allowlist loads.",
      }),
      loadFailed: t({
        id: "org-settings.allowlist.load-failed",
        message: "Couldn't load the allowlist.",
        comment:
          "Bold title of the error shown when the network allowlist fails to load. The reason follows it.",
      }),
      tableLabel: t({
        id: "org-settings.allowlist.table-label",
        message: "Network allowlist",
        comment:
          "Accessible name of the table of address ranges and hostnames the organization allows.",
      }),
      rowLabel: (prefix: string) =>
        t({
          id: "org-settings.allowlist.row-label",
          message: `Allowed: ${{ prefix }}`,
          comment:
            "Accessible name of a table row of the network allowlist. The placeholder is an address range or hostname.",
        }),
      count: (used: number, max: number) =>
        t({
          id: "org-settings.allowlist.count",
          message: `${{ used: format.number(used) }} of ${plural(max, { one: "# entry", other: "# entries" })}`,
          comment:
            "Chip above the table: entries the network allowlist holds out of the most it may hold. The first placeholder is the number in use, the second the limit with the noun.",
        }),
      countNote: t({
        id: "org-settings.allowlist.count-note",
        message: "The most entries the organization's allowlist can hold.",
        comment: "Tooltip on the entry count chip above the network allowlist.",
      }),
      colPrefix: t({
        id: "org-settings.allowlist.col-prefix",
        message: "Range or hostname",
        comment:
          "Column header of the address range (such as 10.20.0.0/16) or hostname an allowlist entry allows.",
      }),
      colDescription: t({
        id: "org-settings.allowlist.col-description",
        message: "Description",
        comment: "Column header of what an allowlist entry is for.",
      }),
      colAddedBy: t({
        id: "org-settings.allowlist.col-added-by",
        message: "Added by",
        comment: "Column header of the person who added an allowlist entry.",
      }),
      colAdded: t({
        id: "org-settings.allowlist.col-added",
        message: "Added",
        comment: "Column header of when an allowlist entry was added.",
      }),
      colActions: t({
        id: "org-settings.allowlist.col-actions",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      notRecorded: t({
        id: "org-settings.allowlist.not-recorded",
        message: "Not recorded",
        comment:
          "Read by screen readers in place of a name when nobody is recorded as having added an allowlist entry.",
      }),
      noDescription: t({
        id: "org-settings.allowlist.no-description",
        message: "No description",
        comment:
          "Read by screen readers in place of a description when an allowlist entry has none.",
      }),
      addAction: t({
        id: "org-settings.allowlist.add-action",
        message: "Add entry",
        comment:
          "Button that opens the dialog for adding a range or hostname to the network allowlist.",
      }),
      removeAction: t({
        id: "org-settings.allowlist.remove-action",
        message: "Remove",
        comment: "Row menu item that removes an entry from the allowlist.",
      }),
      needsWrite: t({
        id: "org-settings.allowlist.needs-write",
        message:
          "Only an organization owner can change the allowlist. Your organization role is read-only.",
        comment:
          "Reason an action is not available to someone who can read the network allowlist but not change it.",
      }),
      full: (max: number) =>
        t({
          id: "org-settings.allowlist.full",
          message: `The allowlist is full at ${{ max }} entries. Remove one to add another.`,
          comment:
            "Reason the Add entry button is not available. The placeholder is the most entries the allowlist may hold.",
        }),
      emptyTitle: t({
        id: "org-settings.allowlist.empty-title",
        message: "No private addresses are allowed",
        comment: "Title shown when the network allowlist has no entries.",
      }),
      emptyDescription: t({
        id: "org-settings.allowlist.empty-description",
        message:
          "Kurra refuses to fetch from private, loopback and link-local addresses, so a mirror can't be pointed at a machine inside your network. Add the range or hostname of an internal registry here to allow it. Allow only what you need: a broad range lets every tenant of the organization reach everything inside it, which is the risk this protection exists to prevent.",
        comment:
          "Explains what the network allowlist is for and warns about broad ranges, when it has no entries. A tenant is a team or business unit inside the organization.",
      }),
      emptyReadOnly: t({
        id: "org-settings.allowlist.empty-read-only",
        message:
          "Kurra refuses to fetch from private, loopback and link-local addresses, so a mirror can't be pointed at a machine inside your network. An organization owner can allow the range or hostname of an internal registry here.",
        comment:
          "Explains what the network allowlist is for to someone who can't change it, when it has no entries.",
      }),
      listNote: t({
        id: "org-settings.allowlist.list-note",
        message:
          "These private addresses and hostnames are allowed for every tenant of the organization. Keep each as narrow as you can.",
        comment:
          "Note above the network allowlist table. A tenant is a team or business unit inside the organization.",
      }),

      // The add dialog.
      scope: (organization: string) =>
        t({
          id: "org-settings.allowlist.scope",
          message: `Organization ${{ organization }}`,
          comment:
            "Chip naming the organization an allowlist entry applies to. The placeholder is the organization name.",
        }),
      addTitle: t({
        id: "org-settings.allowlist.add-title",
        message: "Add to the allowlist",
        comment: "Title of the dialog that adds a network allowlist entry.",
      }),
      addDescription: t({
        id: "org-settings.allowlist.add-description",
        message:
          "Allow mirrors and fetches to reach a private address range or an internal hostname.",
        comment: "Sentence under the title of the add entry dialog.",
      }),
      addWarning: t({
        id: "org-settings.allowlist.add-warning",
        message:
          "Every tenant of the organization will be able to reach what you allow here. Use the narrowest range that works: one address (10.20.5.1) is better than a whole network.",
        comment:
          "Warning in the add entry dialog about the security risk of a broad range. A tenant is a team or business unit inside the organization. The example is an IP address and stays as written.",
      }),
      prefixLabel: t({
        id: "org-settings.allowlist.prefix-label",
        message: "Range or hostname",
        comment:
          "Label of the field for the address range or hostname to allow.",
      }),
      prefixHelp: t({
        id: "org-settings.allowlist.prefix-help",
        message:
          "A range such as 10.20.0.0/16, a single address, or a hostname such as registry.corp.example. *.corp.example allows that domain and everything under it.",
        comment:
          "Help under the range or hostname field. The examples are network values and stay as written.",
      }),
      descriptionLabel: t({
        id: "org-settings.allowlist.description-label",
        message: "Description (optional)",
        comment: "Label of the optional field that says what an entry is for.",
      }),
      descriptionHelp: t({
        id: "org-settings.allowlist.description-help",
        message: `What it is, so the next person knows why it is allowed. Up to ${{ max: DESCRIPTION_MAX }} characters.`,
        comment:
          "Help under the description field. The placeholder is the most characters allowed.",
      }),
      addSubmit: t({
        id: "org-settings.allowlist.add-submit",
        message: "Add to allowlist",
        comment: "Button that adds the entry.",
      }),
      added: (prefix: string) =>
        t({
          id: "org-settings.allowlist.added",
          message: `Added ${{ prefix }} to the allowlist`,
          comment:
            "Confirmation after an allowlist entry is added. The placeholder is the address range or hostname.",
        }),
      addFailed: t({
        id: "org-settings.allowlist.add-failed",
        message: "Couldn't add the entry.",
        comment:
          "First sentence of the error in the add entry dialog. The reason follows it.",
      }),
      addFull: t({
        id: "org-settings.allowlist.add-full",
        message: "The allowlist is full. Remove an entry first.",
        comment:
          "Reason shown when the server refuses an entry because the allowlist is at its limit.",
      }),
      problem: (problem: PrefixProblem) =>
        ({
          required: t({
            id: "org-settings.allowlist.problem-required",
            message: "Enter a range or a hostname.",
            comment:
              "Error under the range or hostname field when it is empty.",
          }),
          invalid: t({
            id: "org-settings.allowlist.problem-invalid",
            message:
              "Enter a range such as 10.20.0.0/16, an address, or a hostname such as registry.corp.example.",
            comment:
              "Error under the range or hostname field when the text is neither. The examples are network values and stay as written.",
          }),
          "too-broad": t({
            id: "org-settings.allowlist.problem-too-broad",
            message:
              "This range includes public addresses. Only private and link-local ranges can be allowed.",
            comment:
              "Error under the range or hostname field when the range is too broad.",
          }),
          metadata: t({
            id: "org-settings.allowlist.problem-metadata",
            message:
              "This range includes a cloud metadata address, which can never be allowed.",
            comment:
              "Error under the range or hostname field when the range covers the address cloud providers use for instance credentials.",
          }),
          reserved: t({
            id: "org-settings.allowlist.problem-reserved",
            message: "This address or name can't be allowed.",
            comment:
              "Error under the range or hostname field for the local host (localhost, a loopback address) or a name such as host.docker.internal that can never be allowed.",
          }),
        })[problem],
      duplicate: t({
        id: "org-settings.allowlist.duplicate",
        message: "This is already on the allowlist.",
        comment:
          "Error under the range or hostname field when the entry exists.",
      }),
      descriptionTooLong: t({
        id: "org-settings.allowlist.description-too-long",
        message: `Use at most ${{ max: DESCRIPTION_MAX }} characters.`,
        comment:
          "Error under the description field. The placeholder is the most characters allowed.",
      }),
      storedAs: (prefix: string) =>
        t({
          id: "org-settings.allowlist.stored-as",
          message: `Saved as ${{ prefix }}`,
          comment:
            "Shown under the range field when Kurra writes the range differently from what was typed. The placeholder is the saved form.",
        }),

      // The remove confirmation.
      removeTitle: (prefix: string) =>
        t({
          id: "org-settings.allowlist.remove-title",
          message: `Remove ${{ prefix }} from the allowlist?`,
          comment:
            "Title of the confirmation for removing an allowlist entry. The placeholder is the address range or hostname.",
        }),
      removeConsequenceMirrors: t({
        id: "org-settings.allowlist.remove-consequence-mirrors",
        message:
          "A mirror whose upstream is in this range stops fetching until you allow it again.",
        comment:
          "Consequence listed in the confirmation for removing an allowlist entry.",
      }),
      removeConsequenceNew: t({
        id: "org-settings.allowlist.remove-consequence-new",
        message:
          "New mirrors can't be pointed at it, in any tenant of the organization.",
        comment:
          "Consequence listed in the confirmation for removing an allowlist entry. A tenant is a team or business unit inside the organization.",
      }),
      recordedInAudit: t({
        id: "org-settings.allowlist.recorded-in-audit",
        message: "Recorded in the audit log.",
        comment: "Last line of a confirmation: the action is audited.",
      }),
      removeConfirm: t({
        id: "org-settings.allowlist.remove-confirm",
        message: "Remove entry",
        comment: "Button that confirms removing an allowlist entry.",
      }),
      removed: (prefix: string) =>
        t({
          id: "org-settings.allowlist.removed",
          message: `Removed ${{ prefix }} from the allowlist`,
          comment:
            "Confirmation after an allowlist entry is removed. The placeholder is the address range or hostname.",
        }),
      removeFailed: (prefix: string) =>
        t({
          id: "org-settings.allowlist.remove-failed",
          message: `Couldn't remove ${{ prefix }}.`,
          comment:
            "First sentence of the error in the remove confirmation. The reason follows it. The placeholder is the address range or hostname.",
        }),
      removeGone: t({
        id: "org-settings.allowlist.remove-gone",
        message: "It was already removed.",
        comment: "Reason shown when removing finds the entry already gone.",
      }),
    }),
    [t, format],
  );
}

export type AllowlistMessages = ReturnType<typeof useAllowlistMessages>;
