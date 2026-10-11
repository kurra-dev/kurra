/* eslint-disable lingui/no-unlocalized-strings -- the only strings are component names and warning labels for developer errors; the component has no copy */
import * as Popover from "@radix-ui/react-popover";
import { Slot } from "@radix-ui/react-slot";
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
} from "react";

import { useControllableState, useMergedRef, usePresentation } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  ModalLayerTrigger,
  OverlayEntryScope,
  useOverlayBottomInset,
  useOverlayLayer,
  useScopeAttributes,
} from "../overlay-stack";
import {
  ownerKind,
  ownerMatchesWidth,
  ownerPopup,
  ownerTakesSheet,
  ownerVariant,
} from "./anchored-overlay.close";
import {
  PopperCtx,
  RootCtx,
  useRoot,
  type EscapeGuard,
  type RootContext,
} from "./anchored-overlay-context";
import type {
  AnchoredCloseReason,
  AnchoredOverlayAnchorProps,
  AnchoredOverlayBodyProps,
  AnchoredOverlayCloseProps,
  AnchoredOverlayContext,
  AnchoredOverlayContentProps,
  AnchoredOverlayFooterProps,
  AnchoredOverlayHeaderProps,
  AnchoredOverlayProps,
  AnchoredOverlayTitleProps,
  AnchoredOverlayTriggerProps,
  AnchoredSidePreference,
} from "./anchored-overlay.types";
import {
  bodyClass,
  footerClass,
  headerClass,
  sheetFooterClass,
  sheetHeaderClass,
  surfaceVariants,
  titleClass,
} from "./anchored-overlay.variants";
import { useAnchoredSurface } from "./use-anchored-surface";

const ITEM =
  '[role="menuitem"]:not([aria-disabled="true"]),[role="menuitemradio"]:not([aria-disabled="true"]),[role="menuitemcheckbox"]:not([aria-disabled="true"]),[role="option"]:not([aria-disabled="true"])';
const SELECTED =
  '[role="option"][aria-selected="true"],[role="menuitemradio"][aria-checked="true"]';

/** A press on a toast or a tooltip is not outside the surface (OVS-13). */
function keepOpenOnTransient(event: Event) {
  const target = event.target;
  if (!(target instanceof Element)) return;
  const kind = target
    .closest("[data-overlay-kind]")
    ?.getAttribute("data-overlay-kind");
  if (kind === "toast" || kind === "tooltip") event.preventDefault();
}

