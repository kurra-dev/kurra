import { useEffect, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Icon } from "../icon";
import { StickyScope } from "../sticky-regions";
import { BulkBar, type BulkAction, type BulkSelection } from "./index";

// The table, its column header, rows and the frame are owned by `table` (not merged); they are re-drawn
// here with utilities as scaffolding, matching the specimen's .x-blk-tbl inside .x-page-frame.
// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide. The invisible idle spinner in a Button is not masked, so labels stay compared.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];
const ROWS = [
  ["lodash-es 4.17.22", "flagged by typosquat heuristic", "2h ago"],
  ["requests 2.32.9", "GHSA-9hjg-9r4m-mvj7 high", "5h ago"],
  ["left-pad 1.3.1", "unmaintained, no provenance", "1d ago"],
  ["serde 1.0.219", "new maintainer, scan pending", "1d ago"],
] as const;

const cell = "flex min-h-row items-center gap-3 px-3";
const checkbox = "m-0 size-4 shrink-0 accent-brand";

/** Harness scaffolding: the 300 ms spinner delay (LDG-01) hides it right after mount, so hold ready back. */
function Settled({ children, ms = 350 }: { children: ReactNode; ms?: number }) {
  useEffect(() => {
    const w = window as { __KURRA_READY__?: boolean };
    const original = Object.getOwnPropertyDescriptor(w, "__KURRA_READY__");
    let wanted = w.__KURRA_READY__ === true;
    let elapsed = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (wanted && elapsed ? true : undefined),
      set: (v: boolean) => {
        wanted = v;
      },
    });
    const timer = setTimeout(() => {
      elapsed = true;
    }, ms);
    return () => {
      clearTimeout(timer);
      delete (w as Record<string, unknown>)["__KURRA_READY__"];
      if (original) Object.defineProperty(w, "__KURRA_READY__", original);
    };
  }, [ms]);
  return (
    <>
      <style>{`[data-slot="spinner"] > svg { animation: none !important; }`}</style>
      {children}
    </>
  );
}

const noop = () => undefined;
const actions: [BulkAction, BulkAction] = [
  {
    id: "approve",
    label: "Approve",
    showCount: true,
    kind: "reversible",
    onSelect: noop,
  },
  { id: "block", label: "Block", kind: "destructive", onRequestConfirm: noop },
];
const overflow: BulkAction[] = [
  { id: "export", label: "Export list", kind: "reversible", onSelect: noop },
];

function Scene({
  width,
  caption,
  selection,
  selected,
  loadedCount = 25,
  busy = null,
}: {
  width: number;
  caption: string;
  selection: BulkSelection;
  selected: number;
  loadedCount?: number;
  busy?: string | null;
}) {
  const on = selected > 0;
  return (
    <div className="max-w-full min-w-0 overflow-x-auto">
      <p className="m-0 mb-1 text-fg-subtle [font:500_11px/16px_var(--font-mono)]">
        {caption}
      </p>
      <div
        className="@container/x-table shrink-0 rounded-panel border border-border-default bg-bg-surface"
        style={{ width }}
      >
        <StickyScope
          className={`relative flex flex-col rounded-panel bg-bg-surface ${width < 720 ? "min-h-[330px]" : "min-h-[230px] pb-2"}`}
        >
          {on ? null : (
            <div
              className={`${cell} rounded-t-panel border-b border-border-default bg-bg-subtle text-fg-muted [font:600_12px/16px_var(--font-sans)] @max-cq-md/x-table:hidden`}
            >
              <input
                type="checkbox"
                className={checkbox}
                aria-label="Select all on page"
              />
              <span>Version</span>
              <span className="flex-1">Reason</span>
              <span>Updated</span>
            </div>
          )}
          <BulkBar
            selection={selection}
            loadedCount={loadedCount}
            headerCheckbox={
              <input
                type="checkbox"
                className={checkbox}
                aria-label="Selection"
                defaultChecked
              />
            }
            selectAllLabel={(n) =>
              `Select all ${n.toLocaleString("en")} matching versions`
            }
            allMatchingLabel={(n) =>
              `All ${n.toLocaleString("en")} matching versions.`
            }
            onSelectAllMatching={noop}
            onClear={noop}
            busyActionId={busy}
            actions={actions}
            overflow={overflow}
            // In the bottom placement the table renders the bar after its body.
            className="@max-cq-md/x-table:order-last"
          />
          {ROWS.map(([name, why, age], i) => (
            <div
              key={name}
              className={`${cell} border-b border-border-default text-body text-fg-default ${i < selected ? "bg-brand-row shadow-[inset_2px_0_0_var(--brand)]" : ""}`}
            >
              <input
                type="checkbox"
                className={checkbox}
                aria-label={`Select ${name}`}
                defaultChecked={i < selected}
              />
              <Icon name="package" size={16} />
              <span className="whitespace-nowrap text-mono">{name}</span>
              <span className="min-w-0 flex-1 truncate text-fg-muted @max-cq-md/x-table:hidden">
                {why}
              </span>
              <span className="whitespace-nowrap text-fg-subtle text-small @max-cq-md/x-table:hidden">
                {age}
              </span>
            </div>
          ))}
        </StickyScope>
      </div>
    </div>
  );
}

