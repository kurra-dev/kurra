import { Portal } from "@radix-ui/react-portal";
import {
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type ReactNode,
} from "react";

import { createOverlayRegistry } from "./overlay-registry";
import { useScopeAttributes } from "./overlay-scope";
import {
  OverlayRuntimeContext,
  type OverlayRuntime,
} from "./overlay-stack-context";
import type { ScopeAttributes } from "./overlay-stack.types";

export type OverlayStackProps = {
  children: ReactNode;
  /** Committed route pathname; a change closes every non-persistent overlay top-down (OVS-16). */
  pathname: string;
  scope?: ScopeAttributes;
  inertTargets?: () => readonly HTMLElement[];
  routeFocusTarget?: () => HTMLElement | null;
};

const rootClass = "fixed inset-0 z-menu pointer-events-none @container/vp";
const scrimClass =
  "absolute inset-0 z-scrim bg-scrim pointer-events-auto transition-opacity duration-slow ease-out starting:opacity-0";

function lockScroll(): () => void {
  const html = document.documentElement;
  const body = document.body;
  const prevOverflow = html.style.overflow;
  const prevPadding = body.style.paddingRight;
  const scrollbar =
    html.clientWidth > 0
      ? Math.max(0, window.innerWidth - html.clientWidth)
      : 0;
  const stable =
    typeof CSS !== "undefined" &&
    typeof CSS.supports === "function" &&
    CSS.supports("scrollbar-gutter", "stable") &&
    getComputedStyle(html)
      .getPropertyValue("scrollbar-gutter")
      .includes("stable");
  html.style.overflow = "hidden";
  body.setAttribute("data-scroll-locked", "1");
  if (!stable && scrollbar > 0) {
    const base = parseFloat(getComputedStyle(body).paddingRight) || 0;
    body.style.paddingRight = `${base + scrollbar}px`;
  }
  return () => {
    html.style.overflow = prevOverflow;
    body.style.paddingRight = prevPadding;
    body.removeAttribute("data-scroll-locked");
  };
}

export function OverlayStack({
  children,
  pathname,
  scope,
  inertTargets,
  routeFocusTarget,
}: OverlayStackProps) {
  const [store] = useState(createOverlayRegistry);
  const [root, setRoot] = useState<HTMLDivElement | null>(null);
  const [bottomInset, setBottomInset] = useState(0);
  const ownScope = useScopeAttributes(
    typeof document === "undefined" ? null : document.documentElement,
  );
  const attrs = scope ?? ownScope;
  const snap = useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );

  // OVS-01: a provider nested inside another throws in dev.
  const nested = useContext(OverlayRuntimeContext) !== null;
  useLayoutEffect(() => {
    if (nested && import.meta.env.DEV) {
      throw new Error("OVS-01: only one OverlayStack may be mounted");
    }
  }, [nested]);

  // OVS-08: one keydown listener on window, capture phase.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      store.handleEscape(event);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [store]);

  // OVS-11 and OVS-20: recomputed from the registry on every change.
  const inert = useRef(new Set<HTMLElement>());
  const targets = useRef(inertTargets);
  useLayoutEffect(() => {
    targets.current = inertTargets;
  });
  useLayoutEffect(() => {
    const want = new Set<HTMLElement>();
    if (snap.isModalOpen && root) {
      const list = targets.current?.() ?? Array.from(document.body.children);
      for (const el of list) {
        if (el !== root && el instanceof HTMLElement) want.add(el);
      }
    }
    for (const el of inert.current) {
      if (!want.has(el)) {
        el.removeAttribute("inert");
        inert.current.delete(el);
      }
    }
    for (const el of want) {
      if (!inert.current.has(el) && !el.hasAttribute("inert")) {
        el.setAttribute("inert", "");
        inert.current.add(el);
      }
    }
  }, [snap, root]);
  useLayoutEffect(() => {
    const applied = inert.current;
    return () => {
      for (const el of applied) el.removeAttribute("inert");
      applied.clear();
    };
  }, []);

  // OVS-12: reference-counted through the registry (any modal registered).
  useLayoutEffect(() => {
    if (!snap.isModalOpen) return;
    return lockScroll();
  }, [snap.isModalOpen]);

  // OVS-16: a committed pathname change closes everything non-persistent, no focus restore.
  const lastPath = useRef(pathname);
  const focusTarget = useRef(routeFocusTarget);
  useLayoutEffect(() => {
    focusTarget.current = routeFocusTarget;
  });
  useEffect(() => {
    if (lastPath.current === pathname) return;
    lastPath.current = pathname;
    if (store.closeAll({ restoreFocus: false }) === 0) return;
    // The page is inert until the registry empties; retry for a few frames until focus lands.
    let frame = 0;
    let tries = 0;
    const focusTargetNow = () => {
      const target =
        focusTarget.current?.() ?? document.querySelector<HTMLElement>("h1");
      if (target) {
        if (!target.hasAttribute("tabindex")) {
          target.setAttribute("tabindex", "-1");
        }
        target.focus({ preventScroll: true });
        if (document.activeElement === target) return;
      }
      if (++tries < 30) frame = requestAnimationFrame(focusTargetNow);
    };
    frame = requestAnimationFrame(focusTargetNow);
    return () => cancelAnimationFrame(frame);
  }, [pathname, store]);

  const runtime = useMemo<OverlayRuntime>(
    () => ({ store, container: root, scope: attrs, setBottomInset }),
    [store, root, attrs],
  );

  return (
    <OverlayRuntimeContext.Provider value={runtime}>
      {children}
      <Portal asChild>
        <div
          ref={setRoot}
          data-slot="overlay-stack-root"
          data-overlay-root=""
          data-open-count={snap.openCount}
          data-topmost={snap.topmostKind ?? undefined}
          data-modal-open={snap.isModalOpen ? "true" : "false"}
          data-theme={attrs["data-theme"]}
          className={rootClass}
          style={
            { "--overlay-bottom-inset": `${bottomInset}px` } as CSSProperties
          }
        >
          {snap.needsScrim ? (
            <div
              data-slot="overlay-stack-scrim"
              data-state="open"
              className={scrimClass}
            />
          ) : null}
        </div>
      </Portal>
    </OverlayRuntimeContext.Provider>
  );
}
