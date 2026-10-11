import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
  type RefObject,
} from "react";

import { useOverlayRuntime } from "./overlay-stack-context";
import { isMenuClass } from "./overlay-stack.matrix";
import type { OverlayKind } from "./overlay-stack.types";

export type OverlayStackContext = {
  readonly isModalOpen: boolean;
  readonly openCount: number;
  readonly openModalCount: number;
  readonly topmostKind: OverlayKind | null;
  readonly container: HTMLElement | null;
  closeAll: (options?: { restoreFocus?: boolean }) => void;
};

function useSnapshot() {
  const { store } = useOverlayRuntime();
  return useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );
}

export function useOverlayStack(): OverlayStackContext {
  const { store, container } = useOverlayRuntime();
  const snap = useSnapshot();
  return useMemo(
    () => ({
      isModalOpen: snap.isModalOpen,
      openCount: snap.openCount,
      openModalCount: snap.openModalCount,
      topmostKind: snap.topmostKind,
      container,
      closeAll: (options) => {
        store.closeAll(options);
      },
    }),
    [snap, container, store],
  );
}

export const useIsModalOpen = (): boolean => useSnapshot().isModalOpen;
export const useOpenModalCount = (): number => useSnapshot().openModalCount;
export const useOverlayContainer = (): HTMLElement | null =>
  useOverlayRuntime().container;

/** A focused widget with uncommitted state claims one Escape (Combobox, Search field, Inline edit). */
export function useOverlayEscapeClaim(options: {
  active: boolean;
  containerRef: RefObject<Element | null>;
  onEscape: () => void;
}): void {
  const { store } = useOverlayRuntime();
  const id = useId();
  const { active, containerRef } = options;
  const onEscape = useRef(options.onEscape);
  useLayoutEffect(() => {
    onEscape.current = options.onEscape;
  });
  useEffect(() => {
    if (!active) return;
    return store.addClaim({
      id,
      container: () => containerRef.current,
      onEscape: () => onEscape.current(),
    });
  }, [active, store, id, containerRef]);
}

/** A bottom sheet footer reports its height; the provider writes `--overlay-bottom-inset` (OVS-14). */
export function useOverlayBottomInset(
  ref: RefObject<HTMLElement | null>,
  enabled = true,
): void {
  const { setBottomInset } = useOverlayRuntime();
  useLayoutEffect(() => {
    const el = ref.current;
    if (!enabled || !el) return;
    const read = () => setBottomInset(el.getBoundingClientRect().height);
    read();
    const observer = new ResizeObserver(read);
    observer.observe(el);
    return () => {
      observer.disconnect();
      setBottomInset(0);
    };
  }, [ref, enabled, setBottomInset]);
}

export type ShortcutIntent =
  "single-key" | "sequence" | "submit-chord" | "palette-chord";
export type ShortcutGateResult =
  "fire" | "suppress" | "close-overlays-then-fire";

const EDITABLE =
  'input,textarea,select,[contenteditable=""],[contenteditable="true"],[role="textbox"],[role="combobox"],[role="searchbox"]';

/** OVS-07: whether a global shortcut may fire right now. */
export function useShortcutGate(): (
  event: KeyboardEvent,
  intent: ShortcutIntent,
) => ShortcutGateResult {
  const { store } = useOverlayRuntime();
  return useMemo(
    () => (event, intent) => {
      const snap = store.getSnapshot();
      if (intent === "submit-chord") return "fire";
      if (intent === "palette-chord") {
        if (snap.isModalOpen) return "suppress";
        return snap.openCount > 0 ? "close-overlays-then-fire" : "fire";
      }
      if (snap.isModalOpen) return "suppress";
      const target = event.target;
      if (target instanceof Element && target.closest(EDITABLE)) {
        return "suppress";
      }
      const menuOwns = snap.entries.some(
        (e) => isMenuClass(e.kind) && e.kind !== "popover",
      );
      return menuOwns ? "suppress" : "fire";
    },
    [store],
  );
}
