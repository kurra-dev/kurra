import { useLayoutEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { EmptyState } from "./index";

// mask: the specimen draws the 48px glyph with its stand-in sprite; production uses lucide (see icon.states.tsx).
// The idle spinner svg inside the real Button is not painted, so only the glyph is masked.
const MASK = ['[data-slot="empty-state-icon"] > svg.lucide'];
const WIDTHS = [360, 840, 1280];
const common = { widths: WIDTHS, mask: MASK };

const noop = () => {};

// Scaffolding: the specimen grid stretches every cell to the tallest cell of its row, so the cell
// heights (from the reference capture sidecars) are reproduced as a min-height on the cell per stage width.
const ROW: Record<string, Record<number, number>> = {
  "first-use": { 360: 306, 840: 282, 1280: 302 },
  "primary-hover": { 360: 264, 840: 282, 1280: 302 },
  "no-results-focus": { 360: 264, 840: 282, 1280: 302 },
  "all-clear": { 360: 264, 840: 282, 1280: 302 },
  "no-permission": { 360: 270, 840: 302, 1280: 322 },
  locked: { 360: 282, 840: 302, 1280: 322 },
  inline: { 360: 174, 840: 174, 1280: 322 },
};

// Scaffolding: the visual target is the action button inside the component, which takes no arbitrary props.
function Target({
  id,
  target = false,
  children,
}: {
  id: string;
  target?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const stage = el.closest<HTMLElement>(".stage");
    const height = ROW[id]?.[stage?.offsetWidth ?? 0];
    const cell = el.closest<HTMLElement>(".state");
    if (height && cell) cell.style.minHeight = `${height}px`;
    if (target)
      el.querySelector('[data-slot="empty-state-action"] > *')?.setAttribute(
        "data-visual-target",
        "",
      );
  });
  return (
    <div ref={ref} className="grid w-full">
      {children}
    </div>
  );
}

export const states = defineStates([
  {
    id: "first-use",
    label: "first use",
    ...common,
    render: () => (
      <Target id="first-use">
        <EmptyState
          title="No upstreams yet"
          description="Add an upstream so kurra has somewhere to pull from."
          action={{ label: "Add upstream", onSelect: noop }}
          docsLink={{ href: "/docs/upstreams", label: "Read the docs" }}
        />
      </Target>
    ),
  },
  {
    id: "primary-hover",
    label: "primary hover",
    ...common,
    interaction: "hover",
    render: () => (
      <Target id="primary-hover" target>
        <EmptyState
          title="No tokens yet"
          description="Create a token so CI can pull through kurra."
          action={{ label: "Create token", onSelect: noop }}
        />
      </Target>
    ),
  },
  {
    id: "no-results-focus",
    label: "no results, focus",
    ...common,
    interaction: "focus-visible",
    render: () => (
      <Target id="no-results-focus" target>
        <EmptyState
          variant="no-results"
          title="No packages match these filters"
          description="Try a different search or clear the filters."
          action={{ label: "Clear filters", onSelect: noop }}
        />
      </Target>
    ),
  },
  {
    id: "all-clear",
    label: "all clear, no action",
    ...common,
    render: () => (
      <Target id="all-clear">
        <EmptyState
          variant="all-clear"
          title="Nothing to review"
          description="Quarantined packages that need a decision will appear here."
        />
      </Target>
    ),
  },
  {
    id: "no-permission",
    label: "no permission",
    ...common,
    render: () => (
      <Target id="no-permission">
        <EmptyState
          variant="no-permission"
          title="No upstreams yet"
          description="Ask an administrator for the `upstreams:write` permission to add one."
          action={{
            label: "Add upstream",
            onSelect: noop,
            unavailable: { reason: "Requires upstreams:write" },
          }}
        />
      </Target>
    ),
  },
  {
    id: "locked",
    label: "locked feature",
    ...common,
    render: () => (
      <Target id="locked">
        <EmptyState
          variant="locked"
          title="Custom roles need an enterprise license"
          description="Your license does not include custom roles. Built-in roles stay available."
          feature="Custom roles"
          licenseNeed="Enterprise"
          action={{ label: "Compare plans", href: "/plans" }}
        />
      </Target>
    ),
  },
  {
    id: "inline",
    label: "inline, small panel",
    ...common,
    render: () => (
      <Target id="inline">
        <EmptyState
          variant="all-clear"
          size="sm"
          title="No dependencies"
          description="This package has no declared dependencies."
        />
      </Target>
    ),
  },
]);
