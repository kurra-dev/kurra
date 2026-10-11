import { Slot } from "@radix-ui/react-slot";
import {
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerDescription,
  ModalLayerTitle,
  ModalLayerTrigger,
} from "@/components/overlay-stack";
import { suppressTooltipFocus } from "@/components/tooltip";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  DialogContentContext,
  DialogRootContext,
  type ContentCtx,
} from "./dialog.context";
import { useDialogMessages } from "./dialog.messages";
import type {
  DialogBodyProps,
  DialogCloseProps,
  DialogContentProps,
  DialogDescriptionProps,
  DialogFooterProps,
  DialogHeaderProps,
  DialogInitialFocus,
  DialogProps,
  DialogSurfaceProps,
  DialogTitleProps,
  DialogTriggerProps,
} from "./dialog.types";
import {
  bodyClass,
  dialogMotion,
  dialogPlacement,
  dialogVariants,
  footerClass,
  headerClass,
} from "./dialog.variants";

const CLOSE_PART = '[data-dialog-part="close"]';
const FIELD =
  'input:not([type="hidden"]):not([disabled]),select:not([disabled]),textarea:not([disabled]),[role="combobox"]:not([disabled]),[contenteditable="true"]';
const FOCUSABLE = `a[href],button:not([disabled]),${FIELD},[tabindex]:not([tabindex="-1"])`;

/** Modal dialog root. Always modal; mounted only through the overlay stack. */
export function Dialog({
  open,
  defaultOpen,
  onOpenChange,
  children,
}: DialogProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer warning label, not shown to people
    name: "Dialog open",
  });
  const value = useMemo(() => ({ open: isOpen }), [isOpen]);
  return (
    <DialogRootContext.Provider value={value}>
      <ModalLayer kind="dialog" open={isOpen} onOpenChange={setOpen}>
        {children}
      </ModalLayer>
    </DialogRootContext.Provider>
  );
}

export function DialogTrigger(props: DialogTriggerProps) {
  return <ModalLayerTrigger data-slot="dialog-trigger" {...props} />;
}

function pickInitial(
  node: HTMLElement,
  initialFocus: DialogInitialFocus,
): HTMLElement | null {
  if (typeof initialFocus === "object") return initialFocus.current;
  if (initialFocus === "primary") {
    return node.querySelector<HTMLElement>(
      '[data-slot="dialog-footer"] [data-variant="primary"]',
    );
  }
  if (initialFocus === "cancel") {
    return node.querySelector<HTMLElement>("[data-dialog-close-action]");
  }
  const field = node
    .querySelector('[data-slot="dialog-body"]')
    ?.querySelector<HTMLElement>(FIELD);
  if (field) return field;
  const first = Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE)).find(
    (el) => !el.matches('[data-variant^="danger"]') && !el.matches(CLOSE_PART),
  );
  return first ?? node.querySelector<HTMLElement>(CLOSE_PART);
}

function checkContent(node: HTMLElement, scoped: boolean) {
  if (!import.meta.env.DEV) return;
  if (!node.querySelector('[data-slot="dialog-title"]')) {
    warnOnce(
      "dialog-title",
      "A Dialog needs a DialogTitle: a verb and an object (DLG-08).",
    );
  }
  if (
    scoped &&
    !node.querySelector(
      '[data-slot="dialog-scope"],[data-slot="dialog-description"]',
    )
  ) {
    warnOnce(
      "dialog-scoped",
      "A scoped Dialog names its target in DialogHeader `scope` or in DialogDescription (DLG-08, G-50).",
    );
  }
  const body = node.querySelector('[data-slot="dialog-body"]');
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
        "dialog-fields",
        "A Dialog holds at most 5 fields; move a longer form to a page or a Drawer (DLG-11).",
      );
    }
    if (body.querySelector("table")) {
      warnOnce(
        "dialog-table",
        "A Dialog body does not hold a table; use a page or a Drawer (DLG-11).",
      );
    }
  }
  const primaries = node.querySelectorAll(
    '[data-slot="dialog-footer"] [data-variant="primary"]',
  );
  const footer = node.querySelector('[data-slot="dialog-footer"]');
  if (
    primaries.length > 1 ||
    (primaries.length === 1 &&
      footer &&
      footer.querySelector("[data-variant]") &&
      !lastFooterControl(footer)?.contains(primaries[0] ?? null))
  ) {
    warnOnce(
      "dialog-primary",
      "A Dialog footer has Cancel then one primary action, last (DLG-03, G-71).",
    );
  }
}

/** The last visible child of the footer: an unavailable button sits in a tooltip host followed by an sr-only description. */
function lastFooterControl(footer: Element): Element | null {
  const kids = Array.from(footer.children).filter(
    (el) => el.getAttribute("data-slot") !== "tooltip-description",
  );
  return kids[kids.length - 1] ?? null;
}

