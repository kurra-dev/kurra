import { Slot } from "@radix-ui/react-slot";
import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Skeleton } from "@/components/skeleton";
import { suppressTooltipFocus } from "@/components/tooltip";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  AnchoredOverlay,
  AnchoredOverlayClose,
  AnchoredOverlayContent,
  AnchoredOverlayTrigger,
  useAnchoredOverlay,
  type AnchoredAlign,
  type AnchoredCloseReason,
} from "../anchored-overlay";
import {
  ContentCtx,
  RootCtx,
  useRoot,
  type ContentContext,
  type RootContext,
} from "./popover-context";
import { popoverMessages, type PopoverMessages } from "./popover.messages";
import {
  bodyClass,
  closeClass,
  descriptionClass,
  errorClass,
  errorGlyphClass,
  footerClass,
  loadingClass,
  popoverContentVariants,
  titleClass,
  titleWithCloseClass,
} from "./popover.variants";

export type PopoverVariant = "content" | "form";

const FOCUSABLE =
  'a[href],button:not([disabled]),input:not([disabled]):not([type="hidden"]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';
const CONTROLS = "input:not([type=hidden]),select,textarea";
const MAX_FOCUSABLE = 6;
const MAX_FORM_CONTROLS = 2;
const MAX_LOADING_ROWS = 6;
const LOADING_WIDTHS = [60, 90, 70] as const;

export type PopoverProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  children?: ReactNode;
};

/** Reads the close reason from the anchored root so a close that returns focus to the trigger gates the tooltip (TIP-03). */
function ReasonBridge({
  target,
}: {
  target: RefObject<RefObject<AnchoredCloseReason | null> | null>;
}) {
  const api = useAnchoredOverlay();
  useLayoutEffect(() => {
    target.current = api.closeReasonRef;
  });
  return null;
}

export function Popover({
  open: openProp,
  defaultOpen,
  onOpenChange,
  children,
}: PopoverProps) {
  const reasonRef = useRef<RefObject<AnchoredCloseReason | null> | null>(null);
  const [open, setOpenState] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: (next) => {
      if (!next) {
        const reason = reasonRef.current?.current ?? null;
        if (
          reason === null ||
          reason === "escape" ||
          reason === "select" ||
          reason === "programmatic"
        ) {
          suppressTooltipFocus();
        }
      }
      onOpenChange?.(next);
    },
    name: "Popover open",
  });
  const [titleId, setTitleId] = useState<string | undefined>();
  const [descriptionId, setDescriptionId] = useState<string | undefined>();
  const [hasClose, setHasClose] = useState(false);
  const [align, setAlign] = useState<AnchoredAlign>("start");
  const [minInline, setMinInline] = useState(0);

  useEffect(() => {
    if (!open) setMinInline(0);
  }, [open]);
  const lockInline = useCallback(
    (width: number) => setMinInline((prev) => Math.max(prev, width)),
    [],
  );

  const value = useMemo<RootContext>(
    () => ({
      open,
      setOpen: setOpenState,
      titleId,
      setTitleId,
      descriptionId,
      setDescriptionId,
      hasClose,
      setHasClose,
      setAlign,
      minInline,
      lockInline,
    }),
    [
      open,
      setOpenState,
      titleId,
      descriptionId,
      hasClose,
      minInline,
      lockInline,
    ],
  );
  return (
    <RootCtx.Provider value={value}>
      <AnchoredOverlay
        owner="popover"
        presentation="popper"
        align={align}
        open={open}
        onOpenChange={setOpenState}
      >
        <ReasonBridge target={reasonRef} />
        {children}
      </AnchoredOverlay>
    </RootCtx.Provider>
  );
}

export type PopoverTriggerProps = Omit<ComponentProps<"button">, "children"> & {
  asChild?: boolean;
  children: ReactNode;
};

