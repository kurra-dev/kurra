import { defineStates } from "@/gallery/types";

import { StatStrip, StatTile } from "./index";
import { StatTileShell, StatTileSkeleton } from "./stat-tile";
import { StatTileProbe } from "./stat-tile.probe";
import { SparkStandIn } from "./stat-tile.spark";

const WIDTHS = [360, 840, 1280];
const P = "vs previous 7 days";
// Glyph interiors: the specimen sprite is a stand-in for lucide (sanctioned mask).
const MASK = ["svg.lucide"];

const staleAt = () => new Date(Date.now() - (4 * 60 + 5) * 1000).toISOString();

export function SpecimenStrip() {
  return (
    <StatStrip role="group" aria-label="Last 7 days">
      <StatTile
        label="Requests"
        value={1204311}
        compact
        variant="sparkline"
        delta={{ value: 4.2, unit: "percent", period: P }}
        sparkline={<SparkStandIn kind="requests" />}
      />
      <StatTile
        label="Cache hit rate"
        value={94.1}
        format="percent"
        variant="sparkline"
        delta={{ value: 0.6, unit: "points", period: P }}
        sparkline={<SparkStandIn kind="hit" />}
      />
      <StatTile
        label="Blocked"
        value={37}
        verdict="blocked"
        variant="sparkline"
        delta={{ value: -3, unit: "count", period: P }}
        sparkline={<SparkStandIn kind="blocked" />}
        asChild
      >
        <a href="#blocked" data-visual-target />
      </StatTile>
      <StatTile
        label="Quarantined"
        value={5}
        verdict="quarantined"
        variant="sparkline"
        note="Held back by policy"
        sparkline={<SparkStandIn kind="quarantined" />}
        asChild
      >
        <a href="#quarantined" />
      </StatTile>
    </StatStrip>
  );
}

export const states = defineStates([
  {
    id: "loading",
    widths: WIDTHS,
    label: "loading",
    // The delayed path (300 ms) is proven in Vitest and a browser case; the box is drawn directly, as the
    // specimen draws it (bars at the specimen offsets, no reserved height).
    render: () => (
      <StatTileShell aria-busy="true">
        <StatTileSkeleton />
      </StatTileShell>
    ),
  },
  {
    id: "no-data-yet",
    widths: WIDTHS,
    label: "no data yet",
    render: () => (
      <StatTile
        label="Requests"
        value={null}
        note="No requests in this period"
      />
    ),
  },
  {
    id: "error",
    widths: WIDTHS,
    label: "error",
    mask: MASK,
    render: () => (
      <StatTile
        label="Requests"
        value={null}
        status="error"
        error={{ onRetry: () => undefined }}
      />
    ),
  },
  {
    id: "zero-stale",
    widths: WIDTHS,
    label: "zero, stale",
    render: () => <StatTile label="Blocked" value={0} updatedAt={staleAt()} />,
  },
  {
    id: "stale-fixed",
    label: "stale, fixed time",
    visual: false,
    render: () => (
      <StatTile label="Blocked" value={0} updatedAt="2026-09-29T10:10:02Z" />
    ),
  },
  {
    // A lone ready tile with a delta: the browser cases compare its box with the other ready states.
    id: "ready",
    label: "ready, delta",
    visual: false,
    render: () => (
      <StatTile
        label="Requests"
        value={1204311}
        compact
        delta={{ value: 4.2, unit: "percent", period: P }}
      />
    ),
  },
  {
    // Bare section in the specimen (no .state cell): compared by e2e/components/stat-tile.spec.ts.
    id: "strip",
    label: "strip, 4 tiles with sparklines",
    visual: false,
    render: () => <SpecimenStrip />,
  },
  {
    id: "probe",
    label: "probe",
    visual: false,
    render: () => <StatTileProbe />,
  },
]);
