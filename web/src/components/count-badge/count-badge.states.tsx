import { defineStates } from "@/gallery/types";

import { CountBadge, CountBadgeSkeleton } from "./index";

// The tab row and the strip are hosts owned by other components (tabs, panel header); they are
// re-drawn here with utilities as scaffolding, matching the specimen's .x-data1-tabs and .x-data1-strip.
// mask: the attention glyph is the specimen's hand-drawn stand-in; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const tabs =
  "flex w-fit max-w-full gap-4 overflow-x-auto border-b border-border-default bg-bg-surface px-4";
const tab =
  "inline-flex h-10 items-center gap-2 whitespace-nowrap border-b-2 border-transparent text-fg-muted [font:500_14px/20px_var(--font-sans)]";
const tabCurrent = `${tab} !border-brand !text-fg-default`;
const strip =
  "flex min-h-10 items-center gap-2 rounded-panel border border-border-default bg-bg-subtle px-3 text-body-strong text-fg-default";

export const states = defineStates([
  {
    id: "in-tabs",
    label: "in tabs",
    widths: WIDTHS,
    // The scrollable tab row is scaffolding for the tabs component, which owns its keyboard access.
    axeDisable: ["scrollable-region-focusable"],
    render: () => (
      <div className={tabs}>
        <span className={tabCurrent} aria-current="page">
          Versions <CountBadge count={84} />
        </span>
        <span className={tab}>
          Advisories <CountBadge count={3} />
        </span>
        <span className={tab}>
          Package licenses <CountBadge count={0} />
        </span>
        <span className={tab}>
          Activity <CountBadge count={1204} />
        </span>
      </div>
    ),
  },
  {
    id: "neutral",
    label: "neutral",
    widths: WIDTHS,
    render: () => <CountBadge count={12} />,
  },
  {
    id: "attention",
    label: "attention (needs review)",
    widths: WIDTHS,
    mask: MASK,
    render: () => <CountBadge variant="attention" count={5} />,
  },
  {
    id: "subtle-strip",
    label: "on a subtle strip: inset fill",
    widths: WIDTHS,
    render: () => (
      <div className={strip} data-surface="subtle">
        Tenants <CountBadge count={4} />
      </div>
    ),
  },
  {
    id: "flash",
    label: "live update flash (200ms)",
    widths: WIDTHS,
    render: () => <CountBadge count={13} />,
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    render: () => <CountBadgeSkeleton />,
  },
  {
    id: "menu-item",
    label: "menu item, Governance",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <div className={`${strip} !bg-bg-canvas`}>
        Governance <CountBadge variant="attention" count={5} />
      </div>
    ),
  },
  // Not in the specimen: reached from Vitest and browser cases.
  {
    id: "dot",
    label: "rail dot (E-05)",
    visual: false,
    render: () => (
      <span data-testid="host" className="inline-flex items-center gap-2">
        Compliance <CountBadge variant="attention" dot count={5} />
      </span>
    ),
  },
  {
    id: "overflow",
    label: "1k+ exact value",
    visual: false,
    render: () => (
      <span className="inline-flex items-center gap-2">
        Activity <CountBadge count={1204} />
        <CountBadge count={999} />
        <CountBadge count={8} />
        <CountBadge count={84} />
      </span>
    ),
  },
  {
    id: "loading-live",
    label: "loading, live",
    visual: false,
    render: () => (
      <span className="inline-flex items-center gap-2">
        Versions <CountBadge count={0} loading />
      </span>
    ),
  },
  {
    id: "truncate",
    label: "label truncates, count stays",
    visual: false,
    render: () => (
      <div className="flex w-40 items-center gap-2">
        <span className="min-w-0 truncate">
          A very long panel title that cannot fit
        </span>
        <CountBadge count={84} />
      </div>
    ),
  },
]);