export function DialogContent({
  size: sizeProp,
  loading = false,
  dirty = false,
  containsSecret = false,
  dismissible = true,
  initialFocus = "first-field",
  scoped = false,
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
}: DialogContentProps) {
  const size = sizeProp ?? "md";
  const m = { ...useDialogMessages(), ...messages };
  const nodeRef = useRef<HTMLDivElement | null>(null);
  const [titleId, setTitleId] = useState("");
  const [descriptionId, setDescriptionId] = useState("");
  const registerTitle = useCallback(
    (node: HTMLElement | null) => setTitleId(node?.id ?? ""),
    [],
  );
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

  const guarded = dirty || containsSecret || !dismissible;
  const ctx = useMemo<ContentCtx>(
    () => ({
      live: true,
      size,
      titleId,
      descriptionId,
      registerTitle,
      registerDescription,
      closeLabel: m.closeLabel,
    }),
    [
      size,
      titleId,
      descriptionId,
      registerTitle,
      registerDescription,
      m.closeLabel,
    ],
  );

  return (
    <DialogContentContext.Provider value={ctx}>
      <ModalLayerContent
        {...rest}
        ref={merged}
        data-slot="dialog-content"
        data-size={size}
        data-density="comfortable"
        data-loading={loading ? "" : undefined}
        aria-busy={loading ? true : undefined}
        aria-describedby={
          rest["aria-describedby"] ?? (descriptionId || undefined)
        }
        onEscapeKeyDown={(event) => {
          onEscapeKeyDown?.(event);
          if (!dismissible) event.preventDefault();
        }}
        onPointerDownOutside={(event) => {
          onPointerDownOutside?.(event);
          if (guarded) event.preventDefault();
        }}
        onInteractOutside={(event) => {
          onInteractOutside?.(event);
          if (guarded) event.preventDefault();
        }}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event);
          if (!event.defaultPrevented) suppressTooltipFocus(250);
        }}
        onOpenAutoFocus={(event) => {
          onOpenAutoFocus?.(event);
          if (event.defaultPrevented) return;
          event.preventDefault();
          const node = nodeRef.current;
          if (!node) return;
          (pickInitial(node, initialFocus) ?? node).focus({
            preventScroll: true,
          });
        }}
        className={cn(
          dialogVariants({ size }),
          dialogPlacement,
          dialogMotion,
          className,
        )}
      >
        {children}
      </ModalLayerContent>
    </DialogContentContext.Provider>
  );
}

/** @internal Panel skin shared with confirm-dialog; also draws a static dialog. Positioning is the caller's. */
export function DialogSurface({
  size: sizeProp,
  className,
  children,
  ref,
  ...rest
}: DialogSurfaceProps) {
  const size = sizeProp ?? "md";
  return (
    <div
      role="dialog"
      aria-modal="true"
      {...rest}
      ref={ref}
      data-slot="dialog-content"
      data-size={size}
      data-density="comfortable"
      className={cn(dialogVariants({ size }), className)}
    >
      {children}
    </div>
  );
}

export function DialogHeader({
  scope,
  className,
  children,
  ref,
  ...rest
}: DialogHeaderProps) {
  const ctx = useContext(DialogContentContext);
  const fallback = useDialogMessages();
  const close = (
    <IconButton
      aria-label={ctx.live ? ctx.closeLabel : fallback.closeLabel}
      data-dialog-part="close"
      className="shrink-0"
    >
      <Icon name="close" size={16} />
    </IconButton>
  );
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="dialog-header"
      className={cn(headerClass, className)}
    >
      <div className="min-w-0 flex-1">
        {children}
        {scope ? (
          <div
            data-slot="dialog-scope"
            className="mt-1 flex flex-wrap items-center gap-2 text-small"
          >
            {scope}
          </div>
        ) : null}
      </div>
      {ctx.live ? (
        <ModalLayerClose data-slot="dialog-close" asChild>
          {close}
        </ModalLayerClose>
      ) : (
        close
      )}
    </div>
  );
}

const titleClass = "m-0 text-sub text-fg-default wrap-anywhere";

export function DialogTitle({
  level = 2,
  asChild,
  className,
  ref,
  ...rest
}: DialogTitleProps) {
  const ctx = useContext(DialogContentContext);
  const merged = useMergedRef<HTMLElement>(ref as never, ctx.registerTitle);
  if (!ctx.live) {
    const Tag = asChild ? Slot : (`h${level}` as "h2");
    return (
      <Tag
        {...rest}
        ref={ref}
        data-slot="dialog-title"
        className={cn(titleClass, className)}
      />
    );
  }
  return (
    <ModalLayerTitle
      {...rest}
      ref={merged as never}
      level={level}
      asChild={asChild}
      data-slot="dialog-title"
      className={cn(titleClass, className)}
    />
  );
}

const descriptionClass = "mt-1 text-small text-fg-muted";

export function DialogDescription({
  asChild,
  className,
  ref,
  ...rest
}: DialogDescriptionProps) {
  const ctx = useContext(DialogContentContext);
  const merged = useMergedRef<HTMLElement>(
    ref as never,
    ctx.registerDescription,
  );
  if (!ctx.live) {
    const Tag = asChild ? Slot : "p";
    return (
      <Tag
        {...rest}
        ref={ref}
        data-slot="dialog-description"
        className={cn(descriptionClass, className)}
      />
    );
  }
  return (
    <ModalLayerDescription
      {...rest}
      ref={merged as never}
      asChild={asChild}
      data-slot="dialog-description"
      className={cn(descriptionClass, className)}
    />
  );
}

export function DialogBody({
  className,
  children,
  ref,
  ...rest
}: DialogBodyProps) {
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
      data-slot="dialog-body"
      className={cn(bodyClass, className)}
    >
      {children}
    </div>
  );
}

export function DialogFooter({ className, ref, ...rest }: DialogFooterProps) {
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="dialog-footer"
      className={cn(footerClass, className)}
    />
  );
}

export function DialogClose({ asChild, ...rest }: DialogCloseProps) {
  const ctx = useContext(DialogContentContext);
  if (!ctx.live) {
    const Tag = asChild ? Slot : "button";
    return (
      <Tag
        type={asChild ? undefined : "button"}
        {...rest}
        data-slot="dialog-close-action"
        data-dialog-close-action=""
      />
    );
  }
  return (
    <ModalLayerClose
      {...rest}
      asChild={asChild}
      data-slot="dialog-close-action"
      data-dialog-close-action=""
    />
  );
}