const live = [
  "a",
  "b",
  "c",
  "d",
  "e",
  "f",
  "g",
  "h",
  "i",
  "j",
  "k",
  "l",
].flatMap((x) => ROWS.map(([name]) => `${name} ${x}`));

/** Browser-only scene for the Playwright cases: a scrolling table with real selection state. */
function LiveScene() {
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [note, setNote] = useState("");
  const toggle = (name: string) =>
    setPicked((prev) => {
      const next = new Set(prev);
      if (!next.delete(name)) next.add(name);
      return next;
    });
  const count = picked.size;
  return (
    <div className="grid gap-2">
      <input
        aria-label="Filter versions"
        value={note}
        onChange={(e) => setNote(e.target.value)}
        className="h-control rounded-control border border-border-strong bg-bg-surface px-pad text-input"
      />
      <div
        data-fixture="frame"
        className="@container/x-table"
        style={{ width: "100%" }}
      >
        <StickyScope
          data-fixture="scope"
          className="relative flex flex-col overflow-auto rounded-panel border border-border-default bg-bg-surface"
          style={{ height: 320 }}
        >
          {count > 0 ? null : (
            <div
              data-fixture="header"
              className={`${cell} border-b border-border-default bg-bg-subtle text-fg-muted [font:600_12px/16px_var(--font-sans)] @max-cq-md/x-table:hidden`}
            >
              <input
                type="checkbox"
                className={checkbox}
                aria-label="Select all on page"
                onChange={() => setPicked(new Set(live))}
              />
              <span>Version</span>
            </div>
          )}
          <BulkBar
            data-fixture="bar"
            selection={{ mode: "rows", count, matchingTotal: 1204 }}
            loadedCount={live.length}
            headerCheckbox={
              <input
                type="checkbox"
                className={checkbox}
                aria-label="Selection"
                checked
                onChange={() => setPicked(new Set())}
              />
            }
            selectAllLabel={(n) =>
              `Select all ${n.toLocaleString("en")} matching versions`
            }
            allMatchingLabel={(n) =>
              `All ${n.toLocaleString("en")} matching versions.`
            }
            onSelectAllMatching={noop}
            onClear={() => setPicked(new Set())}
            actions={actions}
            overflow={overflow}
            className="@max-cq-md/x-table:order-last"
          />
          {live.map((name) => (
            <label
              key={name}
              data-fixture="row"
              className={`${cell} border-b border-border-default text-body text-fg-default`}
            >
              <input
                type="checkbox"
                className={checkbox}
                checked={picked.has(name)}
                onChange={() => toggle(name)}
                aria-label={`Select ${name}`}
              />
              <span className="text-mono">{name}</span>
            </label>
          ))}
        </StickyScope>
      </div>
    </div>
  );
}

const some: BulkSelection = { mode: "rows", count: 2, matchingTotal: 1204 };
const page: BulkSelection = { mode: "rows", count: 25, matchingTotal: 1204 };
const all: BulkSelection = { mode: "all-matching", matchingTotal: 1204 };

export const states = defineStates([
  {
    id: "live",
    label: "live: select rows in a scrolling table",
    visual: false,
    render: () => <LiveScene />,
  },
  {
    id: "interactive-wide",
    label: "interactive: header replaced when rows are selected (wide 800px)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene
        width={800}
        caption="wide 800px (replaces header). Toggle the row checkboxes."
        selection={some}
        selected={2}
      />
    ),
  },
  {
    id: "none-selected",
    label: "none selected: header returns",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene
        width={800}
        caption="wide 800px"
        selection={{ mode: "rows", count: 0 }}
        selected={0}
      />
    ),
  },
  {
    id: "page-selected",
    label: "page selected: select all across pages offered",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene width={800} caption="wide 800px" selection={page} selected={4} />
    ),
  },
  {
    id: "all-matching",
    label: "all matching selected",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene width={800} caption="wide 800px" selection={all} selected={4} />
    ),
  },
  {
    id: "bottom",
    label: "bottom bar (under 720px): safe-area inset, floating",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene
        width={340}
        caption="narrow 340px (under 480: one action + overflow)"
        selection={some}
        selected={2}
      />
    ),
  },
  {
    id: "bottom-page",
    label: "bottom bar, page selected (second line)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Scene width={340} caption="narrow 340px" selection={page} selected={4} />
    ),
  },
  {
    id: "running",
    label: "action running",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Settled>
        <Scene
          width={800}
          caption="wide 800px"
          selection={some}
          selected={2}
          busy="approve"
        />
      </Settled>
    ),
  },
]);
