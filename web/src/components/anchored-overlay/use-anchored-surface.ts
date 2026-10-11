import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type RefObject,
} from "react";

import { usePresentation } from "@/hooks";
import { cn } from "@/lib/utils";

import { useScopeAttributes } from "../overlay-stack";
import {
  anchoredCloseBehavior,
  focusReturnsFor,
  ownerMatchesWidth,
  ownerTakesSheet,
  ownerVariant,
} from "./anchored-overlay.close";
import {
  DEFAULT_TOKENS,
  isTriggerDetached,
  maxSurfaceWidth,
  naturalHeightOf,
  readPlacementTokens,
  resolvePlacement,
  type PlacementTokens,
} from "./anchored-overlay.placement";
import type {
  AnchoredCloseReason,
  AnchoredSidePreference,
  AnchoredSurfaceOptions,
  AnchoredSurfaceProps,
} from "./anchored-overlay.types";
import { surfaceMotion, surfaceVariants } from "./anchored-overlay.variants";

const TABBABLE =
  'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';

/** The tabbable after (or before) `from` in document order, outside every overlay root (ANO-10, tab). */
export function neighbourTabbable(
  from: Element,
  backwards: boolean,
): HTMLElement | null {
  const all = Array.from(document.querySelectorAll<HTMLElement>(TABBABLE));
  const usable = all.filter(
    (el) => !el.closest("[data-overlay-root],[inert],[hidden]"),
  );
  if (backwards) {
    const before = usable.filter(
      (el) =>
        !from.contains(el) &&
        !!(from.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_PRECEDING),
    );
    return before[before.length - 1] ?? null;
  }
  return (
    usable.find(
      (el) =>
        !from.contains(el) &&
        !!(from.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING),
    ) ?? null
  );
}

type Measured = {
  side: AnchoredSidePreference;
  maxHeight: number;
  minWidth: number;
  maxWidth: number;
};

const INITIAL: Measured = {
  side: "bottom",
  maxHeight: 0,
  minWidth: 0,
  maxWidth: 0,
};

/**
 * The single implementation of ANO-02 to ANO-22 for Radix parts owned elsewhere
 * (DropdownMenu.Content, Select.Content position="popper", Tooltip.Content) and for the compound.
 */
