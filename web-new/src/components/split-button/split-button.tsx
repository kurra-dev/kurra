import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
} from "react";

import { ButtonBase } from "../button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "../dropdown-menu";
import { Icon } from "../icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "../tooltip";
import { useControllableState, useMergedRef, useUnavailable } from "@/hooks";
import type { AccessibleName, Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import { useMenuItemChecks, useSplitButtonChecks } from "./split-button.checks";
import {
  SplitButtonCtx,
  useSplitButton,
  type SplitButtonContext,
} from "./split-button.context";
import {
  splitButtonMainVariants,
  splitButtonTriggerVariants,
  splitButtonVariants,
  type SplitButtonVariant,
} from "./split-button.variants";

export type SplitButtonProps = Omit<
  ComponentProps<"div">,
  "role" | "aria-label" | "aria-labelledby"
> &
  AccessibleName & {
    variant?: SplitButtonVariant;
    /** Both segments focusable and blocked, one shared tooltip (CC-27). */
    unavailable?: Unavailable;
    /** Both segments natively disabled. */
    disabled?: boolean;
  };

const isPromise = (value: unknown): value is Promise<unknown> =>
  typeof (value as { then?: unknown } | null)?.then === "function";

function focusVisible(el: Element): boolean {
  try {
    return el.matches(":focus-visible");
  } catch {
    return true;
  }
}

export function SplitButton({
  variant = "secondary",
  unavailable,
  disabled = false,
  className,
  ref,
  children,
  onFocus,
  ...rest
}: SplitButtonProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const off = disabled ? undefined : unavailable;
  const { blocked, reason } = useUnavailable(off, disabled);
  const reasonId = useId();
  const openMenuRef = useRef<(() => void) | null>(null);
  const [pending, setPending] = useState(false);
  const [loading, setLoading] = useState(false);
  const [tipOpen, setTipOpen] = useState(false);
  const [size, setSize] = useState({ width: 0, offset: 0 });
  useSplitButtonChecks(own, variant);

  // The whole control is measured, not the chevron the menu anchors to (R-37).
  useLayoutEffect(() => {
    const el = own.current;
    if (!el) return;
    const measure = () => {
      const root = el.getBoundingClientRect();
      const trigger = el
        .querySelector('[data-slot="split-button-trigger"]')
        ?.getBoundingClientRect();
      const next = {
        width: root.width,
        offset: trigger ? trigger.left - root.left : 0,
      };
      setSize((prev) =>
        prev.width === next.width && prev.offset === next.offset ? prev : next,
      );
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const value = useMemo<SplitButtonContext>(
    () => ({
      variant,
      unavailable: off,
      disabled,
      measuredWidth: size.width,
      triggerOffset: size.offset,
      reasonId: blocked && reason !== undefined ? reasonId : undefined,
      mainBusy: pending || loading,
      setMainPending: setPending,
      setMainLoading: setLoading,
      openMenuRef,
    }),
    [variant, off, disabled, size, blocked, reason, reasonId, pending, loading],
  );

  const showTip = blocked && reason !== undefined;
  const handleFocus = (event: FocusEvent<HTMLDivElement>) => {
    onFocus?.(event);
    if (showTip && focusVisible(event.target)) setTipOpen(true);
  };

  const root = (
    <div
      {...rest}
      ref={merged}
      role="group"
      data-slot="split-button"
      data-variant={variant}
      {...(blocked ? { "data-unavailable": "", "data-disabled": "" } : {})}
      {...(disabled ? { "data-disabled": "" } : {})}
      className={cn(splitButtonVariants({ variant }), className)}
      onFocus={handleFocus}
    >
      {children}
      {showTip ? (
        <span id={reasonId} data-slot="split-button-reason" className="sr-only">
          {reason}
        </span>
      ) : null}
    </div>
  );

  return (
    <SplitButtonCtx value={value}>
      <Tooltip
        kind="explanation"
        describedBy="never"
        open={showTip && tipOpen}
        onOpenChange={setTipOpen}
      >
        <TooltipTrigger>{root}</TooltipTrigger>
        {showTip ? <TooltipContent>{reason}</TooltipContent> : null}
      </Tooltip>
    </SplitButtonCtx>
  );
}

export type SplitButtonMainProps = Omit<
  ComponentProps<"button">,
  "type" | "onClick" | "disabled" | "children" | "color"
> & {
  loading?: boolean;
  /** One 16px Icon. */
  leading?: ReactNode;
  onClick?: (event: MouseEvent<HTMLElement>) => void | Promise<void>;
  onError?: (error: unknown) => void;
  /** Verb plus object; fixed, never the last used variant (SPB-05). */
  children: ReactNode;
};

export function SplitButtonMain({
  loading,
  leading,
  onClick,
  onKeyDown,
  className,
  ...rest
}: SplitButtonMainProps) {
  const ctx = useSplitButton("SplitButtonMain");
  const { blocked, attrs, block } = useUnavailable(
    ctx.unavailable,
    ctx.disabled,
  );
  const { setMainPending, setMainLoading } = ctx;
  useEffect(() => () => setMainPending(false), [setMainPending]);
  useEffect(() => {
    setMainLoading(!!loading);
    return () => setMainLoading(false);
  }, [loading, setMainLoading]);

  const handleClick = (event: MouseEvent<HTMLElement>) => {
    if (block(event)) return;
    const result = onClick?.(event);
    if (isPromise(result)) {
      setMainPending(true);
      const done = () => setMainPending(false);
      result.then(done, done);
    }
    return result;
  };
  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented || event.key !== "ArrowDown") return;
    if (blocked || ctx.disabled) return;
    event.preventDefault();
    ctx.openMenuRef.current?.();
  };
  return (
    <ButtonBase
      {...rest}
      {...attrs}
      data-slot="split-button-main"
      disabled={ctx.disabled}
      loading={loading}
      // A loading main keeps its label and shows the spinner before it (specimen), in a 16px slot.
      leading={leading ?? (loading ? <span className="size-4" /> : undefined)}
      aria-describedby={ctx.reasonId}
      onClick={handleClick}
      onKeyDown={handleKeyDown}
      className={cn(
        splitButtonMainVariants({ variant: ctx.variant }),
        className,
      )}
    />
  );
}

export type SplitButtonContentProps = {
  side?: "top" | "bottom";
  align?: "start" | "end";
  onEscapeKeyDown?: (event: KeyboardEvent | globalThis.KeyboardEvent) => void;
  onCloseAutoFocus?: (event: Event) => void;
};

export type SplitButtonMenuProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Accessible name of the chevron segment (SPB-03). */
  menuLabel: string;
  contentProps?: SplitButtonContentProps;
  /** 2 to 5 DropdownMenuItem elements. */
  children: ReactNode;
};

export function SplitButtonMenu({
  open,
  defaultOpen,
  onOpenChange,
  menuLabel,
  contentProps,
  children,
}: SplitButtonMenuProps) {
  const ctx = useSplitButton("SplitButtonMenu");
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "SplitButtonMenu open",
  });
  const { blocked, attrs, block } = useUnavailable(
    ctx.unavailable,
    ctx.disabled,
  );
  useMenuItemChecks(children);

  const { openMenuRef } = ctx;
  const openMenu = useCallback(() => setOpen(true), [setOpen]);
  useLayoutEffect(() => {
    openMenuRef.current = openMenu;
    return () => {
      openMenuRef.current = null;
    };
  }, [openMenuRef, openMenu]);

  const align = contentProps?.align ?? "start";
  // Radix anchors to the chevron: shift a start-aligned menu back to the whole control's edge.
  const alignOffset = align === "start" ? -ctx.triggerOffset : 0;
  const stop = <E extends { preventDefault: () => void }>(event: E) => {
    if (blocked) event.preventDefault();
  };

  return (
    <DropdownMenu open={isOpen} onOpenChange={setOpen}>
      <DropdownMenuTrigger
        asChild
        onPointerDown={(event: PointerEvent<HTMLButtonElement>) => stop(event)}
        onKeyDown={(event: KeyboardEvent<HTMLButtonElement>) => {
          if (["Enter", " ", "ArrowDown", "ArrowUp"].includes(event.key)) {
            stop(event);
          }
        }}
        onClick={(event: MouseEvent<HTMLButtonElement>) => void block(event)}
      >
        <ButtonBase
          {...attrs}
          data-slot="split-button-trigger"
          aria-label={menuLabel}
          aria-describedby={ctx.reasonId}
          disabled={ctx.disabled || ctx.mainBusy}
          className={splitButtonTriggerVariants({ variant: ctx.variant })}
        >
          <Icon name={isOpen ? "chevron-up" : "chevron-down"} size={16} />
        </ButtonBase>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align={align}
        side={contentProps?.side}
        onEscapeKeyDown={contentProps?.onEscapeKeyDown as never}
        onCloseAutoFocus={contentProps?.onCloseAutoFocus}
        {...({ alignOffset } as object)}
        style={
          { "--x-split-button-w": `${ctx.measuredWidth}px` } as CSSProperties
        }
        className="min-w-[var(--x-split-button-w)] max-w-menu"
      >
        {children}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