export function AnchoredOverlay({
  owner,
  variant,
  open: openProp,
  defaultOpen,
  onOpenChange,
  align = "start",
  popup,
  matchTriggerWidth,
  itemCount,
  presentation: presentationProp,
  children,
}: AnchoredOverlayProps) {
  const [open, setOpen] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "AnchoredOverlay open",
  });
  const closeReasonRef = useRef<AnchoredCloseReason | null>(null);
  const measureRef = useRef<Element | null>(null);
  const triggerNode = useRef<Element | null>(null);
  const anchorNode = useRef<Element | null>(null);
  const guardRef = useRef<EscapeGuard>(undefined);
  const popLevelRef = useRef<(() => boolean) | undefined>(undefined);
  const [triggerEl, setTriggerEl] = useState<Element | null>(null);
  const [anchorEl, setAnchorEl] = useState<Element | null>(null);
  const [side, setSide] = useState<AnchoredSidePreference | null>(null);

  const setTrigger = useCallback((element: Element | null) => {
    triggerNode.current = element;
    measureRef.current = anchorNode.current ?? element;
    setTriggerEl(element);
  }, []);
  const setAnchor = useCallback((element: Element | null) => {
    anchorNode.current = element;
    measureRef.current = element ?? triggerNode.current;
    setAnchorEl(element);
  }, []);

  const measureEl = anchorEl ?? triggerEl;
  const hookPresentation = usePresentation(measureEl);
  const presentation: "popper" | "sheet" = ownerTakesSheet(owner, itemCount)
    ? (presentationProp ?? hookPresentation)
    : "popper";

  const commit = useCallback(
    (reason: AnchoredCloseReason) => {
      closeReasonRef.current = reason;
      setOpen(false);
    },
    [setOpen],
  );
  const handleOpenChange = useCallback(
    (next: boolean) => {
      if (next) closeReasonRef.current = null;
      setOpen(next);
    },
    [setOpen],
  );

  // Crossing 480 while open changes the branch; the open surface closes (V12). The presentation is only settled
  // once the anchor is measured and two frames have passed, so the first measurement of a defaultOpen surface
  // (popper until the trigger's container width is known) is not read as a crossing.
  const settled = useRef<"popper" | "sheet" | null>(null);
  const presentationRef = useRef(presentation);
  useLayoutEffect(() => {
    presentationRef.current = presentation;
  });
  const measured = measureEl !== null;
  useEffect(() => {
    if (!open) {
      settled.current = null;
      return;
    }
    if (!measured) return;
    let inner = 0;
    const outer = requestAnimationFrame(() => {
      inner = requestAnimationFrame(() => {
        settled.current = presentationRef.current;
      });
    });
    return () => {
      cancelAnimationFrame(outer);
      cancelAnimationFrame(inner);
    };
  }, [open, measured]);
  useEffect(() => {
    if (open && settled.current && settled.current !== presentation) {
      commit("resize");
    }
  }, [presentation, open, commit]);

  const api = useMemo<AnchoredOverlayContext>(
    () => ({
      open,
      owner,
      presentation,
      side,
      triggerElement: measureEl,
      closeReasonRef,
      close: (reason = "programmatic") => commit(reason),
    }),
    [open, owner, presentation, side, measureEl, commit],
  );

  const value = useMemo<RootContext>(
    () => ({
      owner,
      variant: variant ?? ownerVariant[owner],
      align,
      popup: popup ?? ownerPopup[owner],
      matchTriggerWidth: matchTriggerWidth ?? ownerMatchesWidth(owner),
      itemCount,
      presentation,
      open,
      commit,
      handleOpenChange,
      closeReasonRef,
      measureRef,
      setTrigger,
      setAnchor,
      guardRef,
      popLevelRef,
      reportSide: setSide,
      api,
    }),
    [
      owner,
      variant,
      align,
      popup,
      matchTriggerWidth,
      itemCount,
      presentation,
      open,
      commit,
      handleOpenChange,
      setTrigger,
      setAnchor,
      api,
    ],
  );

  // One fixed chain of providers so children keep their identity across the presentation switch; only the
  // branch that matches the presentation is open.
  return (
    <RootCtx.Provider value={value}>
      <PopperShell>
        <SheetShell>{children}</SheetShell>
      </PopperShell>
    </RootCtx.Provider>
  );
}

function PopperShell({
  children,
}: {
  children: AnchoredOverlayProps["children"];
}) {
  const ctx = useRoot("AnchoredOverlay");
  const active = ctx.presentation === "popper";
  const overlay = useOverlayLayer({
    kind: ownerKind[ctx.owner],
    open: ctx.open && active,
    onOpenChange: ctx.handleOpenChange,
    presentation: "popper",
    onEscapeKeyDown: (event) => {
      ctx.guardRef.current?.(event);
      if (!event.defaultPrevented) ctx.closeReasonRef.current = "escape";
    },
  });
  const value = useMemo(() => ({ overlay }), [overlay]);
  return (
    <PopperCtx.Provider value={value}>
      <Popover.Root
        modal={false}
        open={overlay.open}
        onOpenChange={overlay.onOpenChange}
      >
        {children}
      </Popover.Root>
    </PopperCtx.Provider>
  );
}

function SheetShell({
  children,
}: {
  children: AnchoredOverlayProps["children"];
}) {
  const ctx = useRoot("AnchoredOverlay");
  const kind = ownerKind[ctx.owner] as "menu" | "field-popup" | "popover";
  return (
    <ModalLayer
      kind={kind}
      presentation="sheet"
      open={ctx.open && ctx.presentation === "sheet"}
      onOpenChange={ctx.handleOpenChange}
    >
      {children}
    </ModalLayer>
  );
}

