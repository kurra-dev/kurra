import * as RadixDialog from "@radix-ui/react-dialog";
import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  createContext,
  isValidElement,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MutableRefObject,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Link } from "@/components/link";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerDescription,
  ModalLayerTitle,
  ModalLayerTrigger,
  OverlayEntryScope,
  useIsModalOpen,
  useOverlayLayer,
  type OverlayLayerState,
} from "@/components/overlay-stack";
import { suppressTooltipFocus } from "@/components/tooltip";
import {
  useControllableState,
  useMediaQuery,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  DrawerContentContext,
  DrawerRootContext,
  type ContentCtx,
} from "./drawer.context";
import { useDrawerMessages } from "./drawer.messages";
import type {
  DrawerBodyProps,
  DrawerCloseProps,
  DrawerContentProps,
  DrawerDescriptionProps,
  DrawerFooterProps,
  DrawerHeaderProps,
  DrawerInitialFocus,
  DrawerPageLinkProps,
  DrawerProps,
  DrawerSurfaceProps,
  DrawerTitleProps,
  DrawerTriggerProps,
} from "./drawer.types";
import {
  bodyClass,
  descriptionClass,
  drawerMotion,
  drawerVariants,
  footerClass,
  headerClass,
  metaClass,
  titleClass,
} from "./drawer.variants";

const CLOSE_PART = '[data-drawer-part="close"]';
const FIELD =
  'input:not([type="hidden"]):not([disabled]),select:not([disabled]),textarea:not([disabled]),[role="combobox"]:not([disabled]),[contenteditable="true"]';
const FOCUSABLE = `a[href],button:not([disabled]),${FIELD},[tabindex]:not([tabindex="-1"])`;
const WIDE = "(min-width: 1280px)";

type Guard = ((event: KeyboardEvent) => void) | undefined;
type InspectorCtx = {
  overlay: OverlayLayerState;
  guardRef: MutableRefObject<Guard>;
};
const InspectorContext = createContext<InspectorCtx | null>(null);
const SwitchContext = createContext<MutableRefObject<boolean> | null>(null);

/** Drawer root. Modal (scrim, inert page) unless `variant="inspector"` at a viewport of 1280 or wider. */
export function Drawer({
  variant = "modal",
  open,
  defaultOpen,
  onOpenChange,
  children,
}: DrawerProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer warning label, not shown to people
    name: "Drawer open",
  });
  const wide = useMediaQuery(WIDE);
  const effectiveModal = variant === "modal" || !wide;

  // Crossing 1280 while open swaps the layer: keep the opener and skip the stack's focus return (DRW-08).
  const [openerEl, setOpenerEl] = useState<Element | null>(null);
  const switching = useRef(false);
  const lastModal = useRef(effectiveModal);
  useLayoutEffect(() => {
    if (isOpen) {
      const active = document.activeElement;
      setOpenerEl(
        (prev) => prev ?? (active && active !== document.body ? active : null),
      );
    } else {
      setOpenerEl(null);
    }
  }, [isOpen]);
  useLayoutEffect(() => {
    if (lastModal.current === effectiveModal) return;
    lastModal.current = effectiveModal;
    if (!isOpen) return;
    switching.current = true;
    const timer = setTimeout(() => {
      switching.current = false;
    }, 200);
    return () => clearTimeout(timer);
  }, [effectiveModal, isOpen]);

  const value = useMemo(
    () => ({ open: isOpen, variant, effectiveModal }),
    [isOpen, variant, effectiveModal],
  );
  const opener = openerEl ? { element: openerEl } : undefined;
  return (
    <DrawerRootContext.Provider value={value}>
      <SwitchContext.Provider value={switching}>
        {effectiveModal ? (
          <ModalLayer
            kind="drawer"
            open={isOpen}
            onOpenChange={setOpen}
            opener={opener}
          >
            {children}
          </ModalLayer>
        ) : (
          <InspectorLayer open={isOpen} onOpenChange={setOpen} opener={opener}>
            {children}
          </InspectorLayer>
        )}
      </SwitchContext.Provider>
    </DrawerRootContext.Provider>
  );
}

// The non-modal inspector: an anchored-class layer of the stack (no scrim, no inert page, no scroll lock).
function InspectorLayer({
  open,
  onOpenChange,
  opener,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  opener: { element: Element } | undefined;
  children: ReactNode;
}) {
  const guardRef = useRef<Guard>(undefined);
  const overlay = useOverlayLayer({
    kind: "drawer-inspector",
    open,
    onOpenChange,
    opener,
    onEscapeKeyDown: (event) => guardRef.current?.(event),
  });
  const value = useMemo(() => ({ overlay, guardRef }), [overlay]);
  return (
    <InspectorContext.Provider value={value}>
      <RadixDialog.Root
        modal={false}
        open={overlay.open}
        onOpenChange={overlay.onOpenChange}
      >
        {children}
      </RadixDialog.Root>
    </InspectorContext.Provider>
  );
}

