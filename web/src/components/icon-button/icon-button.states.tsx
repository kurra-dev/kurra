import { useEffect, useState, type ReactNode } from "react";

import { TooltipProvider, suppressTooltipFocus } from "@/components/tooltip";
import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { Settled } from "../button/settled";
import { IconButton } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
// Glyphs inside an invisible wrapper are not painted, so they stay unmasked.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel (secondary buttons sit on a surface).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-3";
// Scaffolding for the tooltip the specimen draws statically (.x-actions-tipbox, .x-actions-tip).
const tipbox = "relative inline-block pb-8";
const tip =
  "absolute left-0 top-[calc(100%-var(--space-6))] whitespace-nowrap rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg";
// Scaffolding for the specimen's .x-actions-r row.
const row =
  "flex justify-between gap-3 rounded-control border border-border-default bg-bg-surface px-3 py-2 text-body";
const group = "flex gap-2";

// Scaffolding: the specimen draws no tooltip on focus, so the focus-open is held off for the capture.
function NoFocusTip({ children }: { children: ReactNode }) {
  useEffect(() => {
    suppressTooltipFocus(600_000);
  }, []);
  return children;
}

function LiveBusy() {
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid gap-4">
      <button
        type="button"
        data-probe="toggle"
        onClick={() => setLoading((v) => !v)}
      >
        Toggle busy
      </button>
      <div className="flex gap-2">
        <IconButton data-probe="ghost" aria-label="Refresh" loading={loading}>
          <Icon name="spinner" />
        </IconButton>
        <IconButton
          data-probe="secondary"
          variant="secondary"
          aria-label="Refresh secondary"
          loading={loading}
        >
          <Icon name="copy" />
        </IconButton>
      </div>
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <IconButton aria-label="Copy digest">
        <Icon name="copy" />
      </IconButton>
    ),
  },
  {
    id: "hover-with-tooltip",
    label: "hover with tooltip",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    // The real tooltip is portaled and delayed; the specimen's static tip is redrawn and the real one held shut.
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <div className={tipbox}>
          <IconButton aria-label="Copy digest" data-visual-target>
            <Icon name="copy" />
          </IconButton>
          <span className={tip}>Copy digest</span>
        </div>
      </TooltipProvider>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <NoFocusTip>
        <IconButton aria-label="Edit token name" data-visual-target>
          <Icon name="edit" />
        </IconButton>
      </NoFocusTip>
    ),
  },
  {
    id: "active",
    label: "active",
    interaction: "active",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <IconButton aria-label="Edit token name" data-visual-target>
          <Icon name="edit" />
        </IconButton>
      </TooltipProvider>
    ),
  },
  {
    id: "copied",
    label: "copied (1.6s)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <IconButton aria-label="Copied">
        <Icon name="check" />
      </IconButton>
    ),
  },
  {
    id: "loading",
    label: "loading",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled>
        <IconButton aria-label="Refreshing" loading>
          <Icon name="spinner" />
        </IconButton>
      </Settled>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <IconButton aria-label="Edit token name" disabled>
        <Icon name="edit" />
      </IconButton>
    ),
  },
  {
    id: "danger-ghost-hover",
    label: "danger ghost hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <IconButton
          variant="danger"
          aria-haspopup="dialog"
          aria-label="Revoke token ci-token"
          data-visual-target
        >
          <Icon name="delete" />
        </IconButton>
      </TooltipProvider>
    ),
  },
  {
    id: "secondary-on-surface",
    label: "secondary on surface",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <IconButton variant="secondary" aria-label="More actions for npmjs">
          <Icon name="more" />
        </IconButton>
      </div>
    ),
  },
  {
    id: "row-actions",
    label:
      "row actions: 3 icon buttons wide, one More actions narrow (container query)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={`${row} w-full`}>
        <span className="font-mono tabular-nums">npmjs</span>
        <span className={`${group} hidden @cq-md/vp:flex`}>
          <IconButton aria-label="Copy upstream URL">
            <Icon name="copy" />
          </IconButton>
          <IconButton aria-label="Edit npmjs">
            <Icon name="edit" />
          </IconButton>
          <IconButton
            variant="danger"
            aria-haspopup="dialog"
            aria-label="Delete npmjs"
          >
            <Icon name="delete" />
          </IconButton>
        </span>
        <span className={`${group} flex @cq-md/vp:hidden`}>
          <IconButton aria-label="More actions for npmjs">
            <Icon name="more" />
          </IconButton>
        </span>
      </div>
    ),
  },
  // Behavior demos below have no specimen cell.
  {
    id: "live-unavailable",
    label: "live unavailable",
    visual: false,
    render: () => (
      <IconButton
        variant="danger"
        aria-haspopup="dialog"
        aria-label="Delete upstream npmjs"
        unavailable={{ reason: "Requires upstreams:write" }}
      >
        <Icon name="delete" />
      </IconButton>
    ),
  },
  {
    id: "live-hover-reveal",
    label: "live hover reveal",
    visual: false,
    // Scaffold for ICB-04: a row that reveals its actions on hover; the component itself never hides.
    render: () => (
      <div className={`group ${row} w-full`}>
        <span className="font-mono tabular-nums">npmjs</span>
        <span
          data-probe="actions"
          className={`${group} pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:focus-within:opacity-100`}
        >
          <IconButton aria-label="Edit npmjs">
            <Icon name="edit" />
          </IconButton>
        </span>
      </div>
    ),
  },
  {
    id: "live-busy",
    label: "live busy",
    visual: false,
    render: () => <LiveBusy />,
  },
  {
    id: "live-pairs",
    label: "live pairs",
    visual: false,
    render: () => (
      <div className={panel}>
        <div className={group}>
          <IconButton data-probe="ghost" aria-label="Copy digest">
            <Icon name="copy" />
          </IconButton>
          <IconButton
            data-probe="secondary"
            variant="secondary"
            aria-label="More actions for npmjs"
          >
            <Icon name="more" />
          </IconButton>
          <IconButton
            data-probe="danger"
            variant="danger"
            aria-haspopup="dialog"
            aria-label="Delete npmjs"
          >
            <Icon name="delete" />
          </IconButton>
          <IconButton
            data-probe="unavailable"
            aria-label="Delete upstream"
            unavailable={{ reason: "Requires upstreams:write" }}
          >
            <Icon name="delete" />
          </IconButton>
          <IconButton data-probe="disabled" aria-label="Edit" disabled>
            <Icon name="edit" />
          </IconButton>
        </div>
      </div>
    ),
  },
  {
    id: "live-five",
    label: "live five siblings",
    visual: false,
    render: () => (
      <div className={group}>
        {(["copy", "edit", "eye", "search", "plus"] as const).map((n) => (
          <IconButton key={n} aria-label={`Action ${n}`}>
            <Icon name={n} />
          </IconButton>
        ))}
      </div>
    ),
  },
]);
