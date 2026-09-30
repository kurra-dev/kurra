import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import {
  Skeleton,
  SkeletonAvatar,
  SkeletonChart,
  SkeletonEcosystemTile,
  SkeletonPanel,
  SkeletonText,
} from "./index";

// mask: the spinner glyph is drawn by the specimen's stand-in sprite; production uses lucide.
// See icon.states.tsx. Only glyph interiors are blanked.
const MASK = ["svg.lucide"];

// The bordered panel is the consumer's surface (blocks sit on a --bg-surface panel), re-drawn here as scaffolding.
const shape =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-3";
const btn =
  "inline-flex min-h-control items-center justify-center gap-2 rounded-control border border-dashed border-border-disabled bg-bg-disabled px-pad whitespace-nowrap text-fg-disabled [font:500_14px/20px_var(--font-sans)]";
const busy = "inline-flex items-center gap-2";
const busyMuted = `${busy} text-fg-muted text-small`;

export const states = defineStates([
  {
    id: "text-line",
    label: "text line (12px bar in 20px box)",
    render: () => <SkeletonText />,
  },
  {
    id: "block",
    label: "block (field or code)",
    render: () => (
      <Skeleton variant="block" style={{ height: "var(--control-h)" }} />
    ),
  },
  {
    id: "list-row",
    label: "list row (two-line)",
    render: () => (
      <div aria-hidden="true" className={`${shape} py-0`}>
        <div className="grid min-h-row2 grid-cols-[20px_1fr] items-center gap-3">
          <Skeleton variant="avatar" />
          <div className="grid w-full gap-2">
            <Skeleton style={{ width: "70%" }} />
            <Skeleton style={{ width: "40%" }} />
          </div>
        </div>
      </div>
    ),
  },
  {
    id: "panel",
    label: "panel",
    render: () => (
      <div className={shape}>
        <SkeletonPanel lines={2} />
      </div>
    ),
  },
  {
    id: "chart",
    label: "chart",
    render: () => (
      <div className={shape}>
        <SkeletonChart />
      </div>
    ),
  },
  {
    id: "ecosystem-tile",
    label: "ecosystem tile 24 and 32 (no glyph)",
    render: () => (
      <div aria-hidden="true" className="flex items-center gap-3">
        <SkeletonEcosystemTile size={24} />
        <SkeletonEcosystemTile size={32} />
      </div>
    ),
  },
  {
    id: "avatar",
    label: "avatar 20 (circle)",
    render: () => (
      <div className="flex items-center gap-3">
        <SkeletonAvatar />
      </div>
    ),
  },
  {
    id: "spinner-instead",
    mask: MASK,
    // G-17: a disabled control is exempt from contrast, drawn here as a plain element.
    axeDisable: ["color-contrast"],
    label: "spinner instead: button, field, refresh",
    // Hosts owned by button and loading-indicator, re-drawn as scaffolding.
    render: () => (
      <>
        <span className={busy}>
          <button
            type="button"
            className={btn}
            aria-busy="true"
            aria-disabled="true"
          >
            <Icon name="spinner" size={16} />
            Rotate credential
          </button>
        </span>
        <span className={busyMuted}>
          <Icon name="spinner" size={12} />
          Checking name
        </span>
        <span className={busyMuted}>
          <Icon name="spinner" size={12} />
          Updated 2m ago
        </span>
      </>
    ),
  },
]);
