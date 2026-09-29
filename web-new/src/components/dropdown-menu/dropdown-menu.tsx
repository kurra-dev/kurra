import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent,
  type PointerEvent,
} from "react";

import {
  useCoarsePointer,
  useControllableState,
  useMergedRef,
  usePresentation,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  AnchoredOverlay,
  AnchoredOverlayBody,
  AnchoredOverlayContent,
  AnchoredOverlayLevels,
  AnchoredOverlayTitle,
  AnchoredOverlayTrigger,
  useAnchoredOverlay,
  useAnchoredSurface,
  type AnchoredCloseReason,
} from "../anchored-overlay";
import { Icon } from "../icon";
import { useScopeAttributes, useOverlayLayer } from "../overlay-stack";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  suppressTooltipFocus,
} from "../tooltip";
import {
  MenuCtx,
  SheetCtx,
  useMenu,
  type MenuContext,
  type OpenIntent,
} from "./dropdown-menu-context";
import { dropdownMenuMessages } from "./dropdown-menu.messages";
import {
  analyzeMenu,
  markPart,
  type MenuAnalysis,
} from "./dropdown-menu.parts";
import type {
  DropdownMenuContentProps,
  DropdownMenuProps,
  DropdownMenuRowActionsTriggerProps,
  DropdownMenuTriggerProps,
} from "./dropdown-menu.types";
import { contentClass, rowTriggerClass } from "./dropdown-menu.variants";
import { SheetList } from "./dropdown-menu-sheet";
import { focusableItems } from "./dropdown-menu.util";

const INTERACTIVE =
  'a[href],button,input,select,textarea,summary,[tabindex]:not([tabindex="-1"]),[contenteditable="true"]';

/** Dev guards of 8 "children": counts, danger placement, icon-or-none (each a warning, never a throw). */
function useMenuWarnings(a: MenuAnalysis) {
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if (a.items > 12 && !a.hasSearch) {
      warnOnce(
        "dropdown-menu:count",
        "A menu holds 12 or fewer items; add a search field for 13 or more (MNU-02).",
      );
    }
    if (a.hasRowTrigger && a.items > 7) {
      warnOnce(
        "dropdown-menu:row-count",
        "A row action menu holds 7 or fewer items (MNU-02).",
      );
    }
    if (a.groups > 3) {
      warnOnce(
        "dropdown-menu:groups",
        "A menu holds at most 3 groups (MNU-09).",
      );
    }
    if (a.mixedIconGroups > 0) {
      warnOnce(
        "dropdown-menu:icons",
        "Within a group every item has an icon or none does (MNU-09).",
      );
    }
    if (a.dangerNotLast) {
      warnOnce(
        "dropdown-menu:danger",
        "At most 1 danger item, and it goes last (MNU-05).",
      );
    } else if (a.dangerUnseparated) {
      warnOnce(
        "dropdown-menu:danger-separator",
        "The danger item follows a separator (MNU-05).",
      );
    }
    if (a.nestedSub) {
      warnOnce(
        "dropdown-menu:nested-sub",
        "A submenu holds no second submenu level (MNU-06).",
      );
    }
  });
}

const SETTLE_MS = 50;

/**
 * A branch change remounts the trigger, which re-measures its container; a container whose border box and content
 * box differ can then flip the raw value each time. Only a value that holds for a moment switches the branch.
 */
function useSettled<T>(raw: T): T {
  const [settled, setSettled] = useState(raw);
  useEffect(() => {
    if (raw === settled) return;
    const timer = window.setTimeout(() => setSettled(raw), SETTLE_MS);
    return () => window.clearTimeout(timer);
  }, [raw, settled]);
  return settled;
}

