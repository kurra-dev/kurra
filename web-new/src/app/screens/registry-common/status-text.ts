import type { Registry } from "../../lib/types-registries";
import { daysToRestore, isRestorable } from "./registry-model";
import { registryCommonMessages as t } from "./registry-common.messages";

/** The state in words, for the tooltip and the table's accessible status text. A warning rides along on an active row. */
export function statusText(registry: Registry, now: Date): string {
  if (registry.state === "purged") return t.statusPurgedDetail;
  if (registry.state === "removed")
    return isRestorable(registry, now)
      ? t.statusRemovedDetail(daysToRestore(registry, now))
      : t.statusExpiredDetail;
  const warning = registry.warnings?.[0];
  return warning ? t.statusAttention(t.stateActive, warning) : t.stateActive;
}
