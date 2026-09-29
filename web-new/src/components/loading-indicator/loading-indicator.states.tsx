import { useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import {
  LoadingProgress,
  RefreshIndicator,
  Spinner,
  useBusyState,
} from "./index";
import { Settled } from "./settled";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: the button belongs to `button`. It reproduces the specimen's k-btn box.
const btn =
  "box-border inline-flex min-h-control items-center justify-center gap-2 whitespace-nowrap rounded-control border px-pad text-body-medium";
const btnPrimary = "border-transparent bg-brand text-on-brand";
const btnSecondary = "border-border-strong bg-bg-surface text-fg-default";

function Btn({
  label,
  loading,
  primary,
  target,
  probe,
  delayed,
}: {
  label: string;
  loading?: boolean;
  primary?: boolean;
  target?: boolean;
  probe?: string;
  delayed?: boolean;
}) {
  const busy = useBusyState(
    loading ?? false,
    delayed ? undefined : { delay: 0, min: 0 },
  );
  return (
    <button
      type="button"
      {...busy.props}
      onClick={busy.guard()}
      {...(target ? { "data-visual-target": true } : {})}
      {...(probe ? { "data-probe": probe } : {})}
      className={`${btn} ${primary ? btnPrimary : btnSecondary} focus-ring`}
    >
      {delayed ? (
        // A real button reserves the icon slot so its box never changes (LDG-02, G-83).
        <Spinner variant="inherit" size={16} active={loading ?? false} />
      ) : busy.shown ? (
        <Spinner variant="inherit" size={16} />
      ) : null}
      {label}
    </button>
  );
}

function LiveButton() {
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid gap-4">
      <button
        type="button"
        data-probe="toggle"
        onClick={() => setLoading((v) => !v)}
        className={`${btn} ${btnSecondary} focus-ring`}
      >
        Toggle
      </button>
      <span>
        <Btn
          primary
          loading={loading}
          label="Rotate credential"
          probe="busy"
          delayed
        />
      </span>
    </div>
  );
}

function LiveRefresh() {
  const [refreshing, setRefreshing] = useState(false);
  return (
    <div className="grid gap-2">
      <button
        type="button"
        data-probe="toggle"
        onClick={() => setRefreshing((v) => !v)}
        className={`${btn} ${btnSecondary} focus-ring`}
      >
        Toggle
      </button>
      <p data-probe="before" className="m-0 text-body text-fg-default">
        Above
      </p>
      <RefreshIndicator
        data-probe="refresh"
        refreshing={refreshing}
        updatedAt="2026-09-29T11:58:00Z"
        now={Date.parse("2026-09-29T12:00:00Z")}
      />
      <p data-probe="after" className="m-0 text-body text-fg-default">
        Below
      </p>
    </div>
  );
}

const spinCell =
  "grid justify-items-center gap-1 text-fg-subtle [font:500_11px/16px_var(--font-mono)]";

function Sized({ size, text }: { size: 12 | 16 | 20; text: string }) {
  return (
    <span className={spinCell}>
      <Spinner size={size} />
      {text}
    </span>
  );
}

const stack = "grid w-full max-w-[360px] gap-4";
const one = "w-full max-w-[360px]";

function Wrap({ children }: { children: ReactNode }) {
  return <Settled>{children}</Settled>;
}