export function DrawerTrigger(props: DrawerTriggerProps) {
  const root = useContext(DrawerRootContext);
  if (root && !root.effectiveModal) {
    return <RadixDialog.Trigger data-slot="drawer-trigger" {...props} />;
  }
  return <ModalLayerTrigger data-slot="drawer-trigger" {...props} />;
}

function pickInitial(
  node: HTMLElement,
  initialFocus: DrawerInitialFocus,
): HTMLElement | null {
  if (typeof initialFocus === "object") return initialFocus.current;
  if (initialFocus === "primary") {
    return node.querySelector<HTMLElement>(
      '[data-slot="drawer-footer"] [data-variant="primary"]',
    );
  }
  if (initialFocus === "cancel") {
    return node.querySelector<HTMLElement>("[data-drawer-close-action]");
  }
  const field = node
    .querySelector('[data-slot="drawer-body"]')
    ?.querySelector<HTMLElement>(FIELD);
  if (field) return field;
  const first = Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE)).find(
    (el) => !el.matches('[data-variant^="danger"]') && !el.matches(CLOSE_PART),
  );
  return first ?? node.querySelector<HTMLElement>(CLOSE_PART);
}

function checkContent(node: HTMLElement, scoped: boolean) {
  if (!import.meta.env.DEV) return;
  if (!node.querySelector('[data-slot="drawer-title"]')) {
    warnOnce(
      "drawer-title",
      "A Drawer needs a DrawerTitle that names its subject (DRW-07).",
    );
  }
  if (scoped && !node.querySelector('[data-slot="drawer-scope"]')) {
    warnOnce(
      "drawer-scoped",
      "A scoped Drawer shows its tenant in DrawerHeader `scope` (DRW-07, G-50).",
    );
  }
  const body = node.querySelector('[data-slot="drawer-body"]');
  if (body) {
    const names = new Set<string>();
    let fields = 0;
    for (const el of body.querySelectorAll<HTMLInputElement>(
      'input:not([type="hidden"]),select,textarea',
    )) {
      const grouped = el.type === "radio" || el.type === "checkbox";
      if (grouped && el.name) {
        if (names.has(el.name)) continue;
        names.add(el.name);
      }
      fields += 1;
    }
    if (fields > 5) {
      warnOnce(
        "drawer-fields",
        "A Drawer holds at most 5 editable fields; move a longer task to a page (DRW-10).",
      );
    }
  }
  const primaries = node.querySelectorAll(
    '[data-slot="drawer-footer"] [data-variant="primary"]',
  );
  const footer = node.querySelector('[data-slot="drawer-footer"]');
  if (
    primaries.length > 1 ||
    (primaries.length === 1 &&
      footer &&
      footer.querySelector("[data-variant]") &&
      footer.lastElementChild !== primaries[0])
  ) {
    warnOnce(
      "drawer-primary",
      "A Drawer footer has secondary actions then one primary action, last (DRW-06, G-71).",
    );
  }
}

