import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { defineStates } from "@/gallery/types";

import { Badge, BadgeGroup } from "./index";

// mask: the specimen's lock glyph is a stand-in sprite; production uses lucide. See icon.states.tsx.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding owned by other components: the row line (list row), the "+2" count badge, the Panel header strip.
const rowline =
  "flex min-h-9 w-fit max-w-full flex-wrap items-center gap-2 rounded-panel border border-border-default bg-bg-surface px-3 text-mono text-fg-default";
// Local stand-in for count-badge (not merged yet) and its popover trigger.
const more =
  "inline-flex h-6 min-w-6 items-center justify-center rounded-pill bg-bg-subtle px-[6px] [font:500_12px/16px_var(--font-sans)] text-fg-muted tabular-nums";
const strip =
  "flex min-h-10 w-fit max-w-full items-center gap-2 rounded-panel border border-border-default bg-bg-subtle px-3 text-body-strong text-fg-default";

export const states = defineStates([
  {
    id: "neutral",
    label: "neutral",
    widths: WIDTHS,
    render: () => <Badge>Mirror</Badge>,
  },
  {
    id: "neutral-published",
    label: "neutral, published kind",
    widths: WIDTHS,
    render: () => <Badge>Published</Badge>,
  },
  {
    id: "outline",
    label: "outline",
    widths: WIDTHS,
    render: () => <Badge variant="outline">Default</Badge>,
  },
  {
    id: "glyph",
    label: "with 12px glyph",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Badge leading={<Icon name="lock" size={12} />}>Enterprise</Badge>
    ),
  },
  {
    id: "row",
    label: 'in a row after the name (assistive tech reads "npmjs, Mirror")',
    widths: WIDTHS,
    render: () => (
      <div className={rowline}>
        <span>npmjs</span>
        <BadgeGroup
          className="contents"
          overflow={
            <span role="img" aria-label="2 more" className={more}>
              +2
            </span>
          }
        >
          <Badge>Mirror</Badge>
          <Badge>Default</Badge>
          <Badge>Beta</Badge>
          <Badge>Enterprise</Badge>
        </BadgeGroup>
      </div>
    ),
  },
  {
    id: "strip",
    label: "on a subtle strip: use outline so the fill does not vanish",
    widths: WIDTHS,
    render: () => (
      <div className={strip}>
        Members <Badge variant="outline">Owner</Badge>
      </div>
    ),
  },
  {
    // Badge shows its skeleton only after 300 ms, so the capture draws the skeleton box directly.
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    render: () => <Skeleton className="h-5 w-12 rounded-sm" />,
  },
  {
    id: "loading-live",
    label: "loading, live Badge",
    visual: false,
    render: () => <Badge loading>Mirror</Badge>,
  },
  {
    id: "subtle-host",
    label: "on a data-surface subtle host",
    visual: false,
    render: () => (
      <div className="grid gap-2">
        <div data-surface="subtle" className="w-fit bg-bg-subtle p-2">
          <Badge>Owner</Badge>
        </div>
        <div className="w-fit bg-bg-surface p-2">
          <Badge>Owner</Badge>
        </div>
      </div>
    ),
  },
  {
    id: "long-text",
    label: "long text, no truncation",
    visual: false,
    render: () => (
      <div className="w-32 min-w-0">
        <Badge>Enterprise plan</Badge>
      </div>
    ),
  },
  {
    id: "not-interactive",
    label: "not interactive: no hover or focus",
    widths: WIDTHS,
    render: () => <Badge>Auditor</Badge>,
  },
]);
