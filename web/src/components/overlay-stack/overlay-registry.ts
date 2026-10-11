import {
  MAX_DEPTH,
  columnOf,
  isAnchoredClass,
  isDialogKind,
  isDrawerKind,
  isMenuClass,
  isModalKind,
  overlayOpenMatrix,
} from "./overlay-stack.matrix";
import type {
  OverlayKind,
  OverlayLayer,
  OverlayOpener,
  OverlayOpenerRow,
  OverlayPresentation,
  OverlayRefusal,
  OverlayRuleId,
} from "./overlay-stack.types";

export type OverlayEntry = {
  id: string;
  kind: OverlayKind;
  presentation: OverlayPresentation | undefined;
  modal: boolean;
  persistent: boolean;
  parentId: string | null;
  layer: OverlayLayer;
  opener: OverlayOpener;
  order: number;
  close: () => void;
  guard: ((event: KeyboardEvent) => void) | undefined;
};

export type OverlaySnapshot = {
  entries: readonly OverlayEntry[];
  /** Registered overlays, toasts excluded. */
  openCount: number;
  openModalCount: number;
  isModalOpen: boolean;
  /** Topmost counted entry (toasts excluded). */
  topmostId: string | null;
  topmostKind: OverlayKind | null;
  topmostModalId: string | null;
  /** True when a dialog-like modal (not a sheet) needs the provider scrim. */
  needsScrim: boolean;
};

export type RegisterRequest = {
  id: string;
  kind: OverlayKind;
  presentation: OverlayPresentation | undefined;
  parentId: string | null;
  opener: OverlayOpener;
  close: () => void;
  guard: ((event: KeyboardEvent) => void) | undefined;
  /** Second attempt after the opener chain closed: the matrix is skipped, the guards still apply. */
  afterHandoff?: boolean;
};

export type RegisterResult =
  | { status: "ok" }
  | { status: "refused"; refusal: OverlayRefusal }
  | { status: "handoff"; waitingOn: string };

type Claim = {
  id: string;
  container: () => Element | null;
  onEscape: () => void;
};

export const isModalEntry = (kind: OverlayKind, presentation?: string) =>
  isModalKind(kind) || (presentation === "sheet" && isMenuClass(kind));

/** Layer from kind and the registered opener chain, never from the trigger's DOM (OVS-03). */
export function layerFor(
  entries: readonly OverlayEntry[],
  kind: OverlayKind,
  parentId: string | null,
): OverlayLayer {
  if (kind === "tooltip") return "tooltip";
  if (kind === "toast") return "toast";
  if (isDrawerKind(kind)) return "drawer";
  if (isDialogKind(kind)) return "dialog";
  const byId = new Map(entries.map((e) => [e.id, e]));
  for (let p = parentId ? byId.get(parentId) : undefined; p;) {
    if (
      p.kind === "dialog" ||
      p.kind === "confirm" ||
      isDrawerKind(p.kind) ||
      (p.modal && p.presentation === "sheet")
    ) {
      return "dialog-menu";
    }
    p = p.parentId ? byId.get(p.parentId) : undefined;
  }
  return "menu";
}

/**
 * Explicit parent from the React tree, else inferred from the registry: a menu-class overlay
 * belongs to the topmost modal (a menu opened from a dialog); anything else to the topmost
 * non-transient entry (a dialog opened from a menu item or the palette).
 */
export function resolveParent(
  entries: readonly OverlayEntry[],
  contextParent: string | null,
  selfId: string | undefined,
  kind: OverlayKind,
): string | null {
  if (contextParent && entries.some((e) => e.id === contextParent)) {
    return contextParent;
  }
  const anchored = isMenuClass(kind);
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i]!;
    if (e.id === selfId || e.persistent || e.kind === "tooltip") continue;
    if (anchored && !e.modal) continue;
    return e.id;
  }
  return null;
}

function ruleFor(kind: OverlayKind): OverlayRuleId {
  if (kind === "dialog" || kind === "confirm") return "OVS-04";
  if (isDrawerKind(kind) || kind === "palette") return "OVS-05";
  return "OVS-17";
}

const refusal = (
  ruleId: OverlayRuleId,
  kind: OverlayKind,
  reason: string,
): OverlayRefusal => ({ ruleId, kind, reason: `${ruleId}: ${reason}` });

