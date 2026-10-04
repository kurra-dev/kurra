import { t, plural } from "@lingui/core/macro";

import type { Registry } from "../../lib/types-registries";
import { daysToRestore, isRestorable } from "./registry-model";

/**
 * The state in words, for the tooltip and the table's accessible status text. A warning rides along on an active row.
 * Resolves the message when called, so it follows the active locale.
 */
export function statusText(registry: Registry, now: Date): string {
  if (registry.state === "purged")
    return t({
      id: "registry-common.status-purged",
      message: "Purged. The content is deleted and can’t be restored.",
      comment: "Status of a registry whose content was purged.",
    });
  if (registry.state === "removed") {
    if (!isRestorable(registry, now))
      return t({
        id: "registry-common.status-removed-ended",
        message:
          "Removed. Retention has ended, so it can’t be restored and kurra will purge its content.",
        comment: "Status of a removed registry whose retention period is over.",
      });
    const days = daysToRestore(registry, now);
    return t({
      id: "registry-common.status-removed",
      message: plural(days, {
        one: "Removed. # day left to restore.",
        other: "Removed. # days left to restore.",
      }),
      comment:
        "Status of a removed registry. The number is the days left to restore it.",
    });
  }
  const warning = registry.warnings?.[0];
  return warning
    ? t({
        id: "registry-common.status-active-warning",
        message: `Active. ${warning}`,
        comment:
          "Status of an active registry that has a warning. The placeholder is the warning text.",
      })
    : t({
        id: "registry-common.status-active",
        message: "Active",
        comment: "Status of a registry that is serving clients.",
      });
}