export function DropdownMenu({
  open,
  defaultOpen,
  onOpenChange,
  children,
  messages,
}: DropdownMenuProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "DropdownMenu open",
  });
  const triggerRef = useRef<Element | null>(null);
  const [triggerEl, setTriggerEl] = useState<Element | null>(null);
  const setTrigger = useCallback((element: Element | null) => {
    if (!element) return;
    triggerRef.current = element;
    setTriggerEl(element);
  }, []);
  const closeReasonRef = useRef<AnchoredCloseReason | null>(null);
  const intentRef = useRef<OpenIntent>("first");
  const guardRef = useRef<((event: KeyboardEvent) => void) | undefined>(
    undefined,
  );
  const [query, setQuery] = useState("");
  const [matchCount, setMatchCount] = useState(0);
  const registerMatch = useCallback(() => {
    setMatchCount((n) => n + 1);
    return () => setMatchCount((n) => n - 1);
  }, []);

  const analysis = analyzeMenu(children);
  useMenuWarnings(analysis);
  const coarse = useCoarsePointer();
  const presentation = useSettled(usePresentation(triggerEl));
  // R-01, MNU-11: coarse always; xs only for more than 4 items.
  const sheet = presentation === "sheet" && (coarse || analysis.items > 4);

  const copy = { ...dropdownMenuMessages, ...messages };
  const base = {
    messages: copy,
    open: isOpen,
    setOpen,
    setTrigger,
    triggerRef,
    closeReasonRef,
    intentRef,
    guardRef,
    query,
    setQuery,
    matchCount,
    registerMatch,
  };
  if (sheet) {
    return (
      <AnchoredOverlay
        owner="menu"
        open={isOpen}
        onOpenChange={setOpen}
        presentation="sheet"
        itemCount={Math.max(analysis.items, 5)}
      >
        <SheetShell base={base}>{children}</SheetShell>
      </AnchoredOverlay>
    );
  }
  return <PopperShell base={base}>{children}</PopperShell>;
}

type Base = Omit<MenuContext, "sheet" | "overlay" | "close">;

