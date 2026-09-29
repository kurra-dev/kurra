import { useEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Timeline, TimelineSkeletonRow, type TimelineEvent } from "./index";

const WIDTHS = [360, 840, 1280];
// Glyph interiors: the specimen sprite is a stand-in for lucide (sanctioned mask).
const MASK = ["svg.lucide"];

// Fixed clock so "12m ago", "Today" and "Yesterday" never depend on when the suite runs.
export const NOW = Date.parse("2026-09-29T11:14:00Z");
const mono = "font-mono tabular-nums";

export const specimenEvents: TimelineEvent[] = [
  {
    id: "1",
    time: "2026-09-29T11:02:00Z",
    actor: { kind: "person", name: "Ana Ruiz" },
    verb: "approved",
    object: "lodash-es 4.17.22",
    verdict: "allowed",
  },
  {
    id: "2",
    time: "2026-09-29T10:14:11Z",
    actor: { kind: "system", name: "kurra" },
    verb: "quarantined",
    object: "lodash-es 4.17.22",
    verdict: "quarantined",
    details: (
      <>
        Reason: typosquat heuristic. Digest{" "}
        <span className={mono}>sha256:9f2c41…e41a</span>
      </>
    ),
  },
  {
    id: "3",
    time: "2026-09-29T08:30:00Z",
    actor: { kind: "workload-identity", name: "ci-deploy" },
    verb: "pulled",
    object: "lodash-es 4.17.21",
    icon: "key",
    details: "Pulled through the npm upstream",
  },
  {
    id: "4",
    time: "2026-09-28T14:05:00Z",
    actor: { kind: "person", name: "Ana Ruiz" },
    verb: "blocked",
    object: "event-stream 3.3.6",
    verdict: "blocked",
  },
];

// The panel is a host owned by another component (panel); re-drawn with utilities as scaffolding.
function Panel({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="w-full min-w-0 rounded-panel border border-border-default bg-bg-surface">
      <div className="flex items-center justify-between gap-2 rounded-t-panel border-b border-border-default bg-bg-subtle px-4 py-2 text-body-strong text-fg-default">
        <span>{title}</span>
      </div>
      <div className="p-4">{children}</div>
    </div>
  );
}

// Scaffolding for two specimen frames a screenshot cannot reach: the `is-new` tint (the real flash is
// 200 ms and Playwright finishes animations) and the focus ring on the first Details button (the third event's is driven as hover).
function SpecimenFrames({ children }: { children: ReactNode }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const buttons = host.current?.querySelectorAll("button[aria-expanded]");
    (buttons?.[0] as HTMLElement | undefined)?.focus();
    buttons?.[1]?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={host} className="w-full min-w-0">
      <style>{`[data-slot="timeline-list"] > li:nth-child(2) > [data-slot="timeline-body"]{background:var(--flash-bg)}`}</style>
      {children}
    </div>
  );
}

const ARIA = "Verdict changes for lodash-es";

export const states = defineStates([
  {
    id: "default-expanded-new-focus",
    label: "default, expanded, new, focus",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () => (
      <Panel title="Activity for lodash-es">
        <SpecimenFrames>
          <Timeline
            aria-label={ARIA}
            events={specimenEvents}
            defaultExpanded={["2"]}
            now={NOW}
            hasMore
            onLoadMore={() => {}}
          />
        </SpecimenFrames>
      </Panel>
    ),
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    render: () => (
      <div className="w-full" aria-busy="true">
        <TimelineSkeletonRow />
      </div>
    ),
  },
  {
    id: "loading-full",
    label: "loading, three rows",
    visual: false,
    render: () => (
      <Timeline aria-label={ARIA} events={[]} status="loading" now={NOW} />
    ),
  },
  {
    id: "empty",
    label: "empty",
    visual: false,
    render: () => <Timeline aria-label={ARIA} events={[]} now={NOW} />,
  },
  {
    id: "error",
    label: "error",
    visual: false,
    render: () => (
      <Timeline
        aria-label={ARIA}
        events={[]}
        status="error"
        error={{ message: "Couldn't load activity", onRetry: () => {} }}
        now={NOW}
      />
    ),
  },
]);