export function DrawerContent({
  size: sizeProp,
  loading = false,
  dirty = false,
  dismissible = true,
  dismissOnOutsidePress = false,
  scoped = true,
  initialFocus,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  onOpenAutoFocus,
  onCloseAutoFocus,
  messages,
  className,
  children,
  ref,
  ...rest
}: DrawerContentProps) {
  const root = useContext(DrawerRootContext);
  if (!root) throw new Error("DrawerContent must be used within Drawer");
  const inspector = !root.effectiveModal;
  const switching = useContext(SwitchContext);
  const size = sizeProp ?? "md";
  const m = { ...useDrawerMessages(), ...messages };
  const nodeRef = useRef<HTMLDivElement | null>(null);
  const [descriptionId, setDescriptionId] = useState("");
  const registerDescription = useCallback(
    (node: HTMLElement | null) => setDescriptionId(node?.id ?? ""),
    [],
  );

  const listening = useRef<HTMLElement | null>(null);
  const scopedRef = useRef(scoped);
  useEffect(() => {
    scopedRef.current = scoped;
  });
  const attach = useCallback((node: HTMLDivElement | null) => {
    nodeRef.current = node;
    if (!node || listening.current === node) return;
    queueMicrotask(() => checkContent(node, scopedRef.current));
    listening.current = node;
  }, []);
  const merged = useMergedRef<HTMLDivElement>(attach, ref);

  useEffect(() => {
    const node = nodeRef.current;
    if (node) checkContent(node, scoped);
  });
  useEffect(() => {
    if (import.meta.env.DEV && inspector && size === "sm") {
      warnOnce(
        "drawer-inspector-sm",
        "The inspector drawer has one width (md); size sm is for the modal Filters drawer.",
      );
    }
  }, [inspector, size]);

  const guarded = dirty || !dismissible;
  const ctx = useMemo<ContentCtx>(
    () => ({
      live: true,
      inspector,
      size,
      registerDescription,
      closeLabel: m.closeLabel,
      openAsPageLabel: m.openAsPageLabel,
    }),
    [inspector, size, registerDescription, m.closeLabel, m.openAsPageLabel],
  );

  const escape = (event: KeyboardEvent) => {
    onEscapeKeyDown?.(event);
    if (!dismissible) event.preventDefault();
  };
  const closeAutoFocus = (event: Event) => {
    if (switching?.current) {
      switching.current = false;
      event.preventDefault();
      return;
    }
    onCloseAutoFocus?.(event);
    if (!event.defaultPrevented) suppressTooltipFocus(250);
  };
  const openAutoFocus = (event: Event) => {
    onOpenAutoFocus?.(event);
    if (event.defaultPrevented) return;
    // The inspector keeps Radix's default (first tabbable) unless the consumer chose a target.
    if (inspector && initialFocus === undefined) return;
    event.preventDefault();
    const node = nodeRef.current;
    if (!node) return;
    (pickInitial(node, initialFocus ?? "first-field") ?? node).focus({
      preventScroll: true,
    });
  };
  const shared = {
    ...rest,
    ref: merged,
    "data-slot": "drawer-content",
    "data-variant": inspector ? "inspector" : "modal",
    "data-size": size,
    "data-side": "right",
    "data-density": "comfortable",
    "data-loading": loading ? "" : undefined,
    "aria-busy": loading ? true : undefined,
    // Radix names the panel from the Title; an explicit aria-label wins (accname puts labelledby first).
    ...(rest["aria-label"] ? { "aria-labelledby": undefined } : null),
    "aria-describedby":
      rest["aria-describedby"] ?? (descriptionId || undefined),
    className: cn(
      drawerVariants({ variant: inspector ? "inspector" : "modal", size }),
      drawerMotion,
      className,
    ),
  } as const;

  return (
    <DrawerContentContext.Provider value={ctx}>
      {inspector ? (
        <InspectorContent
          shared={shared}
          escape={escape}
          pressDismisses={dismissOnOutsidePress && !guarded}
          onPointerDownOutside={onPointerDownOutside}
          onInteractOutside={onInteractOutside}
          onOpenAutoFocus={openAutoFocus}
          onCloseAutoFocus={closeAutoFocus}
          label={rest["aria-label"]}
        >
          {children}
        </InspectorContent>
      ) : (
        <ModalLayerContent
          {...shared}
          onEscapeKeyDown={escape}
          onPointerDownOutside={(event) => {
            onPointerDownOutside?.(event);
            if (guarded) event.preventDefault();
          }}
          onInteractOutside={(event) => {
            onInteractOutside?.(event);
            if (guarded) event.preventDefault();
          }}
          onOpenAutoFocus={openAutoFocus}
          onCloseAutoFocus={closeAutoFocus}
        >
          {children}
        </ModalLayerContent>
      )}
    </DrawerContentContext.Provider>
  );
}

// An outside press that dismisses: on the page itself. Links (a row switching the subject), nested overlays (dialog, menu,
// select popup, tooltip, toast), the page scrollbar and a press that ends a selection drag do not count.
function isPagePress(event: Event): boolean {
  const target = event.target;
  if (!(target instanceof HTMLElement)) return false;
  if (target === document.documentElement) return false;
  if (event instanceof MouseEvent && event.button !== 0) return false;
  return !target.closest(
    "a[href],[data-overlay-kind],[data-radix-focus-guard],[data-drawer-keep-open]",
  );
}

