import * as RadixTooltip from "@radix-ui/react-tooltip";
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type PointerEvent,
  type MouseEvent,
  type FocusEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import {
  useOverlayContainer,
  useOverlayLayer,
} from "@/components/overlay-stack";
import {
  useCoarsePointer,
  useControllableState,
  useIsTruncated,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { ensureKeyTracking, focusMayOpen } from "./focus-gate";
import {
  TooltipContext,
  useTooltipContext,
  type DescribedBy,
  type TooltipKind,
} from "./tooltip-context";
import { tooltipLiveClass, tooltipVariants } from "./tooltip.variants";

export const TOOLTIP_DELAY_MS = 500 as const;
export const TOOLTIP_SKIP_MS = 300 as const;
const LONG_PRESS_MS = 500;
const LONG_PRESS_HIDE_MS = 1500;
const MAX_CHARS = 80;
// Placement constants mirrored from overlay-stack (--overlay-offset, --overlay-margin).
const OFFSET_PX = 4;
const MARGIN_PX = 8;

const DEFAULT_DESCRIBED_BY: Record<TooltipKind, DescribedBy> = {
  name: "never",
  explanation: "always",
  truncated: "open",
};

export type TooltipProviderProps = {
  delayDuration?: number;
  skipDelayDuration?: number;
  children: ReactNode;
};

export function TooltipProvider({
  delayDuration = TOOLTIP_DELAY_MS,
  skipDelayDuration = TOOLTIP_SKIP_MS,
  children,
}: TooltipProviderProps) {
  return (
    <RadixTooltip.Provider
      delayDuration={delayDuration}
      skipDelayDuration={skipDelayDuration}
    >
      {children}
    </RadixTooltip.Provider>
  );
}

type CommonProps = {
  children: ReactNode;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  describedBy?: DescribedBy;
  longPress?: boolean;
};

export type TooltipProps = CommonProps &
  (
    | { kind: "name"; route?: never }
    | { kind?: "explanation"; route?: never }
    | { kind: "truncated"; route: "copy" | "detail" }
  );

const isCut = (el: HTMLElement | null) =>
  !!el &&
  (el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight);

export function Tooltip({
  kind = "explanation",
  describedBy,
  route,
  longPress = false,
  open,
  defaultOpen,
  onOpenChange,
  children,
}: TooltipProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "Tooltip open",
  });
  const [trigger, setTrigger] = useState<HTMLElement | null>(null);
  const [text, setText] = useState("");
  const [contentId, setContentId] = useState("");
  const descriptionId = useId();
  const triggerRef = useRef(trigger);
  triggerRef.current = trigger;

  const request = useCallback(
    (next: boolean) => {
      if (next && kind === "truncated" && !isCut(triggerRef.current)) return;
      setOpen(next);
    },
    [kind, setOpen],
  );
  const layer = useOverlayLayer({
    kind: "tooltip",
    open: isOpen,
    onOpenChange: request,
  });

  useEffect(() => {
    ensureKeyTracking();
  }, []);
  useEffect(() => {
    if (kind === "truncated" && !route) {
      warnOnce(
        "tooltip-route",
        'Tooltip kind="truncated" needs a route: a copy control or the detail view (TIP-11).',
      );
    }
  }, [kind, route]);

  const resolved = describedBy ?? DEFAULT_DESCRIBED_BY[kind];
  const value = useMemo(
    () => ({
      kind,
      describedBy: resolved,
      descriptionId,
      layer,
      trigger,
      setTrigger,
      setText,
      contentId,
      setContentId,
      request,
      longPress,
    }),
    [
      kind,
      resolved,
      descriptionId,
      layer,
      trigger,
      contentId,
      request,
      longPress,
    ],
  );

  return (
    <TooltipContext value={value}>
      <RadixTooltip.Root open={layer.open} onOpenChange={layer.onOpenChange}>
        {children}
      </RadixTooltip.Root>
      {resolved === "always" && text ? (
        <span
          id={descriptionId}
          data-slot="tooltip-description"
          className="sr-only"
        >
          {text}
        </span>
      ) : null}
    </TooltipContext>
  );
}