// Removal of a mounted trigger or anchor closes an open surface at once (ANO-19).
function useDetachOnUnmount(element: Element | null) {
  const ctx = useRoot("AnchoredOverlay");
  const latest = useRef(ctx);
  useLayoutEffect(() => {
    latest.current = ctx;
  });
  const elRef = useRef(element);
  useLayoutEffect(() => {
    elRef.current = element;
  });
  useEffect(
    () => () => {
      const el = elRef.current;
      queueMicrotask(() => {
        if (el && !el.isConnected && latest.current.open) {
          latest.current.commit("detached");
        }
      });
    },
    [],
  );
}

export function AnchoredOverlayTrigger({
  asChild,
  ref,
  children,
  onClick,
  onKeyDown,
  ...props
}: AnchoredOverlayTriggerProps) {
  const ctx = useRoot("AnchoredOverlayTrigger");
  const [node, setNode] = useState<Element | null>(null);
  const merged = useMergedRef<HTMLButtonElement>(ref, ctx.setTrigger, setNode);
  useDetachOnUnmount(node);
  const popup = ctx.popup === "none" ? undefined : ctx.popup;
  const opensOnArrow =
    ctx.owner === "menu" || ctx.owner === "select" || ctx.owner === "combobox";
  const shared = {
    "data-slot": "anchored-overlay-trigger",
    "aria-haspopup": popup,
    ref: merged,
    onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => {
      onKeyDown?.(event);
      if (event.defaultPrevented) return;
      if (opensOnArrow && !ctx.open && event.key === "ArrowDown") {
        event.preventDefault();
        ctx.handleOpenChange(true);
      }
    },
    ...props,
  } as const;
  if (ctx.presentation === "sheet") {
    return (
      <ModalLayerTrigger asChild={asChild} onClick={onClick} {...shared}>
        {children}
      </ModalLayerTrigger>
    );
  }
  return (
    <Popover.Trigger asChild={asChild} onClick={onClick} {...shared}>
      {children}
    </Popover.Trigger>
  );
}

export function AnchoredOverlayAnchor({
  asChild,
  ref,
  ...props
}: AnchoredOverlayAnchorProps) {
  const ctx = useRoot("AnchoredOverlayAnchor");
  const [node, setNode] = useState<Element | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, ctx.setAnchor, setNode);
  useDetachOnUnmount(node);
  const Comp = asChild ? Slot : "div";
  const inner = (
    <Comp data-slot="anchored-overlay-anchor" ref={merged} {...props} />
  );
  return ctx.presentation === "sheet" ? (
    inner
  ) : (
    <Popover.Anchor asChild>{inner}</Popover.Anchor>
  );
}

export function AnchoredOverlayContent(props: AnchoredOverlayContentProps) {
  const ctx = useRoot("AnchoredOverlayContent");
  return ctx.presentation === "sheet" ? (
    <SheetContent {...props} />
  ) : (
    <PopperContent {...props} />
  );
}

