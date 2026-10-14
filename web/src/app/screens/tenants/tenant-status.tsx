import { Icon, type IconName } from "@/components/icon";

import type { TenantRow } from "./tenants-model";
import { tenantStatus } from "./tenants-model";
import type { TenantsMessages } from "./tenants.messages";

const LOOK: Record<"removed" | "purging", { icon: IconName; tone: string }> = {
  // Restorable reads as a warning; once a purge has begun it can't come back, so it steps back like a purged registry.
  removed: { icon: "clock", tone: "text-severity-moderate" },
  purging: { icon: "delete", tone: "text-fg-muted" },
};

/** The lifecycle state of a removed tenant: a glyph and the word, never colour alone. Nothing for a live tenant. */
export function TenantStatus({
  row,
  messages: t,
}: {
  row: TenantRow;
  messages: TenantsMessages;
}) {
  const status = tenantStatus(row);
  if (status === "active") return null;
  const look = LOOK[status];
  return (
    <span
      data-slot="tenant-status"
      data-status={status}
      className={`inline-flex shrink-0 items-center gap-1 text-small-strong ${look.tone}`}
    >
      <Icon name={look.icon} size={16} />
      {status === "purging" ? t.statusPurging : t.statusRemoved}
    </span>
  );
}
