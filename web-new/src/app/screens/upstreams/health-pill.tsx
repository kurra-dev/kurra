import { Icon } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { VerdictPill } from "@/components/verdict-pill";

import type { UpstreamHealth } from "../../lib/types-upstreams";
import { healthText } from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

/** The health pill: an attention pill with its own glyph (a green "allowed" pill would claim a verdict, VDP-02). */
export function HealthPill({ health }: { health: UpstreamHealth }) {
  switch (health.status) {
    case "ok":
      return (
        <VerdictPill
          variant="attention"
          verdict="allowed"
          label={t.healthOk}
          glyph={<Icon name="check" size={12} />}
        />
      );
    case "degraded":
      return (
        <VerdictPill
          variant="attention"
          verdict="quarantined"
          label={t.healthDegraded}
          glyph={<Icon name="warning" size={12} />}
        />
      );
    case "down":
      return (
        <VerdictPill
          variant="attention"
          verdict="blocked"
          label={t.healthDown}
          glyph={<Icon name="error" size={12} />}
        />
      );
    default:
      return (
        <VerdictPill
          variant="attention"
          verdict="scanning"
          label={t.healthUnknown}
          glyph={<Icon name="clock" size={12} />}
        />
      );
  }
}

const GLYPH = {
  ok: { name: "check", tone: "text-verdict-allow" },
  degraded: { name: "warning", tone: "text-verdict-quarantine" },
  down: { name: "error", tone: "text-verdict-block" },
  unknown: { name: "clock", tone: "text-fg-muted" },
} as const;

/** The status cell: a glyph per state (never colour alone, G-12), the full text in a tooltip; the table names the cell from `statusLabel`. */
export function HealthIcon({ health }: { health: UpstreamHealth }) {
  const g = GLYPH[health.status] ?? GLYPH.unknown;
  const text = healthText(health);
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>
        <span
          data-slot="health-icon"
          data-status={health.status}
          className={`inline-flex size-6 items-center justify-center rounded-control ${g.tone}`}
        >
          <Icon name={g.name} size={16} />
        </span>
      </TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  );
}