export type TooltipTriggerProps = { asChild?: true; children: ReactElement };

const NATIVELY_FOCUSABLE = "a[href],button,input,select,textarea,summary";

export function TooltipTrigger({ children }: TooltipTriggerProps) {
  const ctx = useTooltipContext("TooltipTrigger");
  const { ref: truncRef, truncated } = useIsTruncated<HTMLElement>();
  const childProps = children.props as Record<string, unknown> & {
    ref?: React.Ref<HTMLElement>;
  };
  const ref = useMergedRef<HTMLElement>(ctx.setTrigger, truncRef);
  const coarse = useCoarsePointer();
  const { request, kind, longPress } = ctx;
  const pressTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const hideTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const pressed = useRef(false);
  useEffect(
    () => () => {
      clearTimeout(pressTimer.current);
      clearTimeout(hideTimer.current);
    },
    [],
  );

  const el = ctx.trigger;
  useEffect(() => {
    if (!el) return;
    if ((el as HTMLButtonElement).disabled === true) {
      warnOnce(
        "tooltip-disabled",
        "A tooltip on a natively disabled element never opens; use aria-disabled (TIP-07).",
      );
    }
    if (
      el.parentElement?.closest(
        '[role="tooltip"],[data-slot="tooltip-content"]',
      )
    ) {
      warnOnce("tooltip-nested", "A tooltip inside a tooltip (TIP-05).");
    }
    if (el.closest('[data-slot="dialog-title"]')) {
      warnOnce("tooltip-title", "A tooltip on a dialog title (TIP-05).");
    }
    if (el.closest("[data-secret]")) {
      warnOnce("tooltip-secret", "A tooltip on a secret (TIP-10, G-54).");
    }
  }, [el]);

  const ownDescribedBy = childProps["aria-describedby"] as string | undefined;
  const describedProps: Record<string, string | undefined> =
    ctx.describedBy === "never"
      ? { "aria-describedby": ownDescribedBy }
      : ctx.describedBy === "always"
        ? {
            "aria-describedby": [ownDescribedBy, ctx.descriptionId]
              .filter(Boolean)
              .join(" "),
          }
        : {};

  // Radix appends the tip's id to aria-describedby while open. A name tip stays undescribed and an explanation keeps
  // its persistent description (TIP-06): after each open or close, drop that id and leave the rest as the trigger
  // set it.
  const { open } = ctx.layer;
  const { contentId, describedBy, descriptionId } = ctx;
  useLayoutEffect(() => {
    if (!el || describedBy === "open") return;
    const ids = (el.getAttribute("aria-describedby") ?? "")
      .split(/\s+/)
      .filter((id) => id && id !== contentId);
    if (describedBy === "always" && !ids.includes(descriptionId))
      ids.push(descriptionId);
    if (ids.length) el.setAttribute("aria-describedby", ids.join(" "));
    else el.removeAttribute("aria-describedby");
  }, [el, open, contentId, describedBy, descriptionId]);

  const needsTab =
    kind === "truncated" &&
    truncated &&
    childProps.tabIndex === undefined &&
    !(el && el.matches(NATIVELY_FOCUSABLE));

  const onFocus = (event: FocusEvent<HTMLElement>) => {
    // Stop Radix opening on any focus; open only for keyboard focus (TIP-03).
    event.preventDefault();
    if (focusMayOpen(event.currentTarget)) request(true);
  };
  const clearPress = () => clearTimeout(pressTimer.current);
  const onPointerDown = (event: PointerEvent<HTMLElement>) => {
    pressed.current = false;
    clearTimeout(hideTimer.current);
    if (!longPress || !coarse || event.pointerType === "mouse") return;
    clearPress();
    pressTimer.current = setTimeout(() => {
      pressed.current = true;
      request(true);
    }, LONG_PRESS_MS);
  };
  const onPointerUp = () => {
    clearPress();
    if (!pressed.current) return;
    hideTimer.current = setTimeout(() => {
      pressed.current = false;
      request(false);
    }, LONG_PRESS_HIDE_MS);
  };
  const onClick = (event: MouseEvent<HTMLElement>) => {
    if (pressed.current) event.preventDefault();
  };

  return (
    <RadixTooltip.Trigger
      asChild
      ref={ref}
      onFocus={onFocus}
      onPointerDown={onPointerDown}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onClick={onClick}
      {...describedProps}
      {...(needsTab ? { tabIndex: 0 } : {})}
    >
      {children}
    </RadixTooltip.Trigger>
  );
}