function describe(kind: OverlayKind): string {
  return kind === "field-popup" ? "field popup" : kind.replace(/-/g, " ");
}

/** The whole decision (matrix, then the global guards); pure over the registered entries. */
export function decideOpen(
  entries: readonly OverlayEntry[],
  req: Pick<
    RegisterRequest,
    "id" | "kind" | "parentId" | "afterHandoff" | "presentation"
  >,
): RegisterResult {
  const { kind } = req;
  const others = entries.filter((e) => e.id !== req.id);
  const counted = others.filter((e) => !e.persistent);
  const parent = req.parentId
    ? others.find((e) => e.id === req.parentId)
    : undefined;

  if (kind !== "toast" && counted.length >= MAX_DEPTH) {
    return {
      status: "refused",
      refusal: refusal(
        "OVS-17",
        kind,
        `the stack is ${MAX_DEPTH} deep, a ${describe(kind)} cannot open`,
      ),
    };
  }

  if (!req.afterHandoff) {
    const rowKey: OverlayOpenerRow = parent ? parent.kind : "page";
    const cell = overlayOpenMatrix[rowKey][columnOf(kind)];
    if (cell === "handoff" && parent) {
      return { status: "handoff", waitingOn: parent.id };
    }
    if (cell === "refuse" || cell === "n/a") {
      const from = parent ? describe(parent.kind) : "the page";
      return {
        status: "refused",
        refusal: refusal(
          ruleFor(kind),
          kind,
          `a ${describe(kind)} cannot open from ${parent ? `a ${from}` : from}`,
        ),
      };
    }
  }

  const dialogOpen = others.some((e) => isDialogKind(e.kind));
  const modalOpen = others.some((e) => e.modal);
  if ((kind === "dialog" || kind === "confirm") && dialogOpen) {
    return {
      status: "refused",
      refusal: refusal("OVS-04", kind, "a dialog cannot open from a dialog"),
    };
  }
  if (
    (kind === "drawer" || kind === "drawer-mobile-menu") &&
    others.some(
      (e) =>
        isDialogKind(e.kind) ||
        e.kind === "drawer" ||
        e.kind === "drawer-mobile-menu",
    )
  ) {
    return {
      status: "refused",
      refusal: refusal("OVS-05", kind, "a drawer cannot open from a modal"),
    };
  }
  if (kind === "palette" && modalOpen) {
    return {
      status: "refused",
      refusal: refusal("OVS-05", kind, "a palette cannot open over a modal"),
    };
  }
  return { status: "ok" };
}

function isDescendant(
  byId: Map<string, OverlayEntry>,
  entry: OverlayEntry,
  ancestorId: string,
): boolean {
  for (let p = entry.parentId; p;) {
    if (p === ancestorId) return true;
    p = byId.get(p)?.parentId ?? null;
  }
  return false;
}

