import { Icon } from "@/components/icon";
import { VerdictPill } from "@/components/verdict-pill";

import type { UpstreamHealth } from "../../lib/types-upstreams";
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
