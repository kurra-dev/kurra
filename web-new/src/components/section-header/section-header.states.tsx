import { useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Chip } from "../chip-scoped-label";
import { Icon } from "../icon";
import {
  SectionHeader,
  SectionHeaderActions,
  SectionHeaderCount,
  SectionHeaderDescription,
  SectionHeaderHelp,
  SectionHeaderTitle,
  type SectionHeaderAction,
} from "./index";

const WIDTHS = [360, 840, 1280];
// mask: the specimen draws glyphs with its 16-unit stand-in sprite (see icon.states.tsx).
const MASK = ["svg.lucide"];
const noop = () => undefined;

// Scaffold: the specimen's bordered panel that hosts the header (owned by the page).
function Panel({
  children,
  className = "",
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={`w-full min-w-0 rounded-panel border border-border-default bg-bg-surface ${className}`}
    >
      {children}
    </div>
  );
}

const compare: SectionHeaderAction = {
  id: "compare",
  label: "Compare with Organization",
  onSelect: noop,
};
const reviewAll: SectionHeaderAction = {
  id: "review",
  label: "Review all",
  onSelect: noop,
};
const filter: SectionHeaderAction = {
  id: "filter",
  label: "Filter",
  leading: <Icon name="filter" size={16} />,
  onSelect: noop,
};
const exportList: SectionHeaderAction = {
  id: "export",
  label: "Export list",
  onSelect: noop,
};

const Collapsible = ({ open }: { open: boolean }) => (
  <Panel>
    <SectionHeader
      variant="strip"
      collapsible
      controls="advanced-caching"
      defaultOpen={open}
    >
      <SectionHeaderTitle level={3}>Advanced caching</SectionHeaderTitle>
    </SectionHeader>
    {/* Scaffold: the consumer-owned region, kept mounted (SCH-07); empty, so it adds no height. */}
    <div id="advanced-caching" hidden={!open} />
  </Panel>
);

function LiveCollapsible() {
  const [open, setOpen] = useState(true);
  return (
    <Panel>
      <SectionHeader
        variant="strip"
        collapsible
        controls="live-region"
        open={open}
        onOpenChange={setOpen}
      >
        <SectionHeaderTitle level={3}>Advanced caching</SectionHeaderTitle>
        <SectionHeaderCount value={3} />
      </SectionHeader>
      <div
        id="live-region"
        hidden={!open}
        className="p-4 text-body text-fg-muted"
      >
        Cache rules for this upstream.
      </div>
    </Panel>
  );
}