export const states = defineStates([
  {
    id: "spinner-sizes",
    label: "spinner sizes 12, 16, 20",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Wrap>
        <div className="flex items-center gap-6 text-brand">
          <Sized size={12} text="12px" />
          <Sized size={16} text="16px" />
          <Sized size={20} text="20px" />
        </div>
      </Wrap>
    ),
  },
  {
    id: "button-busy",
    label:
      "button: idle, busy (label kept, width unchanged), busy secondary, focused",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Wrap>
        <div className="flex flex-wrap items-start gap-4">
          <Btn primary label="Rotate credential" />
          <Btn primary loading label="Rotate credential" />
          <Btn loading label="Test connection" />
          <Btn primary loading target label="Rotate credential" />
        </div>
      </Wrap>
    ),
    interaction: "focus-visible",
  },
  {
    id: "determinate",
    label: "determinate 0, 40, 100",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Wrap>
        <div className={stack}>
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            value={0}
            max={100}
            valueText="0 of 120 packages"
            announceCompletion={false}
          />
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            value={40}
            max={100}
            valueText="48 of 120 packages"
            announceCompletion={false}
          />
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            status="complete"
            value={100}
            max={100}
            valueText="120 of 120 packages"
            completeLabel="SBOM export ready."
            resultHint="Find it in Activity."
            announceCompletion={false}
          />
        </div>
      </Wrap>
    ),
  },
  {
    id: "indeterminate",
    label: "indeterminate (reduced motion: static half fill)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Wrap>
        <div className={one}>
          <LoadingProgress
            variant="indeterminate"
            label="Re-scanning cached packages for platform-team"
            resultHint="Runs in the background. Results appear in Activity."
          />
        </div>
      </Wrap>
    ),
  },
  {
    id: "refresh",
    label: "refresh: data stays, small spinner and timestamp",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Wrap>
        <RefreshIndicator
          refreshing
          updatedAt="2026-09-29T11:58:00Z"
          now={Date.parse("2026-09-29T12:00:00Z")}
        />
      </Wrap>
    ),
  },
  {
    id: "timing",
    label: "timing (G-62): nothing before 300 ms, then visible at least 500 ms",
    widths: WIDTHS,
    // Scaffolding: the specimen's timeline strip is drawn, not a component.
    render: () => (
      <div className="box-border flex h-7 w-full overflow-hidden rounded-control border border-border-default bg-bg-surface [font:500_11px/28px_var(--font-mono)]">
        <span className="flex-[30] overflow-hidden whitespace-nowrap bg-bg-subtle px-2 text-fg-muted">
          0 to 300 ms: nothing
        </span>
        <span className="flex-[50] overflow-hidden whitespace-nowrap border-l border-border-strong bg-brand-tint px-2 text-fg-default">
          shown 500 ms minimum
        </span>
        <span className="flex-[20] overflow-hidden whitespace-nowrap [border-left:1px_dashed_var(--border-strong)] px-2 text-fg-muted">
          result
        </span>
      </div>
    ),
  },
  {
    id: "skeleton-region",
    label: "skeleton for regions (see Skeleton)",
    widths: WIDTHS,
    // Scaffolding: the card and bars belong to `skeleton`.
    render: () => (
      <div className="grid w-full min-w-0 gap-2 rounded-panel border border-border-default bg-bg-surface p-4">
        <div className="h-3 w-3/5 rounded-sm bg-skeleton-base" />
        <div className="h-3 rounded-sm bg-skeleton-base" />
        <div className="h-3 w-4/5 rounded-sm bg-skeleton-base" />
      </div>
    ),
  },
  {
    id: "button-busy-compact",
    label:
      "button: idle, busy (label kept, width unchanged), busy secondary, focused",
    mask: MASK,
    widths: [840],
    density: "compact",
    render: () => (
      <Wrap>
        <div className="flex flex-wrap items-start gap-4">
          <Btn primary label="Rotate credential" />
          <Btn primary loading label="Rotate credential" />
          <Btn loading label="Test connection" />
          <Btn primary loading target label="Rotate credential" />
        </div>
      </Wrap>
    ),
    interaction: "focus-visible",
  },
  {
    id: "determinate-compact",
    label: "determinate 0, 40, 100",
    mask: MASK,
    widths: [840],
    density: "compact",
    render: () => (
      <Wrap>
        <div className={stack}>
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            value={0}
            max={100}
            valueText="0 of 120 packages"
            announceCompletion={false}
          />
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            value={40}
            max={100}
            valueText="48 of 120 packages"
            announceCompletion={false}
          />
          <LoadingProgress
            label="Exporting SBOM for platform-team"
            status="complete"
            value={100}
            max={100}
            valueText="120 of 120 packages"
            completeLabel="SBOM export ready."
            resultHint="Find it in Activity."
            announceCompletion={false}
          />
        </div>
      </Wrap>
    ),
  },
  {
    id: "indeterminate-compact",
    label: "indeterminate (reduced motion: static half fill)",
    mask: MASK,
    widths: [840],
    density: "compact",
    render: () => (
      <Wrap>
        <div className={one}>
          <LoadingProgress
            variant="indeterminate"
            label="Re-scanning cached packages for platform-team"
            resultHint="Runs in the background. Results appear in Activity."
          />
        </div>
      </Wrap>
    ),
  },
  {
    id: "refresh-compact",
    label: "refresh: data stays, small spinner and timestamp",
    mask: MASK,
    widths: [840],
    density: "compact",
    render: () => (
      <Wrap>
        <RefreshIndicator
          refreshing
          updatedAt="2026-09-29T11:58:00Z"
          now={Date.parse("2026-09-29T12:00:00Z")}
        />
      </Wrap>
    ),
  },
  // Live states (no specimen cell): browser cases drive them with openState.
  {
    id: "live-spinners",
    label: "live: spinners rotating",
    visual: false,
    render: () => (
      <div className="flex items-center gap-6">
        <Spinner size={12} />
        <Spinner size={16} />
        <Spinner size={20} />
      </div>
    ),
  },
  {
    id: "live-button",
    label: "live: button busy toggle",
    visual: false,
    render: () => <LiveButton />,
  },
  {
    id: "live-refresh",
    label: "live: refresh toggle",
    visual: false,
    render: () => <LiveRefresh />,
  },
  {
    id: "live-progress",
    label: "live: determinate and indeterminate",
    visual: false,
    render: () => (
      <div className={stack}>
        <LoadingProgress
          label="Exporting SBOM for platform-team"
          value={40}
          max={100}
          valueText="48 of 120 packages"
          announceCompletion={false}
        />
        <LoadingProgress
          variant="indeterminate"
          label="Re-scanning cached packages for platform-team"
          resultHint="Runs in the background. Results appear in Activity."
        />
      </div>
    ),
  },
  {
    id: "live-long-label",
    label: "live: long label",
    visual: false,
    render: () => (
      <LoadingProgress
        label="Exporting the software bill of materials for every package cached by the platform-team tenant across all registries"
        value={40}
        max={100}
        valueText="48 of 120 packages"
        resultHint="Find it in Activity."
        announceCompletion={false}
      />
    ),
  },
]);