function PopperShell({
  base,
  children,
}: {
  base: Base;
  children: DropdownMenuProps["children"];
}) {
  const overlay = useOverlayLayer({
    kind: "menu",
    open: base.open,
    onOpenChange: base.setOpen,
    presentation: "popper",
    opener: { element: base.triggerRef.current },
    onEscapeKeyDown: (event) => {
      base.guardRef.current?.(event);
      if (!event.defaultPrevented) base.closeReasonRef.current = "escape";
    },
  });
  const { closeReasonRef, setOpen } = base;
  const close = useCallback(
    (reason: AnchoredCloseReason = "select") => {
      closeReasonRef.current = reason;
      setOpen(false);
    },
    [closeReasonRef, setOpen],
  );
  const value = useMemo<MenuContext>(
    () => ({ ...base, sheet: false, overlay, close }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- base is rebuilt each render, its members are the dependencies
    [
      base.open,
      base.messages,
      base.query,
      base.matchCount,
      overlay,
      close,
      base.setOpen,
    ],
  );
  return (
    <MenuCtx value={value}>
      <Menu.Root
        modal={false}
        open={overlay.open}
        onOpenChange={(next) => {
          if (next) base.closeReasonRef.current = null;
          overlay.onOpenChange(next);
        }}
      >
        {children}
      </Menu.Root>
    </MenuCtx>
  );
}

function SheetShell({
  base,
  children,
}: {
  base: Base;
  children: DropdownMenuProps["children"];
}) {
  const api = useAnchoredOverlay();
  const returnFocusRef = useRef<string | null>(null);
  const { close: apiClose } = api;
  const close = useCallback(
    (reason: AnchoredCloseReason = "select") => apiClose(reason),
    [apiClose],
  );
  const value = useMemo<MenuContext>(
    () => ({
      ...base,
      sheet: true,
      overlay: null,
      close,
      closeReasonRef: api.closeReasonRef,
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- base is rebuilt each render, its members are the dependencies
    [
      base.open,
      base.messages,
      base.query,
      base.matchCount,
      close,
      api.closeReasonRef,
    ],
  );
  return (
    <MenuCtx value={value}>
      <SheetCtx value={{ returnFocusRef }}>{children}</SheetCtx>
    </MenuCtx>
  );
}

export function DropdownMenuTrigger({
  asChild,
  ref,
  onPointerDown,
  onKeyDown,
  children,
  ...props
}: DropdownMenuTriggerProps) {
  const ctx = useMenu("DropdownMenuTrigger");
  const merged = useMergedRef<HTMLButtonElement>(ref, ctx.setTrigger);
  const handlers = {
    onPointerDown: (event: PointerEvent<HTMLButtonElement>) => {
      onPointerDown?.(event);
      if (!event.defaultPrevented && event.button === 0 && !event.ctrlKey) {
        ctx.intentRef.current = "content";
      }
    },
    onKeyDown: (event: ReactKeyboardEvent<HTMLButtonElement>) => {
      onKeyDown?.(event);
      if (event.defaultPrevented) return;
      if (event.key === "ArrowUp") {
        // Wrapper 2: ArrowUp opens on the last item.
        event.preventDefault();
        ctx.intentRef.current = "last";
        if (!ctx.open) ctx.setOpen(true);
      } else if (["Enter", " ", "ArrowDown"].includes(event.key)) {
        ctx.intentRef.current = "first";
      }
    },
  };
  const shared = {
    "data-slot": "dropdown-menu-trigger",
    ref: merged,
    ...props,
    ...handlers,
  };
  if (ctx.sheet) {
    const sheetProps = { ...shared, asChild, children } as ComponentProps<
      typeof AnchoredOverlayTrigger
    >;
    return <AnchoredOverlayTrigger {...sheetProps} />;
  }
  return (
    <Menu.Trigger asChild={asChild} {...shared}>
      {children}
    </Menu.Trigger>
  );
}

export function DropdownMenuRowActionsTrigger({
  rowName,
  unavailable,
  className,
  onPointerDown,
  onKeyDown,
  onClick,
  ...props
}: DropdownMenuRowActionsTriggerProps) {
  const ctx = useMenu("DropdownMenuRowActionsTrigger");
  const name = ctx.messages.rowActionsLabel(rowName);
  const block = unavailable
    ? {
        "aria-disabled": true as const,
        onPointerDown: (event: PointerEvent<HTMLButtonElement>) => {
          onPointerDown?.(event);
          event.preventDefault();
        },
        onKeyDown: (event: ReactKeyboardEvent<HTMLButtonElement>) => {
          onKeyDown?.(event);
          if (["Enter", " ", "ArrowDown", "ArrowUp"].includes(event.key)) {
            event.preventDefault();
          }
        },
        onClick: (event: MouseEvent<HTMLButtonElement>) => {
          onClick?.(event);
          event.preventDefault();
        },
      }
    : { onPointerDown, onKeyDown, onClick };
  // The tooltip's data-state would win over the menu's on the shared element: set the menu's own explicitly.
  const trigger = (
    <DropdownMenuTrigger
      {...props}
      {...block}
      data-slot="dropdown-menu-row-trigger"
      data-state={ctx.open ? "open" : "closed"}
      aria-label={name}
      className={cn(rowTriggerClass, className)}
    >
      <Icon name="more" size={16} />
    </DropdownMenuTrigger>
  );
  if (unavailable) {
    return (
      <Tooltip kind="explanation" describedBy="always">
        <TooltipTrigger>{trigger}</TooltipTrigger>
        <TooltipContent>{unavailable.reason}</TooltipContent>
      </Tooltip>
    );
  }
  return (
    <Tooltip kind="name">
      <TooltipTrigger>{trigger}</TooltipTrigger>
      <TooltipContent>{name}</TooltipContent>
    </Tooltip>
  );
}
markPart(DropdownMenuRowActionsTrigger, "row-trigger");

export function DropdownMenuContent(props: DropdownMenuContentProps) {
  const ctx = useMenu("DropdownMenuContent");
  return ctx.sheet ? <SheetContent {...props} /> : <PopperContent {...props} />;
}
markPart(DropdownMenuContent, "content");

/** A press on a toast or a tooltip is not outside the menu (OVS-13). */
function keepOpenOnTransient(event: Event) {
  const target = event.target;
  if (!(target instanceof Element)) return;
  const kind = target
    .closest("[data-overlay-kind]")
    ?.getAttribute("data-overlay-kind");
  if (kind === "toast" || kind === "tooltip") event.preventDefault();
}

function PopperContent({
  align = "start",
  side,
  className,
  style,
  ref,
  children,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  onCloseAutoFocus,
  onKeyDown,
  ...rest
}: DropdownMenuContentProps) {
  const ctx = useMenu("DropdownMenuContent");
  const overlay = ctx.overlay;
  if (!overlay)
    throw new Error("DropdownMenuContent: popper branch without a layer");
  const { triggerRef, closeReasonRef, setOpen } = ctx;
  const surface = useAnchoredSurface({
    owner: "menu",
    open: overlay.open,
    triggerRef,
    align,
    presentation: "popper",
    closeReasonRef,
    restoreFocus: (event) => {
      // Decide after the press has moved focus: another menu's trigger keeps it (no steal from a menu opening).
      event.preventDefault();
      setTimeout(() => {
        const active = document.activeElement;
        if (
          active &&
          active !== document.body &&
          !lastContent.current?.contains(active)
        ) {
          return;
        }
        overlay.onCloseAutoFocus(new Event("focus", { cancelable: true }));
      }, 0);
    },
    onClose: (reason) => {
      closeReasonRef.current = reason;
      setOpen(false);
      // MNU-03: Tab closes and focus returns to the trigger (the hook would move on to the next tabbable).
      if (reason === "tab") {
        setTimeout(
          () => (triggerRef.current as HTMLElement | null)?.focus(),
          0,
        );
      }
    },
  });
  const placed = !surface.hidden;
  useLayoutEffect(() => {
    ctx.guardRef.current = onEscapeKeyDown;
    return () => {
      ctx.guardRef.current = undefined;
    };
  }, [ctx.guardRef, onEscapeKeyDown]);

  const own = useRef<HTMLDivElement | null>(null);
  const lastContent = useRef<HTMLDivElement | null>(null);
  const keepLast = useCallback((node: HTMLDivElement | null) => {
    if (node) lastContent.current = node;
  }, []);
  const merged = useMergedRef<HTMLDivElement>(ref, surface.ref, own, keepLast);
  const wantsFocus = useRef(false);
  const focusNow = () => {
    wantsFocus.current = false;
    const content = own.current;
    if (!content) return;
    const search = content.querySelector<HTMLElement>(
      '[data-slot="dropdown-menu-search"]',
    );
    const items = focusableItems(content);
    const intent = ctx.intentRef.current;
    const target =
      search ??
      (intent === "last"
        ? items[items.length - 1]
        : intent === "first"
          ? items[0]
          : undefined);
    (target ?? content).focus({ preventScroll: true });
  };
  const focusNowRef = useRef(focusNow);
  useLayoutEffect(() => {
    focusNowRef.current = focusNow;
  });
  useEffect(() => {
    if (placed && wantsFocus.current) focusNowRef.current();
  }, [placed]);

  const scope = useScopeAttributes(triggerRef.current);
  if (!overlay.container) return null;

  // Radix takes this on the content but does not type it on the dropdown wrapper.
  const openFocus = {
    onOpenAutoFocus: (event: Event) => {
      event.preventDefault();
      wantsFocus.current = true;
      if (placed) focusNow();
    },
  };
  const isOwnTrigger = (event: Event) => {
    const target = event.target;
    return target instanceof Node && !!triggerRef.current?.contains(target);
  };
  return (
    <Menu.Portal container={overlay.container}>
      <Menu.Content
        data-slot="dropdown-menu-content"
        {...rest}
        {...overlay.surfaceProps}
        {...surface.scope}
        {...scope}
        data-variant={surface["data-variant"]}
        {...(rest["aria-label"] ? { "aria-labelledby": undefined } : {})}
        ref={merged}
        loop
        side={side ?? surface.side}
        sideOffset={surface.sideOffset}
        align={surface.align}
        collisionPadding={surface.collisionPadding}
        avoidCollisions={surface.avoidCollisions}
        hideWhenDetached={surface.hideWhenDetached}
        updatePositionStrategy={surface.updatePositionStrategy}
        className={cn(
          surface.className,
          contentClass,
          "max-h-[min(60dvh,var(--x-anchored-overlay-max-h,60dvh))]",
          overlay.layerClassName,
          className,
        )}
        style={{
          ...surface.style,
          ...(surface.hidden ? { visibility: "hidden" } : null),
          ...style,
        }}
        {...openFocus}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event);
          if (event.defaultPrevented) return;
          surface.onCloseAutoFocus(event);
          suppressTooltipFocus();
        }}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={(event) => {
          onPointerDownOutside?.(event);
          if (event.defaultPrevented) return;
          if (isOwnTrigger(event)) {
            event.preventDefault();
            return;
          }
          keepOpenOnTransient(event);
          // MNU-03: focus returns to the trigger, unless the press landed on something else focusable.
          if (
            !event.defaultPrevented &&
            event.target instanceof Element &&
            event.target.closest(INTERACTIVE)
          ) {
            closeReasonRef.current = "outside-press";
          }
        }}
        onInteractOutside={(event) => {
          onInteractOutside?.(event);
          if (event.defaultPrevented) return;
          if (isOwnTrigger(event)) event.preventDefault();
          else keepOpenOnTransient(event);
        }}
        onKeyDown={onKeyDown}
        onKeyDownCapture={(event) => {
          // ArrowUp from the first item goes back to the search field (before the item wraps to the last).
          if (event.key !== "ArrowUp") return;
          const content = own.current;
          const search = content?.querySelector<HTMLElement>(
            '[data-slot="dropdown-menu-search"]',
          );
          const first = content ? focusableItems(content)[0] : undefined;
          if (search && first && document.activeElement === first) {
            event.preventDefault();
            event.stopPropagation();
            search.focus();
          }
        }}
      >
        {children}
        <NoResults />
      </Menu.Content>
    </Menu.Portal>
  );
}

