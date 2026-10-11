import type { CSSProperties, ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { Icon } from "../icon";
import {
  BasicScene,
  DialogScene,
  EdgesScene,
  ScaleScene,
  SqueezeScene,
} from "./anchored-overlay.demo";
import { surfaceVariants } from "./anchored-overlay.variants";

// The specimen states are static placement diagrams inside a bounded 150px box (x-prim2-mini): the trigger, the
// 4px gap marker and the open surface are absolutely positioned. They are re-drawn here with utilities; the surface
// wears the real skin classes. The live behavior (portal, flip, shift, scope, sheet) is proved by Vitest and by the
// browser cases against the real component (anchored-overlay.demo.tsx).

function Mini({
  children,
  edge,
  scope,
}: {
  children: ReactNode;
  edge?: boolean;
  scope?: "dark";
}) {
  return (
    <div
      data-theme={scope}
      className="relative h-[150px] w-full overflow-hidden rounded-panel border border-border-default bg-bg-canvas"
    >
      {edge ? (
        <div className="pointer-events-none absolute inset-2 rounded-sm border border-dashed border-border-strong" />
      ) : null}
      {children}
    </div>
  );
}

function Trigger({
  style,
  chevron,
  children,
  scoped,
}: {
  style: CSSProperties;
  chevron?: "chevron-down" | "chevron-up";
  children: ReactNode;
  scoped?: boolean;
}) {
  return (
    <span
      style={style}
      className={cn(
        "absolute flex h-[28px] items-center gap-1 rounded-control border border-border-strong bg-bg-surface px-2 text-small",
        scoped && "text-fg-default",
      )}
    >
      {children}
      {chevron ? <Icon name={chevron} size={12} /> : null}
    </span>
  );
}

function Gap({ style }: { style: CSSProperties }) {
  return <span style={style} className="absolute w-[2px] bg-brand" />;
}

function Panel({
  style,
  items,
}: {
  style: CSSProperties;
  items: readonly string[];
}) {
  return (
    <div
      style={style}
      className={cn(
        surfaceVariants({ variant: "list" }),
        "absolute grid w-[112px] gap-[2px] overflow-visible",
      )}
    >
      {items.map((item, index) => (
        <span
          key={item}
          className={cn(
            "block rounded-sm px-2 py-1",
            index === 0 && "bg-bg-subtle",
          )}
        >
          {item}
        </span>
      ))}
    </div>
  );
}

const actions = ["Edit upstream", "Copy URL", "Delete upstream"] as const;

export const states = defineStates([
  {
    id: "below-start",
    label: "below, start, 4px gap",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    render: () => (
      <Mini edge>
        <Trigger style={{ left: 24, top: 24 }} chevron="chevron-down">
          Actions
        </Trigger>
        <Gap style={{ left: 24, top: 52, height: 4 }} />
        <Panel style={{ left: 24, top: 56 }} items={actions} />
      </Mini>
    ),
  },
  {
    id: "below-end",
    label: "below, end (trailing edge)",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    render: () => (
      <Mini edge>
        <Trigger style={{ right: 24, top: 24 }} chevron="chevron-down">
          Actions
        </Trigger>
        <Gap style={{ right: 24, top: 52, height: 4 }} />
        <Panel style={{ right: 24, top: 56 }} items={actions} />
      </Mini>
    ),
  },
  {
    id: "flipped",
    label: "flipped: below under 200px",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    render: () => (
      <Mini edge>
        <Trigger style={{ left: 24, bottom: 16 }} chevron="chevron-up">
          Ecosystem
        </Trigger>
        <Gap style={{ left: 24, bottom: 44, height: 4 }} />
        <Panel
          style={{ left: 24, bottom: 48 }}
          items={["npm", "PyPI", "Maven"]}
        />
      </Mini>
    ),
  },
  {
    id: "shifted",
    label: "shifted: 8px from the edge",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    render: () => (
      <Mini edge>
        <Trigger style={{ right: 6, top: 24 }}>Cache states</Trigger>
        <Gap style={{ right: 60, top: 52, height: 4 }} />
        <Panel style={{ right: 8, top: 56 }} items={["Hit", "Miss", "Stale"]} />
      </Mini>
    ),
  },
  {
    id: "scope-dark",
    label: "theme from trigger scope",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    render: () => (
      <Mini scope="dark">
        <Trigger style={{ left: 24, top: 24 }} chevron="chevron-down" scoped>
          Actions
        </Trigger>
        <Panel
          style={{ left: 24, top: 56, color: "var(--fg-default)" }}
          items={actions}
        />
      </Mini>
    ),
  },
  {
    id: "sheet",
    label: "sheet under 480px",
    widths: [360, 840, 1280],
    render: () => (
      <Mini>
        <div className="absolute inset-0 bg-scrim" />
        <div className="absolute inset-x-0 bottom-0 grid gap-[2px] rounded-t-sheet border-t border-border-default bg-bg-raised p-2 text-small">
          <b>Ecosystem</b>
          <span className="block rounded-sm p-2">npm</span>
          <span className="block rounded-sm p-2">PyPI</span>
          <div className="flex justify-end gap-2 border-t border-border-default pt-1">
            {/* the specimen's .k-btn drawn as a span: 28px min height, 8px padding (its own rule wins over .k-btn) */}
            <span
              style={{ font: "500 14px/20px var(--font-sans)" }}
              className="box-border flex min-h-[28px] items-center justify-center gap-2 whitespace-nowrap rounded-sm border border-border-strong bg-bg-surface p-2 text-fg-default"
            >
              Cancel
            </span>
          </div>
        </div>
      </Mini>
    ),
  },
  // Live scenes: the real component in the harness, for the browser cases (no specimen cell to diff against).
  {
    id: "live-basic",
    label: "live: card, scopes and select",
    visual: false,
    render: () => <BasicScene />,
  },
  {
    id: "live-edges",
    label: "live: edge triggers",
    visual: false,
    render: () => <EdgesScene />,
  },
  {
    id: "live-squeeze",
    label: "live: squeezed popover",
    visual: false,
    render: () => <SqueezeScene />,
  },
  {
    id: "live-scale",
    label: "live: scaled preview frame",
    visual: false,
    render: () => <ScaleScene />,
  },
  {
    id: "live-dialog",
    label: "live: menu inside a dialog",
    visual: false,
    render: () => <DialogScene />,
  },
]);
