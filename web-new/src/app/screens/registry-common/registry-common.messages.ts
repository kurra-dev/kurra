import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

// Copy shared by Registry > Mirrors and Registry > Hosted. `noun` is "mirror" or "hosted registry".
export type Noun = "mirror" | "hosted registry";

export function useRegistryCommonMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      /** Fallback reason when an error carries nothing readable. */
      reasonFallback: t({
        id: "registry-common.reason-fallback",
        message: "Something went wrong. Try again.",
        comment:
          "Closing sentence of a failure message when the cause is unknown.",
      }),
      scope: (tenant: string) =>
        t({
          id: "registry-common.scope",
          message: `Tenant ${tenant}`,
          comment:
            "Chip in a dialog header that names the tenant the registry belongs to. The placeholder is the tenant name.",
        }),

      // Remove (kept until retention ends, can be restored).
      removeTitle: (name: string) =>
        t({
          id: "registry-common.remove-title",
          message: `Remove ${name}?`,
          comment:
            "Heading of the dialog that removes a registry. The placeholder is the registry name.",
        }),
      removeConsequenceRestore: (days: number) =>
        t({
          id: "registry-common.remove-consequence-restore",
          message: plural(days, {
            one: "You can restore it for # day. After that, kurra purges its stored content permanently.",
            other:
              "You can restore it for # days. After that, kurra purges its stored content permanently.",
          }),
          comment:
            "Consequence line in the remove dialog. The number is the registry’s retention period in days.",
        }),
      removeConsequenceSlug: (slug: string) =>
        t({
          id: "registry-common.remove-consequence-slug",
          message: `The slug ${slug} stays taken. kurra never reuses a slug, even after a purge.`,
          comment:
            "Consequence line in the remove dialog. A slug is the short name in a registry’s address.",
        }),
      removeClientImpact: (url: string) =>
        t({
          id: "registry-common.remove-client-impact",
          message: `Requests to ${url} fail until you restore it.`,
          comment:
            "Consequence line in the remove dialog. The placeholder is the address clients use.",
        }),
      removeConfirm: (noun: Noun) =>
        noun === "mirror"
          ? t({
              id: "registry-common.remove-confirm-mirror",
              message: "Remove mirror",
              comment:
                "Button that confirms removing a mirror. Verb and object.",
            })
          : t({
              id: "registry-common.remove-confirm-hosted",
              message: "Remove hosted registry",
              comment:
                "Button that confirms removing a hosted registry. Verb and object.",
            }),
      removeFailed: (name: string, reason: string) =>
        t({
          id: "registry-common.remove-failed",
          message: `Couldn’t remove ${name}. ${reason}`,
          comment:
            "Error in the remove dialog. The first placeholder is the registry name, the second a sentence that says why and what to do.",
        }),
      removed: (name: string, days: number) =>
        `${t({
          id: "registry-common.removed",
          message: `Removed ${name}.`,
          comment:
            "First sentence of the notification after a registry is removed. The placeholder is the registry name. A second sentence about restoring follows it.",
        })} ${t({
          id: "registry-common.removed-restore-window",
          message: plural(days, {
            one: "You can restore it for # day.",
            other: "You can restore it for # days.",
          }),
          comment:
            "Second sentence of the notification after a registry is removed. The number is the registry’s retention period in days.",
        })}`,

      // Restore.
      restored: (name: string) =>
        t({
          id: "registry-common.restored",
          message: `Restored ${name}`,
          comment: "Notification after a removed registry is restored.",
        }),
      restoreFailed: (name: string, reason: string) =>
        t({
          id: "registry-common.restore-failed",
          message: `Couldn’t restore ${name}. ${reason}`,
          comment:
            "Notification when a restore fails. The first placeholder is the registry name, the second a sentence that says why.",
        }),
      restoreExpired: t({
        id: "registry-common.restore-expired",
        message: "Retention has ended, so this registry can’t be restored.",
        comment:
          "Reason a restore fails when the retention period of a removed registry is over.",
      }),

      // Purge (permanent).
      purgeTitle: (name: string) =>
        t({
          id: "registry-common.purge-title",
          message: `Purge ${name}?`,
          comment:
            "Heading of the dialog that permanently deletes a registry’s stored content. The placeholder is the registry name.",
        }),
      purgeConsequenceSlug: (slug: string) =>
        t({
          id: "registry-common.purge-consequence-slug",
          message: `The registry stays listed as purged, and the slug ${slug} stays taken.`,
          comment:
            "Consequence line in the purge dialog. A slug is the short name in a registry’s address.",
        }),
      purgeConsequenceHosted: t({
        id: "registry-common.purge-consequence-hosted",
        message:
          "Every package published to it is deleted. Its names stay on the previously published names, so mirrors keep refusing them until you release them.",
        comment:
          "Consequence line in the purge dialog for a hosted registry. Previously published names guard against dependency confusion.",
      }),
      purgeConsequenceMirror: t({
        id: "registry-common.purge-consequence-mirror",
        message: "Every package cached from the upstream is deleted.",
        comment:
          "Consequence line in the purge dialog for a mirror. The upstream is the external registry the mirror fetches from.",
      }),
      purgeClientImpact: (url: string) =>
        t({
          id: "registry-common.purge-client-impact",
          message: `${url} no longer serves anything.`,
          comment:
            "Consequence line in the purge dialog. The placeholder is the address clients use.",
        }),
      purgeConfirm: t({
        id: "registry-common.purge-confirm",
        message: "Purge content",
        comment:
          "Button that confirms permanently deleting a registry’s stored content. Verb and object.",
      }),
      purgeFailed: (name: string, reason: string) =>
        t({
          id: "registry-common.purge-failed",
          message: `Couldn’t purge ${name}. ${reason}`,
          comment:
            "Error in the purge dialog. The first placeholder is the registry name, the second a sentence that says why.",
        }),
      purged: (name: string) =>
        t({
          id: "registry-common.purged",
          message: `Purged ${name}`,
          comment: "Notification after a registry’s content is purged.",
        }),
      purgeNotSupported: t({
        id: "registry-common.purge-not-supported",
        message:
          "The storage behind this deployment can’t delete a registry’s content, so nothing was purged.",
        comment:
          "Reason a purge fails when the storage backend has no delete support.",
      }),
    }),
    [t],
  );
}

export type RegistryCommonMessages = ReturnType<
  typeof useRegistryCommonMessages
>;