function NoResults() {
  const ctx = useMenu("DropdownMenuContent");
  if (ctx.query.trim() === "" || ctx.matchCount > 0) return null;
  return (
    <div
      data-slot="dropdown-menu-empty"
      className="px-3 py-2 text-body text-fg-muted"
    >
      {ctx.messages.noResults}
    </div>
  );
}

function SheetContent({
  className,
  style,
  ref,
  children,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  onKeyDown,
  // Popper-only props: a sheet has no side or align, and its focus return is the overlay layer's.
  align: _align,
  side: _side,
  onCloseAutoFocus: _onCloseAutoFocus,
  ...rest
}: DropdownMenuContentProps) {
  void _align;
  void _side;
  void _onCloseAutoFocus;
  const ctx = useMenu("DropdownMenuContent");
  const trigger = ctx.triggerRef.current;
  const {
    "aria-label": ariaLabel,
    "aria-labelledby": _labelledBy,
    ...others
  } = rest;
  void _labelledBy;
  const label =
    ariaLabel ??
    trigger?.getAttribute("aria-label") ??
    (trigger?.textContent?.trim() || undefined) ??
    ctx.messages.menuLabel;
  useEffect(() => () => suppressTooltipFocus(), []);
  return (
    <AnchoredOverlayContent
      {...others}
      role="menu"
      aria-label={label}
      aria-describedby={undefined}
      data-slot="dropdown-menu-content"
      ref={ref}
      className={className}
      style={style}
      onEscapeKeyDown={onEscapeKeyDown}
      onPointerDownOutside={onPointerDownOutside}
      onInteractOutside={onInteractOutside}
      onOpenAutoFocus={(event) => event.preventDefault()}
      onKeyDown={(event) => {
        onKeyDown?.(event);
        if (event.defaultPrevented) return;
        // The Back row is the anchored level's own button: ArrowDown goes on into the list.
        const target = event.target;
        if (
          event.key === "ArrowDown" &&
          target instanceof HTMLElement &&
          target.matches('[data-slot="anchored-overlay-level"] > button')
        ) {
          event.preventDefault();
          const first = focusableItems(target.parentElement ?? document)[0];
          first?.focus();
        }
      }}
    >
      <AnchoredOverlayTitle className="sr-only">{label}</AnchoredOverlayTitle>
      <AnchoredOverlayBody>
        <AnchoredOverlayLevels messages={{ back: ctx.messages.drillBackLabel }}>
          <SheetList label={label}>
            {children}
            <NoResults />
          </SheetList>
        </AnchoredOverlayLevels>
      </AnchoredOverlayBody>
    </AnchoredOverlayContent>
  );
}
