import { useState, type CSSProperties, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { Kbd, KbdProvider } from "./index";
import { createStaticKbdRegistry, specimenBindings } from "./kbd.fixtures";

// mask: the specimen draws the arrow chevrons with its 16-unit stand-in sprite; production uses lucide.
// See icon.states.tsx. Only glyph interiors are blanked; the chips around them are compared.
const MASK = ["svg.lucide"];

// The specimen's platform toggle defaults to Windows: platform="other".
function Fixture({ children }: { children: ReactNode }) {
  const [registry] = useState(() => createStaticKbdRegistry(specimenBindings));
  return (
    <KbdProvider registry={registry} platform="other">
      {children}
    </KbdProvider>
  );
}

// Hosts: owned by button, search-field and toolbar. Re-drawn with utilities as scaffolding only.
const btn =
  "inline-flex items-center justify-center gap-2 min-h-control px-pad rounded-control border whitespace-nowrap [font:500_14px/20px_var(--font-sans)]";
const btnPrimary = `${btn} border-transparent bg-brand text-on-brand`;
const btnSecondary = `${btn} border-border-strong bg-bg-surface text-fg-default`;
const btnUnavailable = `${btn} border-dashed border-border-disabled bg-bg-disabled text-fg-disabled`;
const field =
  "flex min-w-0 items-center gap-2 min-h-control px-pad rounded-control border border-border-strong bg-bg-surface text-body text-fg-subtle";
const ph = "min-w-0 flex-1 overflow-hidden text-ellipsis whitespace-nowrap";
const monoLabel = "text-kbd text-fg-subtle";

function HostField({ width, label }: { width: number; label: string }) {
  return (
    <div className="grid gap-1">
      <span className={monoLabel}>{label}</span>
      <div
        className="@container/x-kbd-host max-w-full min-w-0"
        style={{ width }}
      >
        <div className={field}>
          <span className="contents text-fg-muted">
            <Icon name="search" />
          </span>
          <span className={ph}>Search versions</span>
          <Kbd shortcut="search.focus" hideBelow="host" />
        </div>
      </div>
    </div>
  );
}

const hoverFill = { "--x-kbd-fill": "var(--bg-surface)" } as CSSProperties;

export const states = defineStates([
  {
    id: "md",
    label: "md (18px)",
    render: () => (
      <Fixture>
        <Kbd shortcut="search.focus" />
      </Fixture>
    ),
  },
  {
    id: "lg",
    label: "lg (sheet only, 22px)",
    render: () => (
      <Fixture>
        <Kbd shortcut="sheet.confirm" usage="reference" size="lg" />
      </Fixture>
    ),
  },
  {
    id: "chord",
    label: "chord (per platform)",
    render: () => (
      <Fixture>
        <Kbd shortcut="palette.open" />
      </Fixture>
    ),
  },
  {
    id: "chord-shift",
    // The specimen state of this name shows Ctrl + Enter (no Shift chip); mirrored as drawn.
    label: "chord with Shift",
    render: () => (
      <Fixture>
        <Kbd shortcut="form.submit" />
      </Fixture>
    ),
  },
  {
    id: "sequence",
    label: "sequence (sheet, palette)",
    render: () => (
      <Fixture>
        <Kbd shortcut="nav.go-registry" />
      </Fixture>
    ),
  },
  {
    id: "arrow-keys",
    mask: MASK,
    label: "arrow keys",
    render: () => (
      <Fixture>
        <span className="inline-flex items-center gap-2">
          <Kbd shortcut="nav.up" />
          <Kbd shortcut="nav.down" />
        </span>
      </Fixture>
    ),
  },
  {
    id: "host-hover",
    label: "host hover (fill swaps to surface)",
    render: () => (
      <Fixture>
        <span
          className="inline-flex items-center gap-2 min-h-control px-pad rounded-control bg-bg-subtle text-body text-fg-default"
          style={hoverFill}
        >
          Search
          <Kbd shortcut="search.focus" />
        </span>
      </Fixture>
    ),
  },
  {
    id: "on-brand",
    label: "on-brand skin",
    render: () => (
      <Fixture>
        <span className={btnPrimary} role="button" tabIndex={0}>
          Approve
          <Kbd shortcut="governance.approve" variant="on-brand" />
        </span>
      </Fixture>
    ),
  },
  {
    id: "host-unavailable",
    label: "host unavailable (chip removed)",
    render: () => (
      <Fixture>
        <span
          className={btnUnavailable}
          role="button"
          tabIndex={0}
          aria-disabled="true"
        >
          Approve
          <Kbd
            shortcut="governance.approve"
            variant="on-brand"
            hostState="unavailable"
          />
        </span>
      </Fixture>
    ),
  },
  {
    id: "menu-search-trigger",
    mask: MASK,
    label: "menu Search trigger (240px)",
    render: () => (
      <Fixture>
        <div className="flex w-[240px] max-w-full items-center gap-2 min-h-control px-pad rounded-control border border-border-strong bg-bg-surface text-body text-fg-muted">
          <Icon name="search" />
          <span className={ph}>Search</span>
          <Kbd shortcut="palette.open" hideBelow="page" />
        </div>
      </Fixture>
    ),
    widths: [360, 840],
  },
  {
    id: "governance-buttons",
    label: "Governance review buttons",
    render: () => (
      <Fixture>
        <div className="flex flex-wrap items-center gap-4">
          <span className={btnPrimary} role="button" tabIndex={0}>
            Approve
            <Kbd shortcut="governance.approve" variant="on-brand" />
          </span>
          <span className={btnSecondary} role="button" tabIndex={0}>
            Block
            <Kbd shortcut="governance.block" />
          </span>
        </div>
      </Fixture>
    ),
  },
  {
    id: "host-widths",
    mask: MASK,
    label:
      "Toolbar search at three host widths (chip hidden under 240px, coarse pointer hides all)",
    render: () => (
      <Fixture>
        <div className="grid w-full gap-3">
          <HostField width={320} label="320px" />
          <HostField width={240} label="240px (threshold, chip shown)" />
          <HostField
            width={200}
            label="200px (chip removed, placeholder intact)"
          />
        </div>
      </Fixture>
    ),
    widths: [360, 840],
  },
  {
    id: "sheet-rows",
    label:
      "Keyboard shortcut sheet rows (reference chips, never hidden, read by screen readers)",
    render: () => {
      const row =
        "flex items-center justify-between gap-4 text-body text-fg-default";
      return (
        <Fixture>
          <div className="grid w-full max-w-[360px] gap-2 rounded-panel border border-border-default bg-bg-raised p-3">
            <div className={row}>
              <span>Open the command palette</span>
              <Kbd shortcut="palette.open" usage="reference" size="lg" />
            </div>
            <div className={row}>
              <span>Focus Search</span>
              <Kbd shortcut="search.focus" usage="reference" size="lg" />
            </div>
            <div className={row}>
              <span>Go to Registry</span>
              <Kbd shortcut="nav.go-registry" usage="reference" size="lg" />
            </div>
            <div className={row}>
              <span>Choose Approve and move to the reason</span>
              <Kbd shortcut="governance.approve" usage="reference" size="lg" />
            </div>
          </div>
        </Fixture>
      );
    },
  },
]);