export function PopoverTrigger({
  asChild = false,
  children,
  ...props
}: PopoverTriggerProps) {
  useRoot("PopoverTrigger");
  const shared = { "data-slot": "popover-trigger", ...props };
  return asChild ? (
    <AnchoredOverlayTrigger asChild {...shared}>
      {children as ReactElement}
    </AnchoredOverlayTrigger>
  ) : (
    <AnchoredOverlayTrigger {...shared}>{children}</AnchoredOverlayTrigger>
  );
}

export type PopoverContentProps = Omit<ComponentProps<"div">, "role"> & {
  variant?: PopoverVariant;
  /** Preferred side. anchored-overlay picks bottom or top by fit (see HANDOFFS). */
  side?: "top" | "right" | "bottom" | "left";
  align?: AnchoredAlign;
  messages?: Partial<PopoverMessages>;
  onOpenAutoFocus?: (event: Event) => void;
  onCloseAutoFocus?: (event: Event) => void;
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onPointerDownOutside?: (event: Event) => void;
  onFocusOutside?: (event: Event) => void;
  onInteractOutside?: (event: Event) => void;
} & Partial<AccessibleName>;

/** Shift+Tab from the first item (or the surface itself) closes and leaves for the trigger (POP-03); anchored-overlay moves the focus, this closes. */
function useShiftTabOut(node: HTMLElement | null) {
  const api = useAnchoredOverlay();
  const { close, open, triggerElement } = api;
  useEffect(() => {
    if (!node || !open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Tab" || !event.shiftKey) return;
      const active = document.activeElement;
      if (!active || !node.contains(active)) return;
      const tabbables = Array.from(
        node.querySelectorAll<HTMLElement>(FOCUSABLE),
      );
      if (tabbables.indexOf(active as HTMLElement) > 0) return;
      // Move focus first: closing unmounts anchored-overlay's own Tab handler before it runs.
      event.preventDefault();
      (triggerElement as HTMLElement | null)?.focus?.({
        preventScroll: true,
      });
      close("tab");
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [node, open, close, triggerElement]);
}

export function PopoverContent({
  variant = "content",
  side,
  align = "start",
  messages,
  className,
  style,
  ref,
  children,
  onCloseAutoFocus,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  ...rest
}: PopoverContentProps) {
  void side;
  const root = useRoot("PopoverContent");
  const { setAlign, minInline, open } = root;
  const [node, setNode] = useState<HTMLElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, setNode);
  useLayoutEffect(() => setAlign(align), [align, setAlign]);
  // anchored-overlay owns data-variant (its skin); the popover variant is mirrored on the element (CC-20).
  useLayoutEffect(() => {
    node?.setAttribute("data-variant", variant);
  }, [node, variant]);
  useShiftTabOut(node);

  const labelledBy = ariaLabelledBy ?? (ariaLabel ? undefined : root.titleId);
  const m = useMemo(() => ({ ...popoverMessages, ...messages }), [messages]);
  const ctx = useMemo<ContentContext>(() => ({ messages: m, node }), [m, node]);

  useEffect(() => {
    if (!node || !open || !import.meta.env.DEV) return;
    // Title and description register in a layout effect: check after the settled commit.
    const timer = setTimeout(() => {
      if (
        !node.getAttribute("aria-label") &&
        !node.getAttribute("aria-labelledby")
      ) {
        warnOnce(
          "popover-name",
          "A popover is a dialog and needs a name: aria-label, aria-labelledby or a PopoverTitle (POP-02).",
        );
      }
      const focusable = Array.from(
        node.querySelectorAll<HTMLElement>(FOCUSABLE),
      ).filter(
        (el) =>
          !el.closest('[data-slot="popover-close"]') &&
          el.getAttribute("data-slot") !== "popover-body",
      );
      if (node.querySelector('[data-variant="primary"]')) {
        warnOnce(
          "popover-primary",
          "A popover holds no primary button; use a dialog (POP-06).",
        );
      }
      if (
        node.querySelector(
          '[data-variant="danger"],[data-variant="danger-solid"]',
        )
      ) {
        warnOnce(
          "popover-danger",
          "A popover holds no destructive control (POP-06, G-61).",
        );
      }
      if (focusable.length > MAX_FOCUSABLE) {
        warnOnce(
          "popover-focusable",
          `A popover holds at most ${MAX_FOCUSABLE} focusable elements; use a dialog (POP-06).`,
        );
      }
      if (
        variant === "form" &&
        node.querySelectorAll(CONTROLS).length > MAX_FORM_CONTROLS
      ) {
        warnOnce(
          "popover-form",
          `A form popover holds at most ${MAX_FORM_CONTROLS} controls; use a dialog (POP-06).`,
        );
      }
      if (
        variant === "form" &&
        !node.querySelector('[data-slot="popover-close"]')
      ) {
        warnOnce(
          "popover-form-close",
          "A form popover should offer a PopoverClose.",
        );
      }
      if (node.querySelector("[data-secret]")) {
        warnOnce(
          "popover-secret",
          "A popover never shows a secret (POP-09, G-53).",
        );
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [node, open, variant]);

  const name = {
    "aria-label": ariaLabel,
    "aria-labelledby": labelledBy,
  } as AccessibleName;
  // onCloseAutoFocus is owned by anchored-overlay (focus returns per close reason, then the tooltip gate).
  void onCloseAutoFocus;
  return (
    <AnchoredOverlayContent
      data-slot="popover-content"
      {...rest}
      role="dialog"
      {...name}
      aria-describedby={rest["aria-describedby"] ?? root.descriptionId}
      ref={merged}
      data-variant={variant}
      className={cn(popoverContentVariants({ variant }), className)}
      style={{
        ...(minInline > 0 ? { minWidth: `${minInline}px` } : null),
        ...style,
      }}
    >
      <ContentCtx.Provider value={ctx}>{children}</ContentCtx.Provider>
    </AnchoredOverlayContent>
  );
}

export type PopoverCloseProps = ComponentProps<"button"> & {
  asChild?: boolean;
};

// IconButton owns its data-slot; the close part is named on the same element after mount.
const markClose = (element: HTMLElement | null) =>
  element?.setAttribute("data-slot", "popover-close");

export function PopoverClose({
  asChild,
  className,
  children,
  ...props
}: PopoverCloseProps) {
  const root = useRoot("PopoverClose");
  const content = useContext(ContentCtx);
  const { setHasClose } = root;
  useLayoutEffect(() => {
    setHasClose(true);
    return () => setHasClose(false);
  }, [setHasClose]);
  const label = content?.messages.closeLabel ?? popoverMessages.closeLabel;
  if (asChild) {
    return (
      <AnchoredOverlayClose asChild data-slot="popover-close" {...props}>
        {children as ReactElement}
      </AnchoredOverlayClose>
    );
  }
  return (
    <AnchoredOverlayClose asChild>
      <IconButton
        ref={markClose}
        aria-label={label}
        {...(props as Record<string, unknown>)}
        className={cn(closeClass, className)}
      >
        <Icon name="close" size={16} />
      </IconButton>
    </AnchoredOverlayClose>
  );
}

function useRegisteredId(
  given: string | undefined,
  register: (id: string | undefined) => void,
) {
  const generated = useId();
  const id = given ?? generated;
  useLayoutEffect(() => {
    register(id);
    return () => register(undefined);
  }, [id, register]);
  return id;
}

export type PopoverTitleProps = ComponentProps<"h3"> & {
  level?: 2 | 3 | 4 | 5 | 6;
  asChild?: boolean;
};

export function PopoverTitle({
  level = 3,
  asChild,
  id: idProp,
  className,
  ...props
}: PopoverTitleProps) {
  const root = useContext(RootCtx);
  const noop = useCallback(() => {}, []);
  const id = useRegisteredId(idProp, root?.setTitleId ?? noop);
  const Comp = asChild ? Slot : (`h${level}` as "h3");
  return (
    <Comp
      data-slot="popover-title"
      {...props}
      id={id}
      className={cn(
        titleClass,
        root?.hasClose && titleWithCloseClass,
        className,
      )}
    />
  );
}

export type PopoverDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};

export function PopoverDescription({
  asChild,
  id: idProp,
  className,
  ...props
}: PopoverDescriptionProps) {
  const root = useContext(RootCtx);
  const noop = useCallback(() => {}, []);
  const id = useRegisteredId(idProp, root?.setDescriptionId ?? noop);
  const Comp = asChild ? Slot : "p";
  return (
    <Comp
      data-slot="popover-description"
      {...props}
      id={id}
      className={cn(descriptionClass, className)}
    />
  );
}

type BodyStatus =
  | { status?: "ready"; error?: never; loadingRows?: never }
  | { status: "loading"; error?: never; loadingRows?: number }
  | {
      status: "error";
      error: { message: ReactNode; onRetry?: () => void };
      loadingRows?: never;
    };

export type PopoverBodyProps = ComponentProps<"div"> & BodyStatus;

/** A scroll region takes a tab stop only while it overflows, so a keyboard can scroll it. */
function useOverflows(ref: RefObject<HTMLElement | null>): boolean {
  const [overflows, setOverflows] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setOverflows(el.scrollHeight > el.clientHeight + 1);
    measure();
    const resize =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(measure);
    resize?.observe(el);
    const mutation = new MutationObserver(measure);
    mutation.observe(el, {
      childList: true,
      subtree: true,
      characterData: true,
    });
    return () => {
      resize?.disconnect();
      mutation.disconnect();
    };
  }, [ref]);
  return overflows;
}

export function PopoverBody({
  status = "ready",
  error,
  loadingRows = 3,
  className,
  children,
  ref,
  ...props
}: PopoverBodyProps) {
  const root = useContext(RootCtx);
  const content = useContext(ContentCtx);
  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, own);
  const lock = root?.lockInline;
  const surface = content?.node;
  // The inline size never shrinks after loading (G-83): lock the loading width for the open session.
  useLayoutEffect(() => {
    if (status === "loading" && surface && lock) {
      lock(Math.round(surface.getBoundingClientRect().width));
    }
  }, [status, surface, lock]);
  const scrollable = useOverflows(own);
  const rows = Math.min(Math.max(Math.floor(loadingRows), 1), MAX_LOADING_ROWS);
  const m = content?.messages ?? popoverMessages;
  return (
    <div
      data-slot="popover-body"
      {...props}
      ref={merged}
      tabIndex={scrollable ? 0 : undefined}
      aria-busy={status === "loading" ? true : undefined}
      data-loading={status === "loading" ? "" : undefined}
      className={cn(bodyClass, className)}
    >
      {status === "loading" ? (
        <div className={loadingClass}>
          {Array.from({ length: rows }, (_, i) => (
            <Skeleton
              key={i}
              emphasized={i === 0}
              className={i === 0 ? "h-4" : undefined}
              style={{ width: `${LOADING_WIDTHS[i % LOADING_WIDTHS.length]}%` }}
            />
          ))}
        </div>
      ) : status === "error" && error ? (
        <div className={errorClass}>
          <span className={errorGlyphClass}>
            <Icon name="error" size={16} />
          </span>
          <span className="min-w-0 flex-1">{error.message}</span>
          {error.onRetry ? (
            <Button variant="ghost" onClick={error.onRetry}>
              {m.retryLabel}
            </Button>
          ) : null}
        </div>
      ) : (
        children
      )}
    </div>
  );
}

export type PopoverFooterProps = ComponentProps<"div">;

export function PopoverFooter({ className, ...props }: PopoverFooterProps) {
  return (
    <div
      data-slot="popover-footer"
      {...props}
      className={cn(footerClass, className)}
    />
  );
}
