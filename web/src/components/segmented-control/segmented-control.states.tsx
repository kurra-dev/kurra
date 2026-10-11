import { useLayoutEffect, useRef, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { SegmentedControl } from "./index";

const WIDTHS = [360, 840, 1280];
// Glyph interiors differ from the specimen's stand-in sprite by design (CONTRIBUTING, masking).
const GLYPH_MASK = ["svg.lucide"];

const verdicts = [
  { value: "all", label: "All" },
  { value: "allowed", label: "Allowed" },
  { value: "quarantined", label: "Quarantined" },
  { value: "blocked", label: "Blocked" },
] as const;

const withCounts = [
  { ...verdicts[0], count: 128 },
  { ...verdicts[1], count: 110 },
  { ...verdicts[2], count: 12 },
  { ...verdicts[3], count: 6 },
] as const;

// Scaffolding: marks the second segment as the interaction target (options carry no data attributes).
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

export const states = defineStates([
  {
    id: "default-interactive",
    label: "default (interactive)",
    widths: WIDTHS,
    render: () => (
      <SegmentedControl
        aria-label="Filter by decision"
        options={[withCounts[0], withCounts[1], withCounts[2], withCounts[3]]}
      />
    ),
  },
  {
    id: "hover",
    label: "hover",
    widths: WIDTHS,
    interaction: "hover",
    render: () => (
      <Target>
        <SegmentedControl
          aria-label="Filter by decision"
          options={[verdicts[0], verdicts[1], verdicts[2], verdicts[3]]}
        />
      </Target>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    widths: WIDTHS,
    interaction: "focus",
    render: () => (
      <Target>
        <SegmentedControl
          aria-label="Filter by decision"
          options={[verdicts[0], verdicts[1], verdicts[2], verdicts[3]]}
        />
      </Target>
    ),
  },
  {
    id: "disabled-segment",
    label: "disabled segment",
    widths: WIDTHS,
    render: () => (
      <SegmentedControl
        aria-label="Usage measure"
        options={[
          { value: "requests", label: "Requests" },
          { value: "bytes", label: "Bytes served" },
          { value: "storage", label: "Storage", disabled: true },
        ]}
      />
    ),
  },
  {
    id: "icon-only-2-segments",
    label: "icon only, 2 segments",
    widths: WIDTHS,
    mask: GLYPH_MASK,
    render: () => (
      <SegmentedControl
        variant="icon"
        aria-label="View"
        options={[
          { value: "list", label: "List view", icon: <Icon name="menu" /> },
          { value: "grid", label: "Grid view", icon: <Icon name="package" /> },
        ]}
      />
    ),
  },
  {
    // The specimen draws this outside a .state cell: gallery and browser cases only.
    id: "five-segments-collapse",
    label: "5 segments: collapses to a Select under 480px",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <SegmentedControl
        aria-label="Period"
        defaultValue="24h"
        options={[
          { value: "1h", label: "1 hour" },
          { value: "24h", label: "24 hours" },
          { value: "7d", label: "7 days" },
          { value: "30d", label: "30 days" },
          { value: "custom", label: "Custom" },
        ]}
      />
    ),
  },
  {
    // Browser cases only: an unavailable segment with its reason tooltip.
    id: "unavailable-segment",
    label: "unavailable segment",
    visual: false,
    render: () => (
      <SegmentedControl
        aria-label="Usage measure"
        options={[
          { value: "requests", label: "Requests" },
          {
            value: "storage",
            label: "Storage",
            unavailable: { reason: "Requires usage:read" },
          },
          { value: "bytes", label: "Bytes served" },
        ]}
      />
    ),
  },
  {
    // Browser cases only (SEG-10, P5): the longest label with a 5-digit count.
    id: "extremes",
    label: "long labels with counts",
    visual: false,
    render: () => (
      <SegmentedControl
        aria-label="Ecosystem"
        options={[
          { value: "all", label: "All ecosystems", count: 12345 },
          { value: "npm", label: "npm and PyPI", count: 99999 },
        ]}
      />
    ),
  },
]);