export function createOverlayRegistry() {
  let entries: readonly OverlayEntry[] = [];
  let order = 0;
  const listeners = new Set<() => void>();
  const claims = new Map<string, Claim>();
  const noRestore = new Set<string>();

  const compute = (list: readonly OverlayEntry[]): OverlaySnapshot => {
    const counted = list.filter((e) => !e.persistent);
    const modals = counted.filter((e) => e.modal);
    const top = counted[counted.length - 1];
    return {
      entries: list,
      openCount: counted.length,
      openModalCount: modals.length,
      isModalOpen: modals.length > 0,
      topmostId: top?.id ?? null,
      topmostKind: top?.kind ?? null,
      topmostModalId: modals[modals.length - 1]?.id ?? null,
      needsScrim: modals.some(
        (e) => isModalKind(e.kind) && e.presentation !== "sheet",
      ),
    };
  };
  let snapshot = compute(entries);

  const commit = (next: readonly OverlayEntry[]) => {
    entries = next;
    snapshot = compute(next);
    listeners.forEach((l) => l());
  };

  const has = (id: string) => entries.some((e) => e.id === id);
  const get = (id: string) => entries.find((e) => e.id === id);

  /** Closes the entry's descendants first, top-down, then the entry; descendants never restore focus. */
  const closeTree = (id: string, restoreFocus = true) => {
    const target = get(id);
    if (!target) return;
    const byId = new Map(entries.map((e) => [e.id, e]));
    const below = entries
      .filter((e) => isDescendant(byId, e, id))
      .sort((a, b) => b.order - a.order);
    for (const e of below) {
      noRestore.add(e.id);
      e.close();
    }
    if (!restoreFocus) noRestore.add(id);
    target.close();
  };

  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    has,
    get,

    register(req: RegisterRequest): RegisterResult {
      const decision = decideOpen(entries, req);
      if (decision.status !== "ok") return decision;
      noRestore.delete(req.id);
      const modal = isModalEntry(req.kind, req.presentation);
      const entry: OverlayEntry = {
        id: req.id,
        kind: req.kind,
        presentation: req.presentation,
        modal,
        persistent: req.kind === "toast",
        parentId: req.parentId,
        layer: layerFor(entries, req.kind, req.parentId),
        opener: req.opener,
        order: ++order,
        close: req.close,
        guard: req.guard,
      };
      const rest = entries.filter((e) => e.id !== req.id);
      // ANO-20: one root-level anchored chain at a time.
      if (
        isMenuClass(req.kind) &&
        req.kind !== "submenu" &&
        !(req.parentId && isAnchoredClass(get(req.parentId)?.kind ?? "toast"))
      ) {
        const byId = new Map(rest.map((e) => [e.id, e]));
        const roots = rest.filter(
          (e) =>
            isMenuClass(e.kind) &&
            e.kind !== "submenu" &&
            e.id !== req.parentId &&
            !isDescendant(byId, entry, e.id),
        );
        for (const r of roots.sort((a, b) => b.order - a.order)) {
          closeTree(r.id);
        }
      }
      commit([...rest, entry]);
      return { status: "ok" };
    },

    unregister(id: string) {
      if (!has(id)) return;
      commit(entries.filter((e) => e.id !== id));
    },

    closeTree,

    closeAll({ restoreFocus = false }: { restoreFocus?: boolean } = {}) {
      const list = entries
        .filter((e) => !e.persistent)
        .sort((a, b) => b.order - a.order);
      for (const e of list) {
        if (!restoreFocus) noRestore.add(e.id);
        e.close();
      }
      return list.length;
    },

    /** True once per close when the entry's focus restore was suppressed. */
    consumeNoRestore(id: string) {
      return noRestore.delete(id);
    },

    addClaim(claim: Claim) {
      claims.set(claim.id, claim);
      return () => {
        claims.delete(claim.id);
      };
    },

    /** One Escape closes one overlay (OVS-08). Returns true when the event was consumed. */
    handleEscape(event: KeyboardEvent): boolean {
      if (event.key !== "Escape") return false;
      const closable = entries.filter((e) => !e.persistent);
      const hasClaim = claims.size > 0;
      if (closable.length === 0 && !hasClaim) return false;
      const consume = () => {
        event.preventDefault();
        event.stopPropagation();
        event.stopImmediatePropagation();
      };
      if (event.isComposing) {
        event.stopPropagation();
        return true;
      }
      if (event.repeat) {
        consume();
        return true;
      }
      const modals = closable.filter((e) => e.modal);
      const topModal = modals[modals.length - 1];
      const anchored = [...closable]
        .reverse()
        .find(
          (e) =>
            (isAnchoredClass(e.kind) || e.kind === "tooltip") &&
            !e.modal &&
            e.order > (topModal?.order ?? 0),
        );
      const active = document.activeElement;
      const claim = [...claims.values()].find((c) => {
        const el = c.container();
        return !!el && !!active && el.contains(active);
      });
      let chosen: OverlayEntry | undefined = anchored;
      if (!chosen && !claim) chosen = topModal;
      if (!chosen && !claim) return false;
      if (chosen) {
        const before = event.defaultPrevented;
        chosen.guard?.(event);
        const vetoed = !before && event.defaultPrevented;
        consume();
        if (!vetoed) closeTree(chosen.id);
      } else {
        consume();
        claim?.onEscape();
      }
      return true;
    },
  };
}

export type OverlayRegistry = ReturnType<typeof createOverlayRegistry>;
export type { OverlayRuleId };
