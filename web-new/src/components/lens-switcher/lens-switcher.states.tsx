import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { LensSwitcher } from "./index";
import type { LensId, LensOption } from "./lens-switcher.types";

// No 360: a state cell at 360 is a 328px `vp`, where the switcher is icon-only by design (LNS-07).
const WIDTHS = [840, 1280];
// Glyph interiors differ from the specimen's stand-in sprite by design (CONTRIBUTING, masking).
const GLYPH_MASK = ["svg.lucide"];

const three: readonly [LensOption, LensOption, LensOption] = [
  { id: "list" },
  { id: "table" },
  { id: "timeline" },
];

// Scaffolding: marks the second segment as the interaction target.
function Target({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    ref.current
      ?.querySelectorAll('[role="radio"]')[1]
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

function Controlled({
  initial,
  lenses = three,
}: {
  initial: LensId;
  lenses?: readonly [LensOption, LensOption, ...LensOption[]];
}) {
  const [value, setValue] = useState<LensId>(initial);
  return (
    <LensSwitcher lenses={lenses} value={value} onValueChange={setValue} />
  );
}

const VIEWS: Record<LensId, string[]> = {
  list: [
    "lodash-es 4.17.22 approved",
    "requests 2.32.9 quarantined",
    "Upstream npmjs added",
  ],
  table: ["Event, Verdict, When: 3 rows"],
  timeline: ["2h ago: lodash-es 4.17.22 approved", "5h ago: requests 2.32.9"],
};

// Scaffolding for the specimen's demo: the filter text survives every lens.
function Demo() {
  const [value, setValue] = useState<LensId>("list");
  return (
    <div className="grid w-full gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <LensSwitcher
          lenses={three}
          value={value}
          onValueChange={setValue}
          selectionCount={2}
          resultCount={VIEWS[value].length}
        />
        <span className="min-w-0 flex-1 text-small text-fg-muted">
          Activity, platform-team, last 7 days (filter kept across lenses)
        </span>
      </div>
      <ul className="m-0 grid list-none gap-1 p-0 text-body text-fg-default">
        {VIEWS[value].map((row) => (
          <li key={row}>{row}</li>
        ))}
      </ul>
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default (List selected)",
    widths: WIDTHS,
    mask: GLYPH_MASK,
    render: () => <Controlled initial="list" />,
  },
  {
    id: "hover",
    label: "hover",
    widths: WIDTHS,
    interaction: "hover",
    mask: GLYPH_MASK,
    render: () => (
      <Target>
        <Controlled initial="list" />
      </Target>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    widths: WIDTHS,
    // Roving tabindex: Tab reaches only the selected lens, so the ring on the second is programmatic.
    interaction: "focus",
    mask: GLYPH_MASK,
    render: () => (
      <Target>
        <Controlled initial="list" />
      </Target>
    ),
  },
  {
    id: "selected-timeline",
    label: "selected: Timeline",
    widths: WIDTHS,
    mask: GLYPH_MASK,
    render: () => <Controlled initial="timeline" />,
  },
  {
    id: "unavailable",
    label: "disabled segment",
    widths: WIDTHS,
    mask: GLYPH_MASK,
    render: () => (
      <Controlled
        initial="list"
        lenses={[
          { id: "list" },
          { id: "table" },
          {
            id: "timeline",
            unavailable: { reason: "Timeline needs a date range" },
          },
        ]}
      />
    ),
  },
  {
    id: "two-lenses",
    label: "two lenses",
    widths: WIDTHS,
    mask: GLYPH_MASK,
    render: () => (
      <Controlled initial="table" lenses={[{ id: "list" }, { id: "table" }]} />
    ),
  },
  {
    id: "demo",
    label: "Activity demo (interactive)",
    visual: false,
    render: () => <Demo />,
  },
]);
