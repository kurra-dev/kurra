import { Icon, type IconName } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";

import type { Registry } from "../../lib/types-registries";
import { isRestorable } from "./registry-model";
import { statusText } from "./status-text";

type Look = { icon: IconName; tone: string; key: string };

function look(registry: Registry, now: Date): Look {
  if (registry.state === "purged")
    return { icon: "delete", tone: "text-fg-muted", key: "purged" };
  if (registry.state === "removed")
    return {
      icon: "clock",
      tone: isRestorable(registry, now)
        ? "text-verdict-quarantine"
        : "text-fg-muted",
      key: "removed",
    };
  if (registry.warnings?.length)
    return { icon: "warning", tone: "text-verdict-quarantine", key: "warning" };
  return { icon: "check", tone: "text-verdict-allow", key: "active" };
}

/** The status cell: one glyph per state (never colour alone, G-12) with the full text in a tooltip. */
export function RegistryStatusIcon({
  registry,
  now,
}: {
  registry: Registry;
  now: Date;
}) {
  const g = look(registry, now);
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>
        <span
          data-slot="registry-status"
          data-status={g.key}
          className={`inline-flex size-6 items-center justify-center rounded-control ${g.tone}`}
        >
          <Icon name={g.icon} size={16} />
        </span>
      </TooltipTrigger>
      <TooltipContent>{statusText(registry, now)}</TooltipContent>
    </Tooltip>
  );
}
