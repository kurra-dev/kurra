import { useState } from "react";

import { Button } from "@/components/button";
import { CountBadge } from "@/components/count-badge";
import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { ToggleButton } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel (secondary controls sit on a surface, TGB-06).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface";

const filter = <Icon name="filter" size={16} />;

function Panel({ children }: { children: React.ReactNode }) {
  return <div className={`${panel} p-3`}>{children}</div>;
}

// The toolbar is owned by `toolbar`; this re-draws its row (search, wide toggles, narrow Filters).
function ToolbarRow() {
  const [blocked, setBlocked] = useState(true);
  const [inherited, setInherited] = useState(false);
  return (
    <div className={`${panel} p-4`}>
      <div className="flex flex-wrap items-center gap-2">
        <input
          className="h-control w-full max-w-[220px] rounded-control border border-border-control bg-bg-surface px-pad text-input text-fg-default placeholder:text-fg-subtle"
          placeholder="Search packages"
          aria-label="Search packages"
        />
        <span className="flex flex-wrap items-center gap-2 @max-cq-md/vp:hidden">
          <ToggleButton
            leading={filter}
            pressed={blocked}
            onPressedChange={setBlocked}
          >
            Blocked only
          </ToggleButton>
          <ToggleButton
            leading={filter}
            pressed={inherited}
            onPressedChange={setInherited}
          >
            Show inherited
          </ToggleButton>
        </span>
        <span className="hidden @max-cq-md/vp:inline-flex">
          <Button leading={filter}>
            <span className="inline-flex items-center gap-2">
              Filters
              <CountBadge count={2} />
            </span>
          </Button>
        </span>
      </div>
    </div>
  );
}

function LiveAsync() {
  const [log, setLog] = useState("idle");
  return (
    <div className="grid gap-2">
      <ToggleButton
        leading={filter}
        data-probe="async"
        onPressedChange={(next) =>
          new Promise<void>((resolve) => {
            setLog(`started ${next}`);
            setTimeout(() => {
              setLog(`settled ${next}`);
              resolve();
            }, 800);
          })
        }
      >
        Blocked only
      </ToggleButton>
      <span data-probe="log">{log}</span>
    </div>
  );
}

export const states = defineStates([
  {
    id: "unpressed",
    label: "unpressed (click me)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton leading={filter}>Blocked only</ToggleButton>
      </Panel>
    ),
  },
  {
    id: "pressed",
    label: "pressed",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton leading={filter} defaultPressed>
          Blocked only
        </ToggleButton>
      </Panel>
    ),
  },
  {
    id: "hover-unpressed",
    label: "hover unpressed",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton leading={filter} data-visual-target>
          Blocked only
        </ToggleButton>
      </Panel>
    ),
  },
  {
    id: "hover-pressed",
    label: "hover pressed",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton leading={filter} defaultPressed data-visual-target>
          Blocked only
        </ToggleButton>
      </Panel>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton leading={filter} defaultPressed data-visual-target>
          Show inherited
        </ToggleButton>
      </Panel>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton disabled>Show inherited</ToggleButton>
      </Panel>
    ),
  },
  {
    id: "icon-only",
    label: "icon-only (Wrap lines)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <ToggleButton iconOnly aria-label="Wrap lines" defaultPressed>
          <Icon name="menu" size={16} />
        </ToggleButton>
      </Panel>
    ),
  },
  {
    id: "toolbar",
    label: "toolbar: wide shows toggles, narrow shows Filters (2)",
    mask: MASK,
    widths: WIDTHS,
    render: () => <ToolbarRow />,
  },
  {
    id: "live-unavailable",
    label: "live unavailable",
    visual: false,
    render: () => (
      <ToggleButton
        leading={filter}
        unavailable={{ reason: "Requires policies:read" }}
      >
        Blocked only
      </ToggleButton>
    ),
  },
  {
    id: "live-async",
    label: "live async",
    visual: false,
    render: () => <LiveAsync />,
  },
  {
    id: "live-no-leading",
    label: "live no leading",
    visual: false,
    render: () => <ToggleButton>Show inherited</ToggleButton>,
  },
  {
    id: "live-group",
    label: "live group",
    visual: false,
    render: () => (
      <div className="flex gap-2">
        <ToggleButton leading={filter}>Blocked only</ToggleButton>
        <ToggleButton leading={filter}>Show inherited</ToggleButton>
      </div>
    ),
  },
]);