function InspectorContent({
  shared,
  escape,
  pressDismisses,
  onPointerDownOutside,
  onInteractOutside,
  onOpenAutoFocus,
  onCloseAutoFocus,
  label,
  children,
}: {
  shared: Record<string, unknown>;
  escape: (event: KeyboardEvent) => void;
  pressDismisses: boolean;
  onPointerDownOutside?: (event: Event) => void;
  onInteractOutside?: (event: Event) => void;
  onOpenAutoFocus: (event: Event) => void;
  onCloseAutoFocus: (event: Event) => void;
  label?: string;
  children: ReactNode;
}) {
  const ctx = useContext(InspectorContext);
  if (!ctx) throw new Error("DrawerContent must be used within Drawer");
  const { overlay, guardRef } = ctx;
  // Focus returns to the row the user last used, not only the one that opened the drawer.
  const lastOutside = useRef<HTMLElement | null>(null);
  const track = (event: Event) => {
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;
    if (target.closest("[data-overlay-kind],[data-radix-focus-guard]")) return;
    lastOutside.current =
      target.closest<HTMLElement>(
        'a[href],button,input,select,textarea,[tabindex]:not([tabindex="-1"])',
      ) ?? null;
  };
  // A dialog opened over the inspector takes the interaction; the panel is not reachable meanwhile.
  const covered = useIsModalOpen();
  useLayoutEffect(() => {
    guardRef.current = escape;
    return () => {
      guardRef.current = undefined;
    };
  }, [guardRef, escape]);
  if (!overlay.container) return null;
  // The list stays interactive (DRW-08): an outside press or focus never dismisses the inspector.
  const stay = (handler?: (event: Event) => void): ((event: Event) => void) => {
    return (event) => {
      handler?.(event);
      event.preventDefault();
    };
  };
  return (
    <RadixDialog.Portal container={overlay.container}>
      <RadixDialog.Content
        {...shared}
        {...overlay.surfaceProps}
        role="complementary"
        // Radix loops Tab inside any dialog content; the inspector never traps (DRW-08).
        onKeyDownCapture={(event) => {
          if (event.key !== "Tab") return;
          const node = event.currentTarget;
          const items = Array.from(
            node.querySelectorAll<HTMLElement>(FOCUSABLE),
          );
          const active = document.activeElement;
          if (
            active === node ||
            (!event.shiftKey && active === items[items.length - 1]) ||
            (event.shiftKey && active === items[0])
          ) {
            event.stopPropagation();
          }
        }}
        aria-label={label}
        inert={covered ? true : undefined}
        onOpenAutoFocus={onOpenAutoFocus}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus(event);
          if (event.defaultPrevented) return;
          const row = lastOutside.current;
          if (row?.isConnected) {
            event.preventDefault();
            setTimeout(() => row.focus({ preventScroll: true }), 0);
            return;
          }
          overlay.onCloseAutoFocus(event);
        }}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={stay((event) => {
          track(event);
          onPointerDownOutside?.(event);
          if (pressDismisses && !covered && isPagePress(event)) {
            overlay.onOpenChange(false);
          }
        })}
        onFocusOutside={stay(track)}
        onInteractOutside={stay(onInteractOutside)}
        className={cn(
          (shared as { className: string }).className,
          overlay.layerClassName,
        )}
      >
        <OverlayEntryScope id={overlay.id}>{children}</OverlayEntryScope>
      </RadixDialog.Content>
    </RadixDialog.Portal>
  );
}

/** @internal Static panel skin: draws a drawer in a frame or in flow. Positioning is the panel's own (absolute, right edge). */
export function DrawerSurface({
  variant,
  size,
  className,
  children,
  ref,
  ...rest
}: DrawerSurfaceProps) {
  return (
    <div
      role="dialog"
      aria-modal="true"
      {...rest}
      ref={ref}
      data-slot="drawer-content"
      data-variant={variant ?? "modal"}
      data-size={size ?? "md"}
      data-density="comfortable"
      className={cn(drawerVariants({ variant, size }), className)}
    >
      {children}
    </div>
  );
}

export function DrawerHeader({
  scope,
  className,
  children,
  ref,
  ...rest
}: DrawerHeaderProps) {
  const ctx = useContext(DrawerContentContext);
  const fallback = useDrawerMessages();
  const close = (
    <IconButton
      aria-label={ctx.live ? ctx.closeLabel : fallback.closeLabel}
      data-drawer-part="close"
      className="shrink-0"
    >
      <Icon name="close" size={16} />
    </IconButton>
  );
  // The page link sits on the meta row with the scope chip.
  const parts = Children.toArray(children);
  const links = parts.filter(
    (child) => isValidElement(child) && child.type === DrawerPageLink,
  );
  const rows = parts.filter((child) => !links.includes(child));
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="drawer-header"
      className={cn(headerClass, className)}
    >
      <div className="min-w-0 flex-1">
        {rows}
        {scope || links.length > 0 ? (
          <div className={metaClass}>
            {scope ? (
              <span data-slot="drawer-scope" className="contents">
                {scope}
              </span>
            ) : null}
            {links}
          </div>
        ) : null}
      </div>
      {ctx.live ? (
        ctx.inspector ? (
          <RadixDialog.Close asChild>{close}</RadixDialog.Close>
        ) : (
          <ModalLayerClose asChild>{close}</ModalLayerClose>
        )
      ) : (
        close
      )}
    </div>
  );
}

