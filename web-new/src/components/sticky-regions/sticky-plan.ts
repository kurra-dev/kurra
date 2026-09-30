// The budget contract (STK-01, STK-02, STK-05, STK-08). Pure: no DOM.

export type StickyKind =
  "top-bar" | "condensed-header" | "toolbar" | "column-header" | "bottom-bar";

export type StickyKindSpec = {
  readonly kind: StickyKind;
  readonly edge: "top" | "bottom";
  /** Order inside the top stack, 1 is topmost. */
  readonly stackIndex: number;
  /** Higher is dropped first; null means the budget never drops it. */
  readonly dropRank: number | null;
  /** Layout height below which the kind is released. */
  readonly minLayoutHeight: number;
  /** Released when the viewport is short. */
  readonly releasedWhenShort: boolean;
};

export const STICKY_CAP_PERCENT = 40 as const;
export const STICKY_SHORT_BELOW = 500 as const;
export const STICKY_KEYBOARD_RATIO = 0.75 as const;

export const STICKY_KINDS: readonly StickyKindSpec[] = [
  {
    kind: "top-bar",
    edge: "top",
    stackIndex: 1,
    dropRank: null,
    minLayoutHeight: 0,
    releasedWhenShort: false,
  },
  {
    kind: "condensed-header",
    edge: "top",
    stackIndex: 2,
    dropRank: 5,
    minLayoutHeight: 640,
    releasedWhenShort: true,
  },
  {
    kind: "toolbar",
    edge: "top",
    stackIndex: 3,
    dropRank: 4,
    minLayoutHeight: 0,
    releasedWhenShort: true,
  },
  {
    kind: "column-header",
    edge: "top",
    stackIndex: 4,
    dropRank: null,
    minLayoutHeight: 0,
    releasedWhenShort: true,
  },
  {
    kind: "bottom-bar",
    edge: "bottom",
    stackIndex: 5,
    dropRank: 3,
    minLayoutHeight: 0,
    releasedWhenShort: false,
  },
];

const SPEC = new Map(STICKY_KINDS.map((s) => [s.kind, s]));

export function stickyKindSpec(kind: StickyKind): StickyKindSpec {
  const spec = SPEC.get(kind);
  if (!spec) throw new Error(`Unknown sticky kind: ${String(kind)}`);
  return spec;
}

export type StickyMeasure = {
  kind: StickyKind;
  height: number;
  safeInset?: number;
};

export type StickyInput = {
  /** Layout viewport height in CSS px (svh based). */
  layoutHeight: number;
  /** visualViewport.height; equal to layoutHeight without a virtual keyboard. */
  visualHeight: number;
  regions: readonly StickyMeasure[];
  /** True while a text input, textarea or select has focus. */
  editableFocused: boolean;
};

export type StickyPlan = {
  budget: number;
  used: number;
  short: boolean;
  keyboardOpen: boolean;
  stuck: readonly StickyKind[];
  released: readonly StickyKind[];
  hidden: readonly StickyKind[];
  /** Only never-dropped regions remain and they still exceed the budget. */
  unresolved: boolean;
};

export type StickyBudget = Pick<
  StickyPlan,
  "budget" | "used" | "short" | "keyboardOpen" | "released"
>;

export function isShortViewport(layoutHeight: number): boolean {
  return layoutHeight < STICKY_SHORT_BELOW;
}

export function planStickyStack(input: StickyInput): StickyPlan {
  const { layoutHeight, visualHeight, editableFocused } = input;
  const budget = Math.floor((STICKY_CAP_PERCENT / 100) * visualHeight);
  const short = isShortViewport(layoutHeight);
  const keyboardOpen =
    editableFocused && visualHeight < STICKY_KEYBOARD_RATIO * layoutHeight;

  // Height per kind (several regions of one kind add up).
  const sizes = new Map<StickyKind, number>();
  for (const r of input.regions) {
    const own = r.height + (r.kind === "bottom-bar" ? (r.safeInset ?? 0) : 0);
    sizes.set(r.kind, (sizes.get(r.kind) ?? 0) + own);
  }

  const released: StickyKind[] = [];
  const hidden: StickyKind[] = [];
  const live = new Set(sizes.keys());

  for (const spec of STICKY_KINDS) {
    if (!live.has(spec.kind)) continue;
    if (
      (short && spec.releasedWhenShort) ||
      layoutHeight < spec.minLayoutHeight
    ) {
      released.push(spec.kind);
      live.delete(spec.kind);
    }
  }
  if (keyboardOpen && live.has("bottom-bar")) {
    hidden.push("bottom-bar");
    live.delete("bottom-bar");
  }

  const total = () => {
    let sum = 0;
    for (const k of live) sum += sizes.get(k) ?? 0;
    return sum;
  };

  const byDropRank = STICKY_KINDS.filter((s) => s.dropRank !== null).sort(
    (a, b) => (b.dropRank ?? 0) - (a.dropRank ?? 0),
  );
  for (const spec of byDropRank) {
    if (total() <= budget) break;
    if (!live.has(spec.kind)) continue;
    released.push(spec.kind);
    live.delete(spec.kind);
  }

  const used = total();
  return {
    budget,
    used,
    short,
    keyboardOpen,
    stuck: STICKY_KINDS.map((s) => s.kind).filter((k) => live.has(k)),
    released,
    hidden,
    unresolved: used > budget,
  };
}
