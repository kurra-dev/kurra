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

      // The client commands in a registry's details panel.
      connectTitle: t({
        id: "registry-common.connect-title",
        message: "Connect a client",
        comment:
          "Heading of the section in a registry's details panel with the client commands that set up a package client to use the registry.",
      }),
      connectLabel: t({
        id: "registry-common.connect-label",
        message: "Client configuration",
        comment: "Accessible name of the tabs that hold the client commands.",
      }),

      editSectionsNote: t({
        id: "registry-common.edit-sections-note",
        message:
          "The sections below save as soon as you change them. They don't need Save changes.",
        comment:
          "Note on a registry's Edit page, above the sections that sit under its form. Save changes is the name of the form's button.",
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
            one: "You can restore it for # day. After that, Kurra purges its stored content permanently.",
            other:
              "You can restore it for # days. After that, Kurra purges its stored content permanently.",
          }),
          comment:
            "Consequence line in the remove dialog. The number is the registry's retention period in days.",
        }),
      removeConsequenceSlug: (slug: string) =>
        t({
          id: "registry-common.remove-consequence-slug",
          message: `The slug ${slug} stays taken. Kurra never reuses a slug, even after a purge.`,
          comment:
            "Consequence line in the remove dialog. A slug is the short name in a registry's address.",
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
          message: `Couldn't remove ${name}. ${reason}`,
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
            "Second sentence of the notification after a registry is removed. The number is the registry's retention period in days.",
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
          message: `Couldn't restore ${name}. ${reason}`,
          comment:
            "Notification when a restore fails. The first placeholder is the registry name, the second a sentence that says why.",
        }),
      restoreExpired: t({
        id: "registry-common.restore-expired",
        message: "Retention has ended, so this registry can't be restored.",
        comment:
          "Reason a restore fails when the retention period of a removed registry is over.",
      }),

      // Purge (permanent).
      purgeTitle: (name: string) =>
        t({
          id: "registry-common.purge-title",
          message: `Purge ${name}?`,
          comment:
            "Heading of the dialog that permanently deletes a registry's stored content. The placeholder is the registry name.",
        }),
      purgeConsequenceSlug: (slug: string) =>
        t({
          id: "registry-common.purge-consequence-slug",
          message: `The registry stays listed as purged, and the slug ${slug} stays taken.`,
          comment:
            "Consequence line in the purge dialog. A slug is the short name in a registry's address.",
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
          "Button that confirms permanently deleting a registry's stored content. Verb and object.",
      }),
      purgeFailed: (name: string, reason: string) =>
        t({
          id: "registry-common.purge-failed",
          message: `Couldn't purge ${name}. ${reason}`,
          comment:
            "Error in the purge dialog. The first placeholder is the registry name, the second a sentence that says why.",
        }),
      purged: (name: string) =>
        t({
          id: "registry-common.purged",
          message: `Purged ${name}`,
          comment: "Notification after a registry's content is purged.",
        }),
      purgeNotSupported: t({
        id: "registry-common.purge-not-supported",
        message:
          "The storage behind this deployment can't delete a registry's content, so nothing was purged.",
        comment:
          "Reason a purge fails when the storage backend has no delete support.",
      }),

      // Purge a mirror's cache (the mirror stays).
      purgeCacheTitle: (name: string) =>
        t({
          id: "registry-common.purge-cache-title",
          message: `Purge the cache of ${name}?`,
          comment:
            "Heading of the dialog that deletes the packages a mirror has cached. The placeholder is the mirror name.",
        }),
      purgeCacheConsequenceRefill: t({
        id: "registry-common.purge-cache-consequence-refill",
        message:
          "The mirror stays active and fetches each package from its upstream again the next time a client asks for it.",
        comment:
          "Consequence line in the purge cache dialog. The upstream is the external registry the mirror fetches from.",
      }),
      purgeCacheConsequenceUpstream: t({
        id: "registry-common.purge-cache-consequence-upstream",
        message:
          "Until the cache refills, clients depend on the upstream being reachable.",
        comment:
          "Consequence line in the purge cache dialog. The upstream is the external registry the mirror fetches from.",
      }),
      purgeCacheClientImpact: (url: string) =>
        t({
          id: "registry-common.purge-cache-client-impact",
          message: `${url} keeps serving, but pulls are slower while it refills.`,
          comment:
            "Consequence line in the purge cache dialog. The placeholder is the address clients use.",
        }),
      purgeCacheConfirm: t({
        id: "registry-common.purge-cache-confirm",
        message: "Purge cache",
        comment:
          "Button that confirms deleting a mirror's cached packages. Verb and object.",
      }),
      purgeCacheFailed: (name: string, reason: string) =>
        t({
          id: "registry-common.purge-cache-failed",
          message: `Couldn't purge the cache of ${name}. ${reason}`,
          comment:
            "Error in the purge cache dialog. The first placeholder is the mirror name, the second a sentence that says why.",
        }),
      purgedCache: (name: string, count: number) =>
        t({
          id: "registry-common.purged-cache",
          message: `Purged the cache of ${name}. ${plural(count, {
            one: "# object deleted.",
            other: "# objects deleted.",
          })}`,
          comment:
            "Notification after a mirror's cache is purged. The first placeholder is the mirror name, the second a sentence that counts the stored objects that were deleted.",
        }),
      purgeCacheNotSupported: t({
        id: "registry-common.purge-cache-not-supported",
        message:
          "The storage behind this deployment can't delete a mirror's cache, so nothing was purged.",
        comment:
          "Reason a cache purge fails when the storage backend has no delete support.",
      }),

      // The form page (six or more controls) and its browser tab.
      formDocumentTitle: (page: string) =>
        t({
          id: "registry-common.form-document-title",
          message: `${{ page }} | Kurra`,
          comment:
            "Browser tab title of a page with a registry form. The first placeholder is the page heading. Kurra is the product name and stays untranslated.",
        }),

      // The tenant has no object storage.
      storageBannerTitle: t({
        id: "registry-common.storage-banner-title",
        message: "No object storage is configured",
        comment:
          "Title of a warning on the Mirrors and Hosted pages. Object storage is the tenant's S3-compatible bucket where Kurra keeps packages.",
      }),
      storageBannerBody: t({
        id: "registry-common.storage-banner-body",
        message:
          "Nothing can be fetched or published until this tenant has object storage.",
        comment:
          "Body of the no object storage warning. Fetched means a mirror downloaded from its upstream. Published means someone pushed a package to a hosted registry.",
      }),
      storageBannerAction: t({
        id: "registry-common.storage-banner-action",
        message: "Set up object storage",
        comment:
          "Link in the no object storage warning that opens the page where storage is configured. Verb and object.",
      }),
      storageBannerNoWrite: t({
        id: "registry-common.storage-banner-no-write",
        message:
          "Ask a tenant admin to set it up. Changing object storage requires the bucket:write permission.",
        comment:
          "Second sentence of the no object storage warning for someone who can't change it. The permission key is shown as written.",
      }),

      // Delivery mode, in a drawer.
      factDelivery: t({
        id: "registry-common.fact-delivery",
        message: "Delivery",
        comment:
          "Label in the details panel for how the registry delivers downloads: through Kurra or by redirect to storage.",
      }),
      deliveryValue: (mode: string, source: string) =>
        mode === "redirect"
          ? t({
              id: "registry-common.delivery-redirect",
              message: `Redirect to storage (${{ source }})`,
              comment:
                "Value of the delivery fact in the details panel. The placeholder says where the mode comes from, such as Set on this registry.",
            })
          : t({
              id: "registry-common.delivery-proxy",
              message: `Proxy through Kurra (${{ source }})`,
              comment:
                "Value of the delivery fact in the details panel. The placeholder says where the mode comes from, such as Set on this registry.",
            }),
      deliverySource: (source: string) =>
        source === "registry"
          ? t({
              id: "registry-common.delivery-source-registry",
              message: "set on this registry",
              comment:
                "Where a registry's delivery mode comes from: the registry's own setting. Lowercase, inside parentheses.",
            })
          : source === "tenant"
            ? t({
                id: "registry-common.delivery-source-tenant",
                message: "inherited from the tenant",
                comment:
                  "Where a registry's delivery mode comes from: the tenant's setting. Lowercase, inside parentheses.",
              })
            : t({
                id: "registry-common.delivery-source-default",
                message: "default",
                comment:
                  "Where a registry's delivery mode comes from: nothing is set, so the default applies. Lowercase, inside parentheses.",
              }),
      deliveryEffective: (mode: string) =>
        mode === "redirect"
          ? t({
              id: "registry-common.delivery-effective-redirect",
              message: "Downloads redirect to storage now.",
              comment:
                "Detail under the delivery fact: what actually happens to downloads.",
            })
          : t({
              id: "registry-common.delivery-effective-proxy",
              message: "Downloads stream through Kurra now.",
              comment:
                "Detail under the delivery fact: what actually happens to downloads.",
            }),
    }),
    [t],
  );
}

export type RegistryCommonMessages = ReturnType<
  typeof useRegistryCommonMessages
>;
