import {
  planStickyStack,
  stickyKindSpec,
  STICKY_SHORT_BELOW,
  type StickyKind,
  type StickyPlan,
} from "./sticky-plan";

export type RegionState = {
  released: boolean;
  hidden: boolean;
  /** Offset inside the scroller for a top-edge region. */
  top: number;
};

export type StickySnapshot = {
  plan: StickyPlan;
  regions: ReadonlyMap<string, RegionState>;
  /** Sum of stuck top-stack heights that overlap the scroller. */
  stackH: number;
  /** Height of the mounted, stuck bottom bar; 0 otherwise. */
  bottomH: number;
};

type Entry = {
  id: string;
  seq: number;
  kind: StickyKind;
  overlaps: boolean;
  height: number;
};

const EDITABLE_INPUT_BLOCKLIST = new Set([
  "checkbox",
  "radio",
  "button",
  "submit",
  "reset",
  "image",
  "file",
  "range",
  "color",
]);

export function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) {
    return true;
  }
  if (el instanceof HTMLInputElement) {
    return !EDITABLE_INPUT_BLOCKLIST.has(el.type);
  }
  return (
    el.isContentEditable === true ||
    el.closest('[contenteditable=""],[contenteditable="true"]') !== null
  );
}

const EMPTY_PLAN = planStickyStack({
  layoutHeight: 0,
  visualHeight: 0,
  regions: [],
  editableFocused: false,
});

export const EMPTY_SNAPSHOT: StickySnapshot = {
  plan: EMPTY_PLAN,
  regions: new Map(),
  stackH: 0,
  bottomH: 0,
};

function devError(key: string, message: string, seen: Set<string>) {
  if (!import.meta.env.DEV || seen.has(key)) return;
  seen.add(key);
  console.error(`[kurra] ${message}`);
}

/** Registry, viewport and plan for one StickyScope. Subscribable (useSyncExternalStore). */
export class StickyStore {
  scopeEl: HTMLElement | null = null;
  private entries = new Map<string, Entry>();
  private seq = 0;
  private editable = false;
  private listeners = new Set<() => void>();
  private seen = new Set<string>();
  private signature = "";
  private snapshot: StickySnapshot = EMPTY_SNAPSHOT;

  subscribe = (cb: () => void) => {
    this.listeners.add(cb);
    return () => {
      this.listeners.delete(cb);
    };
  };

  getSnapshot = () => this.snapshot;

  setScope(el: HTMLElement | null) {
    this.scopeEl = el;
  }

  register(id: string, kind: StickyKind, overlaps: boolean) {
    this.entries.set(id, { id, seq: this.seq++, kind, overlaps, height: 0 });
    this.update();
    return () => {
      this.entries.delete(id);
      this.update();
    };
  }

  setHeight(id: string, height: number) {
    const entry = this.entries.get(id);
    if (!entry || entry.height === height) return;
    entry.height = height;
    this.update();
  }

  /** Listen to the viewport and to focus; returns the detach function. */
  attach() {
    const onFocusIn = (e: FocusEvent) =>
      this.setEditable(isEditableTarget(e.target));
    const onFocusOut = () => this.setEditable(false);
    const onResize = () => this.update();
    const vv = window.visualViewport;
    window.addEventListener("resize", onResize);
    vv?.addEventListener("resize", onResize);
    document.addEventListener("focusin", onFocusIn);
    document.addEventListener("focusout", onFocusOut);
    this.editable = isEditableTarget(document.activeElement);
    this.update();
    return () => {
      window.removeEventListener("resize", onResize);
      vv?.removeEventListener("resize", onResize);
      document.removeEventListener("focusin", onFocusIn);
      document.removeEventListener("focusout", onFocusOut);
    };
  }

  private setEditable(value: boolean) {
    if (this.editable === value) return;
    this.editable = value;
    this.update();
  }

  private update() {
    const layoutRaw = window.innerHeight;
    const forcedShort = !!this.scopeEl?.closest("[data-short]");
    const layoutHeight = forcedShort
      ? Math.min(layoutRaw, STICKY_SHORT_BELOW - 1)
      : layoutRaw;
    const visualHeight = window.visualViewport?.height ?? layoutRaw;

    const ordered = [...this.entries.values()].sort((a, b) => a.seq - b.seq);
    const duplicates = new Set<string>();
    let bottomSeen = false;
    for (const e of ordered) {
      if (e.kind !== "bottom-bar") continue;
      if (bottomSeen) {
        duplicates.add(e.id);
        devError(
          "second-bottom-bar",
          "Only one bottom-bar sticky region may be mounted at a time (STK-05); the second is released.",
          this.seen,
        );
      }
      bottomSeen = true;
    }
    const counted = ordered.filter((e) => !duplicates.has(e.id));

    const plan = planStickyStack({
      layoutHeight,
      visualHeight,
      regions: counted.map((e) => ({ kind: e.kind, height: e.height })),
      editableFocused: this.editable,
    });
    if (plan.unresolved) {
      devError(
        "unresolved",
        "Sticky regions exceed the 40 percent budget and none can be released (STK-01).",
        this.seen,
      );
    }

    const regions = new Map<string, RegionState>();
    for (const e of duplicates) {
      regions.set(e, { released: true, hidden: false, top: 0 });
    }
    const stackOrder = [...counted]
      .filter((e) => stickyKindSpec(e.kind).edge === "top")
      .sort(
        (a, b) =>
          stickyKindSpec(a.kind).stackIndex -
            stickyKindSpec(b.kind).stackIndex || a.seq - b.seq,
      );
    let offset = 0;
    for (const e of stackOrder) {
      const released = plan.released.includes(e.kind);
      regions.set(e.id, { released, hidden: false, top: offset });
      if (!released && e.overlaps) offset += e.height;
    }
    let bottomH = 0;
    for (const e of counted) {
      if (stickyKindSpec(e.kind).edge !== "bottom") continue;
      const released = plan.released.includes(e.kind);
      const hidden = plan.hidden.includes(e.kind);
      regions.set(e.id, { released, hidden, top: 0 });
      if (!released && !hidden) bottomH = e.height;
    }

    const stackH = offset;
    const signature = JSON.stringify([plan, [...regions], stackH, bottomH]);
    if (signature === this.signature) return;
    this.signature = signature;
    this.snapshot = { plan, regions, stackH, bottomH };
    this.listeners.forEach((l) => l());
  }
}
