import { createElement as h, type ReactNode } from "react";
import { createRoot } from "react-dom/client";

import { StickyRegion, StickyScope, type StickyKind } from "./index";

export type FixtureOptions = {
  kinds: StickyKind[];
  /** Mount a second bottom bar (STK-05). */
  secondBottom?: boolean;
  /** Focusable rows in the scrolling content. */
  rows?: number;
  /** Put a text input at the end of the content. */
  input?: boolean;
  /** Wrap the scope in a transformed ancestor (G-93). */
  trapped?: boolean;
};

const attr = (v: string): Record<string, string> => ({ "data-fixture": v });

const HEIGHT: Record<StickyKind, string> = {
  "top-bar": "h-12",
  "condensed-header": "h-12",
  toolbar: "h-12",
  "column-header": "h-9",
  "bottom-bar": "h-14",
};

function region(kind: StickyKind, key: string): ReactNode {
  return h(
    StickyRegion,
    {
      key,
      kind,
      ...attr(key),
      surface: kind === "column-header" ? "subtle" : "surface",
      className: `${HEIGHT[kind]} flex items-center px-3`,
    },
    key,
  );
}

/** Mounts a scroll container that fills the viewport (browser cases only). Returns unmount. */
export function mountStickyFixture(
  host: HTMLElement,
  opts: FixtureOptions,
): () => void {
  const rows = Array.from({ length: opts.rows ?? 40 }, (_, i) =>
    h(
      "button",
      {
        key: i,
        type: "button",
        className: "block h-9 w-full border-b border-border-default text-left",
      },
      `Row ${i}`,
    ),
  );
  const top = opts.kinds.filter((k) => k !== "bottom-bar");
  const bottom = opts.kinds.filter((k) => k === "bottom-bar");
  const scope = h(
    StickyScope,
    {
      ...attr("scope"),
      className: "overflow-y-auto bg-bg-surface",
      style: { height: "100%" },
    },
    ...top.map((k) => region(k, k)),
    ...rows,
    opts.input ? h("input", { key: "input", "aria-label": "Note" }) : null,
    ...bottom.map((k) => region(k, k)),
    opts.secondBottom ? region("bottom-bar", "bottom-bar-2") : null,
  );
  const tree = opts.trapped
    ? h("div", { style: { transform: "translateZ(0)", height: "100%" } }, scope)
    : scope;
  const root = createRoot(host);
  root.render(tree);
  return () => root.unmount();
}
