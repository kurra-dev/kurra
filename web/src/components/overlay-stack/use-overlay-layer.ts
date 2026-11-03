import {
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";

import {
  OverlayEntryContext,
  useOverlayRuntime,
} from "./overlay-stack-context";
import {
  isModalEntry,
  layerFor,
  resolveParent,
  type OverlayEntry,
} from "./overlay-registry";
import { overlayLayerClassName } from "./overlay-stack.matrix";
import {
  OverlayRefusalError,
  type OverlayKind,
  type OverlayLayer,
  type OverlayOpener,
  type OverlayPresentation,
  type OverlayRefusal,
} from "./overlay-stack.types";
import { focusChainOf, restoreFocus } from "./restore-focus";

export type UseOverlayLayerOptions = {
  kind: OverlayKind;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  presentation?: OverlayPresentation;
  opener?: OverlayOpener;
  /** Consumer guard, called by the escape router before closing; preventDefault() vetoes (OVS-08). */
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
};

export type OverlayLayerState = {
  /** Effective open: false while refused or while a handoff parent is still open. Pass to the Radix root. */
  readonly open: boolean;
  /** Pass to the Radix root; routes through the registry. */
  readonly onOpenChange: (open: boolean) => void;
  /** Registry id of this overlay (additive: scopes children through `OverlayEntryScope`). */
  readonly id: string;
  readonly layer: OverlayLayer;
  readonly layerClassName: string;
  readonly container: HTMLElement | null;
  readonly modal: boolean;
  readonly topmost: boolean;
  /** Modal beneath a higher modal; also rendered as `inert`. */
  readonly covered: boolean;
  readonly refusal: OverlayRefusal | null;
  /** Spread on the surface element. */
  readonly surfaceProps: {
    "data-overlay-kind": OverlayKind;
    "data-layer": OverlayLayer;
    inert?: true;
  };
  /** Pass to Radix `onCloseAutoFocus`; calls preventDefault() and restores per OVS-10. */
  readonly onCloseAutoFocus: (event: Event) => void;
};

export function useOverlayLayer(
  options: UseOverlayLayerOptions,
): OverlayLayerState {
  const { store, container } = useOverlayRuntime();
  const snap = useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );
  const id = useId();
  const contextParent = useContext(OverlayEntryContext);
  const { kind, open, onOpenChange, presentation, opener, onEscapeKeyDown } =
    options;

  const latest = useRef({
    onOpenChange,
    onEscapeKeyDown,
    opener,
    contextParent,
  });
  useLayoutEffect(() => {
    latest.current = { onOpenChange, onEscapeKeyDown, opener, contextParent };
  });

  const [refusal, setRefusal] = useState<OverlayRefusal | null>(null);
  const waitingOn = useRef<string | null>(null);
  const openerRef = useRef<OverlayOpener>({ element: null });
  const chainRef = useRef<Element[]>([]);

  const attempt = useCallback(
    (afterHandoff: boolean) => {
      const parentId = resolveParent(
        store.getSnapshot().entries,
        latest.current.contextParent,
        id,
        kind,
      );
      const res = store.register({
        id,
        kind,
        presentation,
        parentId,
        opener: openerRef.current,
        close: () => latest.current.onOpenChange(false),
        guard: (e) => latest.current.onEscapeKeyDown?.(e),
        afterHandoff,
      });
      if (res.status === "ok") {
        setRefusal(null);
      } else if (res.status === "handoff") {
        waitingOn.current = res.waitingOn;
        const parent = store.get(res.waitingOn);
        if (parent) {
          openerRef.current = parent.opener;
          chainRef.current = focusChainOf(parent.opener.element);
        }
        store.closeTree(res.waitingOn, false);
      } else {
        setRefusal(res.refusal);
        latest.current.onOpenChange(false);
        if (import.meta.env.DEV && kind !== "tooltip") {
          throw new OverlayRefusalError(res.refusal);
        }
      }
    },
    [store, id, kind, presentation],
  );
  const attemptRef = useRef(attempt);
  useLayoutEffect(() => {
    attemptRef.current = attempt;
  });

  useLayoutEffect(() => {
    if (!open) return;
    const active = document.activeElement;
    const captured: OverlayOpener = latest.current.opener ?? {
      element: active && active !== document.body ? active : null,
    };
    openerRef.current = captured;
    chainRef.current = focusChainOf(captured.element);
    attemptRef.current(false);
    return () => {
      waitingOn.current = null;
      store.unregister(id);
    };
  }, [open, kind, presentation, store, id]);

  // Handoff (OVS-18): retry once the opener chain has unregistered.
  useLayoutEffect(() => {
    const w = waitingOn.current;
    if (open && w && !store.has(w)) {
      waitingOn.current = null;
      attemptRef.current(true);
    }
  }, [snap, open, store]);

  const stableOnOpenChange = useCallback(
    (next: boolean) => latest.current.onOpenChange(next),
    [],
  );

  const onCloseAutoFocus = useCallback(
    (event: Event) => {
      event.preventDefault();
      if (store.consumeNoRestore(id)) return;
      const o = openerRef.current;
      const chain = chainRef.current;
      // Deferred past the content's unmount; nothing to restore into once the document itself is gone (a test torn down mid-close).
      setTimeout(() => {
        if (typeof document !== "undefined") restoreFocus(o, chain);
      }, 0);
    },
    [store, id],
  );

  const entry: OverlayEntry | undefined = snap.entries.find((e) => e.id === id);
  const parentId = entry
    ? entry.parentId
    : resolveParent(snap.entries, contextParent, id, kind);
  const layer = entry?.layer ?? layerFor(snap.entries, kind, parentId);
  const modal = entry?.modal ?? isModalEntry(kind, presentation);
  const covered = !!entry && entry.modal && snap.topmostModalId !== id;
  const topmost = modal ? snap.topmostModalId === id : snap.topmostId === id;

  return {
    open: open && !!entry,
    onOpenChange: stableOnOpenChange,
    id,
    layer,
    layerClassName: overlayLayerClassName[layer],
    container,
    modal,
    topmost,
    covered,
    refusal,
    surfaceProps: {
      "data-overlay-kind": kind,
      "data-layer": layer,
      ...(covered ? { inert: true as const } : {}),
    },
    onCloseAutoFocus,
  };
}