function PopperContent({
  role,
  className,
  style,
  ref,
  onEscapeKeyDown,
  onPointerDownOutside,
  onFocusOutside,
  onInteractOutside,
  onOpenAutoFocus,
  onCloseAutoFocus,
  side: sidePreference,
  children,
  ...rest
}: AnchoredOverlayContentProps) {
  const ctx = useRoot("AnchoredOverlayContent");
  const popper = useContext(PopperCtx);
  if (!popper)
    throw new Error(
      "AnchoredOverlayContent must be used within AnchoredOverlay",
    );
  const { overlay } = popper;
  const surface = useAnchoredSurface({
    owner: ctx.owner,
    open: overlay.open,
    triggerRef: ctx.measureRef,
    align: ctx.align,
    matchTriggerWidth: ctx.matchTriggerWidth,
    itemCount: ctx.itemCount,
    variant: ctx.variant,
    presentation: "popper",
    onClose: ctx.commit,
    restoreFocus: overlay.onCloseAutoFocus,
    closeReasonRef: ctx.closeReasonRef,
    side: sidePreference,
  });
  const placed = !surface.hidden;
  const { reportSide } = ctx;
  useEffect(() => {
    reportSide(overlay.open && placed ? surface.side : null);
  }, [reportSide, overlay.open, placed, surface.side]);
  useLayoutEffect(() => {
    ctx.guardRef.current = onEscapeKeyDown;
    return () => {
      ctx.guardRef.current = undefined;
    };
  }, [ctx.guardRef, onEscapeKeyDown]);
  const own = useRef<HTMLDivElement | null>(null);
  const wantsFocus = useRef(false);
  const merged = useMergedRef<HTMLDivElement>(ref, surface.ref, own);
  const containerReady = !!overlay.container;
  // Menu-class: focus moves in to the selected item, else the first (9.3), once the surface is placed:
  // a hidden surface (ANO-15) cannot take focus. A tooltip never takes focus.
  const focusNow = () => {
    wantsFocus.current = false;
    const item =
      own.current?.querySelector<HTMLElement>(SELECTED) ??
      own.current?.querySelector<HTMLElement>(ITEM);
    (item ?? own.current)?.focus({ preventScroll: true });
  };
  const focusNowRef = useRef(focusNow);
  useLayoutEffect(() => {
    focusNowRef.current = focusNow;
  });
  useEffect(() => {
    if (placed && wantsFocus.current) focusNowRef.current();
  }, [placed]);
  if (!containerReady) return null;

  const focusInside = (event: Event) => {
    onOpenAutoFocus?.(event);
    if (event.defaultPrevented) return;
    event.preventDefault();
    if (ctx.owner === "tooltip") return;
    wantsFocus.current = true;
    if (placed) focusNow();
  };

  // A tooltip closes on blur, leave and Escape (its own component); an outside press or focus never dismisses it.
  const isOwnAnchor = (event: Event) => {
    if (ctx.owner === "tooltip") return true;
    const target = event.target;
    return target instanceof Node && !!ctx.measureRef.current?.contains(target);
  };
  const pressStyle: CSSProperties = {
    ...surface.style,
    ...(surface.hidden ? { visibility: "hidden" } : null),
    ...style,
  };
  return (
    <Popover.Portal container={overlay.container}>
      <Popover.Content
        data-slot="anchored-overlay-content"
        data-variant={surface["data-variant"]}
        {...rest}
        {...overlay.surfaceProps}
        {...surface.scope}
        role={role}
        ref={merged}
        side={surface.side}
        sideOffset={surface.sideOffset}
        align={surface.align}
        collisionPadding={surface.collisionPadding}
        avoidCollisions={surface.avoidCollisions}
        hideWhenDetached={surface.hideWhenDetached}
        updatePositionStrategy={surface.updatePositionStrategy}
        className={cn(surface.className, overlay.layerClassName, className)}
        style={pressStyle}
        onOpenAutoFocus={focusInside}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event);
          if (event.defaultPrevented) return;
          surface.onCloseAutoFocus(event);
        }}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={(event) => {
          onPointerDownOutside?.(event);
          if (event.defaultPrevented) return;
          if (isOwnAnchor(event)) {
            event.preventDefault();
            return;
          }
          keepOpenOnTransient(event);
          if (!event.defaultPrevented) {
            ctx.closeReasonRef.current = "outside-press";
          }
        }}
        onFocusOutside={(event) => {
          onFocusOutside?.(event);
          if (event.defaultPrevented) return;
          if (isOwnAnchor(event)) {
            event.preventDefault();
            return;
          }
          keepOpenOnTransient(event);
          if (!event.defaultPrevented) ctx.closeReasonRef.current = "tab";
        }}
        onInteractOutside={(event) => {
          onInteractOutside?.(event);
          if (event.defaultPrevented) return;
          if (isOwnAnchor(event)) event.preventDefault();
          else keepOpenOnTransient(event);
        }}
      >
        <OverlayEntryScope id={overlay.id}>{children}</OverlayEntryScope>
      </Popover.Content>
    </Popover.Portal>
  );
}