export function DrawerTitle({
  level = 2,
  asChild,
  className,
  ref,
  ...rest
}: DrawerTitleProps) {
  const ctx = useContext(DrawerContentContext);
  const cls = cn(titleClass, className);
  if (!ctx.live) {
    const Tag = asChild ? Slot : (`h${level}` as "h2");
    return <Tag {...rest} ref={ref} data-slot="drawer-title" className={cls} />;
  }
  if (ctx.inspector) {
    if (asChild || level === 2) {
      return (
        <RadixDialog.Title
          {...rest}
          ref={ref}
          asChild={asChild}
          data-slot="drawer-title"
          className={cls}
        />
      );
    }
    const Tag = `h${level}` as "h1";
    return (
      <RadixDialog.Title asChild>
        <Tag {...rest} ref={ref} data-slot="drawer-title" className={cls} />
      </RadixDialog.Title>
    );
  }
  return (
    <ModalLayerTitle
      {...rest}
      ref={ref}
      level={level}
      asChild={asChild}
      data-slot="drawer-title"
      className={cls}
    />
  );
}

export function DrawerDescription({
  asChild,
  className,
  ref,
  ...rest
}: DrawerDescriptionProps) {
  const ctx = useContext(DrawerContentContext);
  const merged = useMergedRef<HTMLElement>(
    ref as never,
    ctx.registerDescription,
  );
  const cls = cn(descriptionClass, className);
  if (!ctx.live) {
    const Tag = asChild ? Slot : "p";
    return (
      <Tag {...rest} ref={ref} data-slot="drawer-description" className={cls} />
    );
  }
  if (ctx.inspector) {
    return (
      <RadixDialog.Description
        {...rest}
        ref={merged as never}
        asChild={asChild}
        data-slot="drawer-description"
        className={cls}
      />
    );
  }
  return (
    <ModalLayerDescription
      {...rest}
      ref={merged as never}
      asChild={asChild}
      data-slot="drawer-description"
      className={cls}
    />
  );
}

// 44 px target on a coarse pointer only; the fine-pointer row keeps its 16 px line.
const coarse =
  "pointer-coarse:inline-flex pointer-coarse:items-center pointer-coarse:min-target-touch";

export function DrawerPageLink({
  asChild,
  children,
  href,
  ...rest
}: DrawerPageLinkProps) {
  const ctx = useContext(DrawerContentContext);
  const fallback = useDrawerMessages();
  if (asChild) {
    return (
      <Link
        asChild
        href={href}
        {...rest}
        className={cn(coarse, rest.className)}
      >
        {children}
      </Link>
    );
  }
  return (
    <Link href={href ?? ""} {...rest} className={cn(coarse, rest.className)}>
      {children ?? (ctx.live ? ctx.openAsPageLabel : fallback.openAsPageLabel)}
    </Link>
  );
}

export function DrawerBody({
  className,
  children,
  ref,
  ...rest
}: DrawerBodyProps) {
  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const [scrollable, setScrollable] = useState(false);

  // G-95: a scroll region with no focusable child is itself a tab stop, so keyboard users can scroll it.
  useEffect(() => {
    const el = own.current;
    if (!el) return;
    const measure = () =>
      setScrollable(
        el.scrollHeight > el.clientHeight && !el.querySelector(FOCUSABLE),
      );
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [children]);

  return (
    <div
      tabIndex={scrollable ? 0 : undefined}
      {...rest}
      ref={merged}
      data-slot="drawer-body"
      className={cn(bodyClass, className)}
    >
      {children}
    </div>
  );
}

export function DrawerFooter({ className, ref, ...rest }: DrawerFooterProps) {
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="drawer-footer"
      className={cn(footerClass, className)}
    />
  );
}

export function DrawerClose({ asChild, ...rest }: DrawerCloseProps) {
  const ctx = useContext(DrawerContentContext);
  const marks = {
    "data-slot": "drawer-close-action",
    "data-drawer-close-action": "",
  };
  if (!ctx.live) {
    const Tag = asChild ? Slot : "button";
    return <Tag type={asChild ? undefined : "button"} {...rest} {...marks} />;
  }
  if (ctx.inspector) {
    return <RadixDialog.Close asChild={asChild} {...rest} {...marks} />;
  }
  return <ModalLayerClose asChild={asChild} {...rest} {...marks} />;
}
