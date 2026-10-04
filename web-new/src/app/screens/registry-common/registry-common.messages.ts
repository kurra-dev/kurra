import { formatNumber } from "@/lib/i18n";

// Copy shared by Registry > Mirrors and Registry > Hosted. `noun` is "mirror" or "hosted registry". No literal text lives in
// the components.
export type Noun = "mirror" | "hosted registry";

const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const registryCommonMessages = {
  reasonFallback: "Try again.",
  scope: (tenant: string) => `Tenant ${tenant}`,
  needsAdmin: "Requires registries:admin",
  needsHardDelete: "Requires registries:hard_delete",
  needsRead: "Requires upstreams:read",
  retentionDays: (n: number) => plural(n, "day", "days"),

  // Lifecycle state.
  stateActive: "Active",
  stateRemoved: "Removed",
  statePurged: "Purged",
  removedUntil: "Restorable until",
  retentionEnded: "Retention ended: awaiting purge",
  purgePending: "Purged: content delete unfinished",
  statusAttention: (state: string, warning: string) => `${state}. ${warning}`,
  statusRemovedDetail: (days: number) =>
    `Removed. ${plural(days, "day", "days")} left to restore.`,
  statusExpiredDetail:
    "Removed. The retention period has ended and the content is due to be purged.",
  statusPurgedDetail: "Purged. The content is gone and cannot be restored.",

  // Remove (soft delete).
  removeAction: (noun: Noun) => `Remove ${noun}`,
  removeTitle: (name: string) => `Remove ${name}?`,
  removeEffectBefore: (noun: Noun) => `This removes the ${noun} `,
  removeEffectAfter: ". It stops serving at once.",
  removeConsequenceRestore: (days: number) =>
    `You can restore it for ${plural(days, "day", "days")} from now. After that its stored content is purged for good.`,
  removeConsequenceSlug: (slug: string) =>
    `The slug ${slug} stays taken: slugs are never reused, even after a purge.`,
  removeClientImpact: (url: string) =>
    `Requests to ${url} fail until it is restored.`,
  removeConfirm: (noun: Noun) => `Remove ${noun}`,
  removeFailed: (name: string, reason: string) =>
    `Couldn't remove ${name}. ${reason}`,
  removed: (name: string, days: number) =>
    `Removed ${name}. Restorable for ${plural(days, "day", "days")}.`,

  // Restore.
  restoreAction: "Restore",
  restoreNow: (name: string) => `Restore ${name}`,
  restored: (name: string) => `Restored ${name}`,
  restoreFailed: (name: string, reason: string) =>
    `Couldn't restore ${name}. ${reason}`,
  restoreExpired: "The retention period has ended, so it can't be restored.",
  restoreUnavailable: "Its retention period has ended.",

  // Purge (hard delete).
  purgeAction: "Purge content",
  purgeTitle: (name: string) => `Purge ${name}?`,
  purgeEffectBefore: "This permanently deletes everything stored for ",
  purgeEffectAfter: ". It cannot be undone and it cannot be restored.",
  purgeConsequenceSlug: (slug: string) =>
    `The slug ${slug} stays taken. The registry row is kept as a purged record.`,
  purgeConsequenceHosted:
    "Every package published to it is deleted. Its names stay in the ever-hosted list, so mirrors keep refusing them until you release them.",
  purgeConsequenceMirror:
    "Everything cached from the upstream is deleted. Nothing is lost that the upstream still serves.",
  purgeClientImpact: (url: string) => `${url} no longer serves anything.`,
  purgeConfirm: "Purge content",
  purgeFailed: (name: string, reason: string) =>
    `Couldn't purge ${name}. ${reason}`,
  purged: (name: string) => `Purged ${name}`,
  purgeNotSupported:
    "This deployment's storage can't delete a registry's content by prefix.",

  // Copy.
  copyFailed: "Couldn't copy. Select the text and copy it by hand.",
  copiedAddress: "Copied the address",

  // Retention.
  retentionLabel: "Retention",
  retentionUnit: "days",
  retentionHelp: (noun: Noun) =>
    `How long a removed ${noun} stays restorable, from 1 to 3650 days. After that its content is purged. Default 30.`,
  retentionInvalid: "Enter a whole number of days from 1 to 3650.",
} as const;
