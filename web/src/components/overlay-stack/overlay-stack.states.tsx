import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";

// The specimen states are static diagrams (x-prim2-* scaffolding). They are re-drawn here with utilities;
// the live demo below them in the specimen is proved by Vitest and the browser cases instead.

const ladder: { name: string; value: string; tip?: boolean }[] = [
  { name: "--z-tooltip", value: "700", tip: true },
  { name: "--z-toast", value: "600" },
  { name: "--z-dialog-menu", value: "430" },
  { name: "--z-dialog", value: "420" },
  { name: "--z-drawer", value: "410" },
  { name: "--z-scrim", value: "400" },
  { name: "--z-menu", value: "300" },
  { name: "--z-sidebar / --z-topbar", value: "210 / 200", tip: true },
  { name: "--z-sticky / --z-base", value: "100 / 0", tip: true },
];

// Stand-in for the Kbd chip: the specimen's `.k-kbd` (5px padding), not the Kbd component's key registry.
function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex h-kbd items-center rounded-sm border border-border-default bg-bg-subtle px-[5px] text-kbd text-fg-subtle">
      {children}
    </span>
  );
}

function Step({ n, children }: { n: number; children: ReactNode }) {
  return (
    <>
      <Chip>Esc</Chip>
      <span>
        {n} <b className="font-medium text-fg-default">{children}</b>
      </span>
    </>
  );
}

function Bars({ shifted }: { shifted?: boolean }) {
  const bar = `m-2 h-4 bg-bg-subtle ${shifted ? "ms-[16px]" : ""}`;
  return (
    <>
      <div className={bar} />
      <div className={bar} />
    </>
  );
}

const box =
  "overflow-hidden rounded-panel border border-border-default bg-bg-surface text-small text-fg-muted";

export const states = defineStates([
  {
    id: "layer-scale",
    label: "layer scale (live in the demo below)",
    widths: [360, 840, 1280],
    render: () => (
      <ol className="m-0 grid w-full list-none gap-[2px] p-0 text-mono-small">
        {ladder.map((l) => (
          <li
            key={l.name}
            className={`flex justify-between gap-2 rounded-sm border border-transparent px-2 py-[2px] ${l.tip ? "text-fg-muted" : "text-fg-subtle"}`}
          >
            <span>{l.name}</span>
            <span>{l.value}</span>
          </li>
        ))}
      </ol>
    ),
  },
  {
    id: "escape-order",
    label: "Escape order (one press, one close)",
    widths: [360, 840, 1280],
    render: () => (
      <>
        <div className="flex w-full flex-wrap items-center gap-2 text-small text-fg-muted">
          <Step n={1}>Tooltip</Step>
          <Step n={2}>Menu</Step>
          <Step n={3}>Widget cancel</Step>
          <Step n={4}>Dialog</Step>
        </div>
        <p className="m-0 text-small text-fg-muted">
          Anchored overlay or Tooltip first, then a focused widget with pending
          state, then the topmost modal.
        </p>
      </>
    ),
  },
  {
    id: "scroll-lock",
    label: "scroll lock, no layout shift",
    widths: [360, 840, 1280],
    render: () => (
      <div className="grid w-full grid-cols-[1fr_1fr] gap-3">
        <div className={box}>
          <Bars />
          <span className="px-2">gutter stable: 0px</span>
        </div>
        <div className={box}>
          <Bars shifted />
          <span className="px-2">gutter auto: jumps</span>
        </div>
      </div>
    ),
  },
]);