export function useAnchoredSurface(
  options: AnchoredSurfaceOptions,
): AnchoredSurfaceProps {
  const {
    owner,
    open,
    triggerRef,
    align = "start",
    itemCount,
    variant = ownerVariant[owner],
    side: preferredSide = "bottom",
  } = options;
  const matchTriggerWidth =
    options.matchTriggerWidth ?? ownerMatchesWidth(owner);
  const ownReason = useRef<AnchoredCloseReason | null>(null);
  const closeReasonRef: RefObject<AnchoredCloseReason | null> =
    options.closeReasonRef ?? ownReason;

  const [triggerEl, setTriggerEl] = useState<Element | null>(null);
  useLayoutEffect(() => {
    const el = triggerRef.current;
    setTriggerEl((prev) => (prev === el ? prev : el));
  }, [triggerRef, open]);

  const hookPresentation = usePresentation(triggerEl);
  const presentation = options.presentation ?? hookPresentation;
  const sheet = presentation === "sheet" && ownerTakesSheet(owner, itemCount);
  const scope = useScopeAttributes(triggerEl);

  const [contentEl, setContentEl] = useState<HTMLElement | null>(null);
  const contentRef = useRef<HTMLElement | null>(null);
  const setContent = useCallback((el: HTMLElement | null) => {
    contentRef.current = el;
    setContentEl(el);
  }, []);

  const [tokens, setTokens] = useState<PlacementTokens>(DEFAULT_TOKENS);
  const tokensRef = useRef(tokens);
  const [measured, setMeasured] = useState<Measured>(INITIAL);
  const [placed, setPlaced] = useState(false);

  const focusInside = useRef(false);
  const latest = useRef(options);
  useLayoutEffect(() => {
    latest.current = options;
  });

  const close = useCallback(
    (reason: AnchoredCloseReason) => {
      closeReasonRef.current = reason;
      latest.current.onClose?.(reason);
    },
    [closeReasonRef],
  );
  const closeRef = useRef(close);
  useLayoutEffect(() => {
    closeRef.current = close;
  });

  // Where focus is, kept current so a close by scroll or resize knows whether it was inside (ANO-10).
  useEffect(() => {
    if (!open || sheet) return;
    const surface = contentRef.current;
    focusInside.current =
      !!surface &&
      !!document.activeElement &&
      surface.contains(document.activeElement);
    const onFocusIn = (event: FocusEvent) => {
      const el = contentRef.current;
      focusInside.current =
        !!el && event.target instanceof Node && el.contains(event.target);
    };
    document.addEventListener("focusin", onFocusIn, true);
    return () => document.removeEventListener("focusin", onFocusIn, true);
  }, [open, sheet, contentEl]);

  // Tokens are read once per open (ANO-02); the reason is reset.
  useEffect(() => {
    if (!open) return;
    closeReasonRef.current = null;
    const next = readPlacementTokens();
    tokensRef.current = next;
    setTokens(next);
  }, [open, closeReasonRef]);

  // First placement (ANO-15): the Popper wrapper parks itself at translate(0, -200%) until placed.
  useEffect(() => {
    if (!contentEl) setPlaced(false);
  }, [contentEl]);
  useEffect(() => {
    if (!open || sheet || !contentEl) return;
    const wrapper = contentEl.closest<HTMLElement>(
      "[data-radix-popper-content-wrapper]",
    );
    if (!wrapper) {
      setPlaced(true);
      return;
    }
    const check = () => {
      if (!wrapper.style.transform.includes("-200%")) setPlaced(true);
    };
    check();
    const observer = new MutationObserver(check);
    observer.observe(wrapper, { attributes: true, attributeFilter: ["style"] });
    return () => observer.disconnect();
  }, [open, sheet, contentEl]);

  // Follow the trigger (ANO-08), close on detach (ANO-19) and by the close table.
  useEffect(() => {
    if (!open || sheet || !triggerEl) return;
    const behavior = anchoredCloseBehavior[owner];
    let frame: number | null = null;

    const update = () => {
      frame = null;
      if (isTriggerDetached(triggerEl)) {
        closeRef.current("detached");
        return;
      }
      const t = tokensRef.current;
      const rect = triggerEl.getBoundingClientRect();
      const html = document.documentElement;
      const vh = html.clientHeight || window.innerHeight;
      const vw = html.clientWidth || window.innerWidth;
      const natural = contentRef.current
        ? naturalHeightOf(contentRef.current) || null
        : null;
      const beside = preferredSide === "left" || preferredSide === "right";
      const p = resolvePlacement(
        {
          below: vh - rect.bottom - t.offset,
          above: rect.top - t.offset,
          natural,
          // A datetime surface is tall content that must not scroll: it goes to the side where it fits whole.
          flipMin:
            owner === "datetime" && natural !== null
              ? natural + t.margin
              : t.flipMin,
        },
        t,
        beside ? "bottom" : preferredSide,
      );
      const next: Measured = {
        side: beside ? preferredSide : p.side,
        // Beside the trigger the surface may use the viewport height less the margins.
        maxHeight: beside
          ? Math.max(t.minH, Math.floor(vh - 2 * t.margin))
          : p.maxHeight,
        minWidth:
          Math.round(
            Math.min(rect.width, maxSurfaceWidth(vw, t.margin)) * 100,
          ) / 100,
        maxWidth: maxSurfaceWidth(vw, t.margin),
      };
      setMeasured((prev) =>
        prev.side === next.side &&
        prev.maxHeight === next.maxHeight &&
        prev.minWidth === next.minWidth &&
        prev.maxWidth === next.maxWidth
          ? prev
          : next,
      );
    };
    const schedule = () => {
      if (frame === null) frame = requestAnimationFrame(update);
    };

    const onScroll = (event: Event) => {
      const target = event.target;
      const surface = contentRef.current;
      if (surface && target instanceof Node && surface.contains(target)) return;
      const isAncestor =
        target === document ||
        (target instanceof Node && target.contains(triggerEl));
      if (behavior.ancestorScroll === "close" && isAncestor) {
        closeRef.current("scroll");
        return;
      }
      schedule();
    };
    const onResize = () => {
      if (behavior.windowResize === "close") closeRef.current("resize");
      else schedule();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Tab") return;
      const surface = contentRef.current;
      const active = document.activeElement;
      const inside = !!surface && !!active && surface.contains(active);
      if (
        behavior.tab === "close-and-move" ||
        behavior.tab === "close-no-commit"
      ) {
        closeRef.current("tab");
        if (!inside) return;
        event.preventDefault();
        neighbourTabbable(triggerEl, event.shiftKey)?.focus({
          preventScroll: true,
        });
        return;
      }
      if (
        behavior.tab !== "move-inside" &&
        behavior.tab !== "focus-leaving-closes"
      ) {
        return;
      }
      // The surface is portaled, so document order does not reach it: bridge trigger and surface.
      const tabbables = surface
        ? Array.from(surface.querySelectorAll<HTMLElement>(TABBABLE))
        : [];
      if (!inside && active && triggerEl.contains(active) && !event.shiftKey) {
        const first = tabbables[0];
        if (!first) return;
        event.preventDefault();
        first.focus({ preventScroll: true });
      } else if (inside) {
        const at = active ? tabbables.indexOf(active as HTMLElement) : -1;
        if (!event.shiftKey && at === tabbables.length - 1) {
          event.preventDefault();
          neighbourTabbable(triggerEl, false)?.focus({ preventScroll: true });
        } else if (event.shiftKey && at <= 0) {
          event.preventDefault();
          (triggerEl as HTMLElement).focus?.({ preventScroll: true });
        }
      }
    };

    update();
    window.addEventListener("scroll", onScroll, {
      capture: true,
      passive: true,
    });
    window.addEventListener("resize", onResize);
    document.addEventListener("keydown", onKeyDown, true);
    const viewport = window.visualViewport;
    viewport?.addEventListener("resize", schedule);
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(schedule);
      observer.observe(triggerEl);
      if (contentEl) observer.observe(contentEl);
    }
    return () => {
      if (frame !== null) cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll, { capture: true });
      window.removeEventListener("resize", onResize);
      document.removeEventListener("keydown", onKeyDown, true);
      viewport?.removeEventListener("resize", schedule);
      observer?.disconnect();
    };
  }, [open, sheet, owner, triggerEl, contentEl, preferredSide]);

  // ANO-10: focus returns per close reason.
  const onCloseAutoFocus = useCallback(
    (event: Event) => {
      const reason = closeReasonRef.current;
      const inside = focusInside.current;
      closeReasonRef.current = null;
      focusInside.current = false;
      if (!focusReturnsFor(reason, inside)) {
        event.preventDefault();
        return;
      }
      latest.current.restoreFocus?.(event);
    },
    [closeReasonRef],
  );

  const style: Record<`--${string}`, string> = {};
  if (measured.maxHeight > 0) {
    style["--x-anchored-overlay-max-h"] = `${measured.maxHeight}px`;
  }
  if (measured.maxWidth > 0) {
    style["--x-anchored-overlay-max-w"] = `${measured.maxWidth}px`;
  }
  if (matchTriggerWidth && measured.minWidth > 0) {
    style["--x-anchored-overlay-min-w"] = `${measured.minWidth}px`;
  }

  return {
    side: measured.side,
    // The datetime surface sits a little further from its trigger (breathing room).
    sideOffset: owner === "datetime" ? tokens.offset * 2 : tokens.offset,
    align,
    collisionPadding: tokens.margin,
    avoidCollisions: true,
    hideWhenDetached: false,
    updatePositionStrategy: "optimized",
    className:
      owner === "tooltip"
        ? cn(surfaceMotion)
        : surfaceVariants({
            variant,
            presentation: sheet ? "sheet" : "popper",
            matchWidth: matchTriggerWidth,
          }),
    style,
    "data-variant": variant,
    onCloseAutoFocus,
    scope,
    hidden: !sheet && !placed,
    sheet,
    closeReasonRef,
    ref: setContent,
    close,
  };
}