export const states = defineStates([
  {
    id: "plain",
    label: "plain (page section, 18/26)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel className="px-4 pb-4">
        <SectionHeader>
          <SectionHeaderTitle>Effective settings</SectionHeaderTitle>
          <SectionHeaderActions actions={[compare]} />
          <SectionHeaderDescription>
            Applies to tenant platform-team. Values inherited from the
            Organization are marked.
          </SectionHeaderDescription>
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "strip",
    label: "strip (panel header)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Needs review</SectionHeaderTitle>
          <SectionHeaderCount value={5} />
          <SectionHeaderActions
            actions={[reviewAll, filter]}
            overflow={[exportList]}
          />
        </SectionHeader>
        <div className="grid gap-2 p-4 text-body text-fg-muted">
          <div className="flex items-center gap-3 text-fg-default">
            {/* Scaffold row: a 16px mark stands in for the verdict glyph, which is masked anyway. */}
            <Icon name="warning" size={16} />
            <span className="font-mono tabular-nums">lodash-es 4.17.22</span>
            <span className="text-fg-muted">
              flagged by typosquat heuristic
            </span>
          </div>
        </div>
      </Panel>
    ),
  },
  {
    id: "collapsible-expanded",
    label: "collapsible, expanded",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Collapsible open />,
  },
  {
    id: "collapsible-collapsed",
    label: "collapsible, collapsed",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Collapsible open={false} />,
  },
  // The specimen's forced hover and focus classes (.x-page-ap, .x-page-fc) are overridden by its own
  // `.x-sch-tog{all:unset}`, so both reference cells show the resting look (see HANDOFFS, Spec feedback).
  // The real hover fill and focus ring are proven in e2e on the live-collapsible state.
  {
    id: "collapsible-hover",
    label: "collapsible, hover",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Collapsible open />,
  },
  {
    id: "collapsible-focus-visible",
    label: "collapsible, focus-visible",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Collapsible open />,
  },
  {
    id: "loading-count",
    label: "loading count",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>
            Recent verdict changes
          </SectionHeaderTitle>
          <SectionHeaderCount value={null} />
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "live-full",
    label: "live: help, scope chip, count and actions",
    visual: false,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Security advisories</SectionHeaderTitle>
          <SectionHeaderCount value={1204} />
          <SectionHeaderHelp
            aria-label="About security advisories"
            tooltip="Advisories matched against cached versions."
          />
          <SectionHeaderActions
            actions={[reviewAll, filter]}
            overflow={[exportList]}
          />
        </SectionHeader>
        <div className="p-4">
          <SectionHeader>
            <SectionHeaderTitle level={3}>Policies</SectionHeaderTitle>
            <SectionHeaderDescription>
              <Chip>platform-team</Chip> Applies to tenant platform-team.
            </SectionHeaderDescription>
          </SectionHeader>
        </div>
      </Panel>
    ),
  },
  {
    id: "live-collapsible",
    label: "live: collapsible header with a region",
    visual: false,
    render: () => <LiveCollapsible />,
  },
  {
    id: "live-strip",
    label: "live: strip with actions",
    visual: false,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Security advisories</SectionHeaderTitle>
          <SectionHeaderCount value={1204} />
          <SectionHeaderActions
            actions={[reviewAll, filter]}
            overflow={[exportList]}
          />
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "live-strip-loading",
    label: "live: strip with a loading count",
    visual: false,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Security advisories</SectionHeaderTitle>
          <SectionHeaderCount value={null} />
          <SectionHeaderActions
            actions={[reviewAll, filter]}
            overflow={[exportList]}
          />
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "live-plain",
    label: "live: plain with actions and description",
    visual: false,
    render: () => (
      <Panel className="px-4 pb-4">
        <SectionHeader>
          <SectionHeaderTitle>Effective settings</SectionHeaderTitle>
          <SectionHeaderActions actions={[compare]} />
          <SectionHeaderDescription>
            Applies to tenant platform-team. Values inherited from the
            Organization are marked.
          </SectionHeaderDescription>
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "live-long",
    label: "live: long title and long description",
    visual: false,
    render: () => (
      <Panel className="px-4 pb-4">
        <SectionHeader>
          <SectionHeaderTitle>
            Effective settings inherited from the Organization and overridden by
            tenant platform-team across every registry ecosystem
          </SectionHeaderTitle>
          <SectionHeaderCount value={12} />
          <SectionHeaderDescription>
            Applies to tenant platform-team. Values inherited from the
            Organization are marked with a scope chip, and a value that the
            tenant overrides shows the inherited value beside it so the way back
            is always visible without opening another page.
          </SectionHeaderDescription>
        </SectionHeader>
      </Panel>
    ),
  },
  {
    id: "live-nested",
    label: "live: nested collapsible sections",
    visual: false,
    render: () => (
      <Panel>
        <SectionHeader variant="strip" collapsible controls="outer-region">
          <SectionHeaderTitle level={3}>Members</SectionHeaderTitle>
        </SectionHeader>
        <div id="outer-region">
          <SectionHeader variant="strip" collapsible controls="inner-region">
            <SectionHeaderTitle level={3}>Tokens</SectionHeaderTitle>
          </SectionHeader>
          <div id="inner-region" />
        </div>
      </Panel>
    ),
  },
  {
    id: "live-scroll",
    label: "live: long panel",
    visual: false,
    render: () => (
      <Panel>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Policies</SectionHeaderTitle>
        </SectionHeader>
        <div className="h-[1600px]" />
      </Panel>
    ),
  },
]);
