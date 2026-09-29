import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useState,
  useSyncExternalStore,
  type RefObject,
} from "react";

import { warnOnce } from "@/hooks";

import { StickyContext } from "./sticky-context";
import {
  stickyKindSpec,
  type StickyBudget,
  type StickyKind,
} from "./sticky-plan";
import {
  EMPTY_SNAPSHOT,
  StickyStore,
  type StickySnapshot,
} from "./sticky-store";

const NOOP_STORE = {
  subscribe: () => () => undefined,
  getSnapshot: (): StickySnapshot => EMPTY_SNAPSHOT,
};

export type StickyRegionOptions = {
  surface?: "surface" | "subtle";
  enabled?: boolean;
};

export type UseStickyRegionResult = {
  ref: (node: HTMLElement | null) => void;
  style: {
    position: "sticky" | "static";
    top?: string;
    bottom?: string;
    display?: "none";
  };
  props: {
    "data-slot": "sticky-region";
    "data-stuck"?: "";
    "data-surface"?: "subtle";
  };
  stuck: boolean;
  released: boolean;
};

function useSnapshot(store: StickyStore | null) {
  const source = store ?? NOOP_STORE;
  return useSyncExternalStore(
    source.subscribe,
    source.getSnapshot,
    source.getSnapshot,
  );
}

function readHeight(node: HTMLElement): number {
  return node.getBoundingClientRect().height;
}

/** Register the element's border-box height with the scope while `active`. */
function useRegistration(
  store: StickyStore | null,
  id: string,
  kind: StickyKind,
  node: HTMLElement | null,
  overlaps: boolean,
  active: boolean,
) {
  useEffect(() => {
    if (!store || !node || !active) return;
    const unregister = store.register(id, kind, overlaps);
    store.setHeight(id, readHeight(node));
    const ro = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      const box = entry?.borderBoxSize?.[0];
      store.setHeight(id, box ? box.blockSize : readHeight(node));
    });
    ro.observe(node);
    return () => {
      ro.disconnect();
      unregister();
    };
  }, [store, id, kind, node, overlaps, active]);
}

/** data-stuck: the region sits at its edge while the scroller is scrolled away from it (STK-07). */
function useStuck(
  store: StickyStore | null,
  node: HTMLElement | null,
  edge: "top" | "bottom",
  offset: number,
  active: boolean,
) {
  const [stuck, setStuck] = useState(false);
  useEffect(() => {
    const root = store?.scopeEl;
    if (!node || !root || !active) {
      setStuck(false);
      return;
    }
    let ratio = 1;
    const atEdge = () =>
      edge === "top"
        ? root.scrollTop > 0
        : root.scrollHeight - root.clientHeight - root.scrollTop > 0.5;
    const evaluate = () => setStuck(ratio < 1 && atEdge());
    const margin = `${offset + 1}px`;
    const io = new IntersectionObserver(
      (entries) => {
        const entry = entries[entries.length - 1];
        if (entry) ratio = entry.intersectionRatio;
        evaluate();
      },
      {
        root,
        rootMargin:
          edge === "top" ? `-${margin} 0px 0px 0px` : `0px 0px -${margin} 0px`,
        threshold: [1],
      },
    );
    io.observe(node);
    root.addEventListener("scroll", evaluate, { passive: true });
    return () => {
      io.disconnect();
      root.removeEventListener("scroll", evaluate);
    };
  }, [store, node, edge, offset, active]);
  return active && stuck;
}

const TRAPS = ["transform", "filter", "perspective", "backdropFilter"] as const;

/** Dev checks: a region inside a card (STK-04) or under a containing-block trap (G-93). */
function useDevChecks(node: HTMLElement | null) {
  useEffect(() => {
    if (!import.meta.env.DEV || !node) return;
    if (node.parentElement?.closest('[data-slot="card"]')) {
      warnOnce(
        "sticky-in-card",
        "A sticky region must not sit inside a card (STK-04).",
      );
    }
    for (let el = node.parentElement; el; el = el.parentElement) {
      const cs = getComputedStyle(el);
      const trapped =
        TRAPS.some((p) => cs[p] && cs[p] !== "none") ||
        cs.willChange.includes("transform") ||
        cs.contain.includes("paint");
      if (trapped) {
        console.error(
          "[kurra] A sticky region has an ancestor that traps position: sticky (transform, filter, perspective, backdrop-filter, contain: paint or will-change: transform) (G-93).",
        );
        break;
      }
    }
  }, [node]);
}

export function useStickyRegion(
  kind: StickyKind,
  options: StickyRegionOptions = {},
): UseStickyRegionResult {
  const { surface = "surface", enabled = true } = options;
  const store = useContext(StickyContext);
  const id = useId();
  const [node, setNode] = useState<HTMLElement | null>(null);
  const ref = useCallback((n: HTMLElement | null) => setNode(n), []);
  const spec = stickyKindSpec(kind);

  useEffect(() => {
    if (!store && enabled) {
      warnOnce(
        "sticky-outside-scope",
        "A sticky region rendered outside a StickyScope stays static.",
      );
    }
  }, [store, enabled]);

  const snap = useSnapshot(store);
  useRegistration(store, id, kind, node, true, enabled);
  const state = snap.regions.get(id);
  const released = !enabled || !store || !state || state.released;
  const hidden = !!state?.hidden;
  const active = !released && !hidden;
  const stuck = useStuck(store, node, spec.edge, state?.top ?? 0, active);
  useDevChecks(node);

  const style: UseStickyRegionResult["style"] = active
    ? spec.edge === "top"
      ? { position: "sticky", top: `${state.top}px` }
      : { position: "sticky", bottom: "0px" }
    : hidden
      ? { position: "static", display: "none" }
      : { position: "static" };

  const props = useMemo(
    () => ({
      "data-slot": "sticky-region" as const,
      ...(stuck ? { "data-stuck": "" as const } : {}),
      ...(surface === "subtle" ? { "data-surface": "subtle" as const } : {}),
    }),
    [stuck, surface],
  );

  return { ref, style, props, stuck, released: released || hidden };
}

/** Registers the height of an element the caller renders and positions itself (the top bar). */
export function useMeasureSticky(
  kind: StickyKind,
  ref: RefObject<HTMLElement | null>,
  options: { overlapsScroller?: boolean } = {},
): void {
  const { overlapsScroller = true } = options;
  const store = useContext(StickyContext);
  const id = useId();
  const [node, setNode] = useState<HTMLElement | null>(null);
  useEffect(() => {
    setNode(ref.current);
  }, [ref]);
  useRegistration(store, id, kind, node, overlapsScroller, true);
}

export function useStickyBudget(): StickyBudget {
  const store = useContext(StickyContext);
  const { plan } = useSnapshot(store);
  return {
    budget: plan.budget,
    used: plan.used,
    short: plan.short,
    keyboardOpen: plan.keyboardOpen,
    released: plan.released,
  };
}