export type TooltipContentProps = Omit<ComponentProps<"div">, "children"> & {
  children: string;
  mono?: boolean;
  side?: "top" | "bottom" | "left" | "right";
};

const labelText = (el: HTMLElement): string | null => {
  const label = el.getAttribute("aria-label");
  if (label !== null) return label;
  const ids = el.getAttribute("aria-labelledby");
  if (!ids) return null;
  return ids
    .split(/\s+/)
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ")
    .trim();
};

export function TooltipContent({
  children,
  mono = false,
  side = "top",
  className,
  ref,
  ...props
}: TooltipContentProps) {
  const ctx = useTooltipContext("TooltipContent");
  const container = useOverlayContainer();
  const { setText, setContentId, trigger, kind } = ctx;
  const registerContent = useCallback(
    (node: HTMLDivElement | null) => setContentId(node?.id ?? ""),
    [setContentId],
  );
  const contentRef = useMergedRef<HTMLDivElement>(
    ref as React.Ref<HTMLDivElement>,
    registerContent,
  );

  useLayoutEffect(() => {
    setText(typeof children === "string" ? children : "");
  }, [children, setText]);

  useEffect(() => {
    if (typeof children !== "string") {
      warnOnce(
        "tooltip-text",
        "TooltipContent takes plain text only (TIP-01).",
      );
      return;
    }
    if (kind !== "truncated" && children.length > MAX_CHARS) {
      warnOnce(
        "tooltip-length",
        `A tooltip is at most ${MAX_CHARS} characters (TIP-01).`,
      );
    }
    if (!trigger) return;
    if (kind === "name") {
      const label = labelText(trigger);
      if (label !== null && label.trim() !== children.trim()) {
        warnOnce(
          "tooltip-name",
          'kind="name": the trigger\'s accessible name differs from the tip text (TIP-06).',
        );
      }
    }
    const own = trigger.textContent?.trim();
    if (kind !== "truncated" && own && own === children.trim()) {
      warnOnce(
        "tooltip-repeat",
        "A tooltip repeats the trigger's visible text (TIP-10).",
      );
    }
  }, [children, kind, trigger]);

  return (
    <RadixTooltip.Portal container={container ?? undefined}>
      <RadixTooltip.Content
        {...props}
        {...ctx.layer.surfaceProps}
        ref={contentRef}
        data-slot="tooltip-content"
        data-variant={kind}
        side={side}
        align="center"
        sideOffset={OFFSET_PX}
        collisionPadding={MARGIN_PX}
        className={cn(
          tooltipVariants({ mono }),
          tooltipLiveClass,
          ctx.layer.layerClassName,
          className,
        )}
      >
        {children}
      </RadixTooltip.Content>
    </RadixTooltip.Portal>
  );
}

export type UnavailableTooltipProps = {
  reason: string;
  children: ReactElement;
  side?: "top" | "bottom";
};

export function UnavailableTooltip({
  reason,
  children,
  side,
}: UnavailableTooltipProps) {
  if (typeof reason !== "string") {
    warnOnce(
      "tooltip-reason",
      "UnavailableTooltip takes a string reason (TIP-01).",
    );
  }
  return (
    <Tooltip kind="explanation" describedBy="always">
      <TooltipTrigger>{children}</TooltipTrigger>
      <TooltipContent side={side}>{reason}</TooltipContent>
    </Tooltip>
  );
}
