import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

// Copy of the shared Edit dialog, for mirrors and hosted registries.
export function useEditMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      title: (name: string) =>
        t({
          id: "registry-common.edit.title",
          message: `Edit ${name}`,
          comment:
            "Heading of the edit dialog for a registry. The placeholder is the registry name.",
        }),
      description: t({
        id: "registry-common.edit.description",
        message:
          "You can't change the slug, ecosystem or address, because clients and lockfiles record the address.",
        comment:
          "Description of the edit dialog for a registry. A slug is the short name in a registry's address. A lockfile records the exact packages a project installed.",
      }),
      submit: t({
        id: "registry-common.edit.submit",
        message: "Save changes",
        comment: "Button that saves the edit dialog of a registry.",
      }),
      saved: (name: string) =>
        t({
          id: "registry-common.edit.saved",
          message: `Saved ${name}`,
          comment:
            "Notification after a registry is saved. The placeholder is the registry name.",
        }),
      failed: (reason: string) =>
        t({
          id: "registry-common.edit.failed",
          message: `Couldn't save the changes. ${reason}`,
          comment:
            "Error in the edit dialog. The placeholder is a sentence that says why and what to do.",
        }),
      nothing: t({
        id: "registry-common.edit.nothing",
        message: "There are no changes to save.",
        comment:
          "Shown when someone saves the edit dialog without changing anything.",
      }),
      widenTitle: t({
        id: "registry-common.edit.widen-title",
        message: "Accept more publishers?",
        comment:
          "Title of the confirmation shown before a registry's allowed publishers are widened or cleared.",
      }),
      widenEffect: t({
        id: "registry-common.edit.widen-effect",
        message:
          "This registry will accept provenance from publishers it rejects now, or from any publisher if you clear the list. Publishes already made aren't checked again. The change is recorded in the audit log.",
        comment:
          "Body of the confirmation shown before a registry's allowed publishers are widened or cleared. Provenance is the record of how a package was built.",
      }),
      widenConfirm: t({
        id: "registry-common.edit.widen-confirm",
        message: "Save allowed publishers",
        comment:
          "Confirm button of the confirmation shown before a registry's allowed publishers are widened or cleared.",
      }),
      notSaved: t({
        id: "registry-common.edit.not-saved",
        message: "Not saved. Your changes are still here.",
        comment:
          "Shown in the edit dialog after someone cancels the confirmation instead of saving.",
      }),
      scope: (tenant: string) =>
        t({
          id: "registry-common.edit.scope",
          message: `Tenant ${tenant}`,
          comment:
            "Chip in the dialog header that names the tenant. The placeholder is the tenant name.",
        }),
      hostnameLabel: t({
        id: "registry-common.edit.hostname-label",
        message: "Hostname",
        comment:
          "Label of the read-only field that shows the full hostname a registry is reached on, such as team-a.registry.example.com.",
      }),
      hostnameHelp: t({
        id: "registry-common.edit.hostname-help",
        message:
          "This is the address clients use. It can't change, because clients and lockfiles record it.",
        comment:
          "Helper text of the read-only hostname field in the edit form. A lockfile records the exact packages a project installed.",
      }),
      nameLabel: t({
        id: "registry-common.edit.name-label",
        message: "Name",
        comment: "Label of the field for a registry's display name.",
      }),
      nameRequired: t({
        id: "registry-common.edit.name-required",
        message: "Enter a name.",
        comment: "Validation error when the name field is empty.",
      }),
      nameTooLong: (max: number) =>
        t({
          id: "registry-common.edit.name-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment: "Validation error when the name is too long.",
        }),
      upstreamUrlLabel: t({
        id: "registry-common.edit.upstream-url-label",
        message: "Upstream URL",
        comment:
          "Label of the field for the address of the external registry a mirror fetches from.",
      }),
      upstreamUrlHelp: t({
        id: "registry-common.edit.upstream-url-help",
        message:
          "Where this mirror fetches from. Changing it changes what clients get for packages that aren't cached yet.",
        comment: "Helper text of the upstream URL field in the edit dialog.",
      }),
      credentialLabel: t({
        id: "registry-common.edit.credential-label",
        message: "Upstream credential",
        comment:
          "Label of the field that picks the stored secret a mirror uses to authenticate to its upstream.",
      }),
      credentialNone: t({
        id: "registry-common.edit.credential-none",
        message: "None (anonymous)",
        comment:
          "Option that means the mirror fetches from its upstream without authenticating.",
      }),
      credentialHelp: t({
        id: "registry-common.edit.credential-help",
        message: "How kurra authenticates to the upstream.",
        comment:
          "Helper text of the upstream credential field in the edit dialog.",
      }),
      retentionLabel: t({
        id: "registry-common.edit.retention-label",
        message: "Retention",
        comment:
          "Label of the field for how many days a removed registry is kept before it is purged.",
      }),
      retentionUnit: t({
        id: "registry-common.edit.retention-unit",
        message: "days",
        comment: "Unit shown inside the retention field. Lowercase, plural.",
      }),
      retentionHelp: t({
        id: "registry-common.edit.retention-help",
        message: `Days a removed registry stays restorable, from ${{ min: format.number(1) }} to ${{ max: format.number(3650) }}. After that, kurra purges its content.`,
        comment: "Helper text of the retention field in the edit dialog.",
      }),
      strictLabel: t({
        id: "registry-common.edit.strict-label",
        message: "Strict mode",
        comment: "Label of the switch for a hosted registry's strict mode.",
      }),
      strictHelp: t({
        id: "registry-common.edit.strict-help",
        message:
          "On, the registry accepts only packages whose names are reserved in it. Off, it accepts any name except one that a mirror in this tenant already serves.",
        comment: "Helper text of the strict mode switch.",
      }),
      strictLocked: t({
        id: "registry-common.edit.strict-locked",
        message: "Changing strict mode requires the Enterprise plan.",
        comment:
          "Shown next to the strict mode switch when the organization's plan has no hosted registries.",
      }),
      intInvalid: (min: number, max: number) =>
        t({
          id: "registry-common.edit.int-invalid",
          message: `Enter a whole number from ${{ min: format.number(min) }} to ${{ max: format.number(max) }}.`,
          comment: "Validation error for a whole-number setting with a range.",
        }),
    }),
    [t, format],
  );
}

export type EditMessages = ReturnType<typeof useEditMessages>;