function SheetContent({
  role,
  className,
  style,
  ref,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  onOpenAutoFocus,
  onFocusOutside,
  onCloseAutoFocus,
  side,
  children,
  ...rest
}: AnchoredOverlayContentProps) {
  const ctx = useRoot("AnchoredOverlayContent");
  // A sheet is always a named dialog and traps focus: role and focus-outside do not apply.
  void role;
  void onFocusOutside;
  void side;
  const scope = useScopeAttributes(ctx.measureRef.current);
  const [node, setNode] = useState<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, setNode);
  const [inset, setInset] = useState(0);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!node || !viewport) return;
    const read = () =>
      setInset(
        Math.max(
          0,
          Math.round(window.innerHeight - viewport.height - viewport.offsetTop),
        ),
      );
    read();
    viewport.addEventListener("resize", read);
    viewport.addEventListener("scroll", read);
    return () => {
      viewport.removeEventListener("resize", read);
      viewport.removeEventListener("scroll", read);
    };
  }, [node]);
  // Inline, because the copied data-density on the sheet would otherwise win over a utility (tokens.css is unlayered).
  const sheetStyle = {
    "--control-h": "var(--target-touch)",
    ...style,
    "--x-anchored-overlay-vv-inset": `${inset}px`,
  } as CSSProperties;
  return (
    <ModalLayerContent
      data-variant={ctx.variant}
      {...rest}
      {...scope}
      ref={merged}
      className={cn(
        surfaceVariants({
          variant: ctx.variant,
          presentation: "sheet",
          matchWidth: false,
        }),
        className,
      )}
      style={sheetStyle}
      onOpenAutoFocus={onOpenAutoFocus}
      onCloseAutoFocus={onCloseAutoFocus}
      onEscapeKeyDown={(event) => {
        if (ctx.popLevelRef.current?.()) {
          event.preventDefault();
          return;
        }
        onEscapeKeyDown?.(event);
        if (!event.defaultPrevented) ctx.closeReasonRef.current = "escape";
      }}
      onPointerDownOutside={(event) => {
        onPointerDownOutside?.(event);
        if (!event.defaultPrevented)
          ctx.closeReasonRef.current = "outside-press";
      }}
      onInteractOutside={onInteractOutside}
    >
      {children}
    </ModalLayerContent>
  );
}

export function AnchoredOverlayHeader({
  className,
  ...props
}: AnchoredOverlayHeaderProps) {
  const ctx = useRoot("AnchoredOverlayHeader");
  return (
    <div
      data-slot="anchored-overlay-header"
      {...props}
      className={cn(
        headerClass,
        ctx.presentation === "sheet" && sheetHeaderClass,
        className,
      )}
    />
  );
}

export function AnchoredOverlayTitle({
  level = 2,
  asChild,
  className,
  ...props
}: AnchoredOverlayTitleProps) {
  const ctx = useRoot("AnchoredOverlayTitle");
  const sheet = ctx.presentation === "sheet";
  const classes = cn(titleClass, !sheet && "sr-only", className);
  if (sheet) {
    return (
      <ModalLayerTitle
        level={level}
        asChild={asChild}
        {...props}
        className={classes}
      />
    );
  }
  const Comp = asChild ? Slot : (`h${level}` as "h2");
  return (
    <Comp data-slot="anchored-overlay-title" {...props} className={classes} />
  );
}

export function AnchoredOverlayBody({
  className,
  ...props
}: AnchoredOverlayBodyProps) {
  useRoot("AnchoredOverlayBody");
  return (
    <div
      data-slot="anchored-overlay-body"
      {...props}
      className={cn(bodyClass, className)}
    />
  );
}

export function AnchoredOverlayFooter({
  className,
  ref,
  ...props
}: AnchoredOverlayFooterProps) {
  const ctx = useRoot("AnchoredOverlayFooter");
  const sheet = ctx.presentation === "sheet";
  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, own);
  useOverlayBottomInset(own, sheet);
  return (
    <div
      data-slot="anchored-overlay-footer"
      {...props}
      ref={merged}
      className={cn(footerClass, sheet && sheetFooterClass, className)}
    />
  );
}

export function AnchoredOverlayClose({
  asChild,
  onClick,
  ...props
}: AnchoredOverlayCloseProps) {
  const ctx = useRoot("AnchoredOverlayClose");
  const click: AnchoredOverlayCloseProps["onClick"] = (event) => {
    onClick?.(event);
    if (!event.defaultPrevented) ctx.closeReasonRef.current = "programmatic";
  };
  if (ctx.presentation === "sheet") {
    return (
      <ModalLayerClose
        data-slot="anchored-overlay-close"
        asChild={asChild}
        onClick={click}
        {...props}
      />
    );
  }
  return (
    <Popover.Close
      data-slot="anchored-overlay-close"
      asChild={asChild}
      onClick={click}
      {...props}
    />
  );
}
