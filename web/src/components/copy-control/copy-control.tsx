import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type FocusEvent,
  type MouseEvent,
  type PointerEvent,
} from "react";

import { ButtonBase, buttonVariants } from "@/components/button";
import type { ButtonBaseProps } from "@/components/button";
import { Icon } from "@/components/icon";
import { useOverlayEscapeClaim } from "@/components/overlay-stack";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { EMPTY_VALUE, useAnnounce, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { useCopyControlMessages } from "./copy-control.messages";
import type {
  CopyControlMessages,
  CopyControlProps,
  CopyControlState,
} from "./copy-control.types";
import {
  copyControlVariants,
  labelledStateClass,
} from "./copy-control.variants";
import { copyControlTimings } from "./copy-control.timings";
import { useInSecretScope } from "./secret-scope";

// Copying with one control ends the Copied state of the previous one (CPY-04).
let lastCopied: { owner: symbol; end: () => void } | null = null;

const NESTED =
  'a[href],button,[role="button"],[role="tab"],[role="menuitem"],[role="option"],[role="link"],[aria-haspopup]';

const isApple = () => {
  const nav = navigator as Navigator & {
    userAgentData?: { platform?: string };
  };
  const hint = nav.userAgentData?.platform || nav.platform || "";
  return /mac|iphone|ipad|ipod/i.test(hint);
};

function legacyCopy(text: string, anchor: HTMLElement | null): boolean {
  const previous = document.activeElement as HTMLElement | null;
  const host = anchor?.parentElement ?? document.body;
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.setAttribute("aria-hidden", "true");
  area.style.cssText =
    "position:absolute;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none";
  let ok: boolean;
  try {
    host.appendChild(area);
    area.select();
    ok =
      typeof document.execCommand === "function" &&
      document.execCommand("copy");
  } catch {
    ok = false;
  } finally {
    area.remove();
    previous?.focus?.({ preventScroll: true });
  }
  return ok;
}

async function writeText(
  text: string,
  anchor: HTMLElement | null,
): Promise<boolean> {
  if (window.isSecureContext !== false && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // fall through to the selection fallback
    }
  }
  return legacyCopy(text, anchor);
}

function selectNode(node: HTMLElement | null | undefined) {
  if (!node) return;
  const selection = window.getSelection();
  if (!selection) return;
  const range = document.createRange();
  range.selectNodeContents(node);
  selection.removeAllRanges();
  selection.addRange(range);
}

type StateBaseProps = ButtonBaseProps & { state: CopyControlState };

// The tooltip trigger above also writes data-state (open or closed); ours is spread last and wins.
function StateBase({ state, ...props }: StateBaseProps) {
  return <ButtonBase {...props} {...{ "data-state": state }} />;
}

export function CopyControl(props: CopyControlProps) {
  const {
    variant = "inline",
    buttonVariant = "secondary",
    showNoun = false,
    value,
    noun,
    valueRef,
    secret = false,
    onStateChange,
    messages: overrides,
    className,
    onClick,
    onBlur,
    onPointerEnter,
    onPointerLeave,
    ref,
    ...rest
  } = props as CopyControlProps & {
    buttonVariant?: "ghost" | "secondary";
    showNoun?: boolean;
  };
  const messages: CopyControlMessages = {
    ...useCopyControlMessages(),
    ...overrides,
  };

  const announce = useAnnounce();
  const inScope = useInSecretScope();
  const own = useRef<HTMLButtonElement>(null);
  const merged = useMergedRef<HTMLButtonElement>(own, ref);
  const messageId = useId();
  const owner = useRef(Symbol("copy-control")).current;
  const [state, setStateValue] = useState<CopyControlState>("idle");
  const stateRef = useRef<CopyControlState>("idle");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const mounted = useRef(true);
  const hovering = useRef(false);
  const latest = useRef({ onStateChange });
  latest.current = { onStateChange };
  const [tipOpen, setTipOpen] = useState(false);
  const [shortcut] = useState(() =>
    isApple() ? messages.shortcutApple : messages.shortcutOther,
  );

  const apply = useCallback((next: CopyControlState) => {
    if (stateRef.current === next) return;
    stateRef.current = next;
    setStateValue(next);
    latest.current.onStateChange?.(next);
  }, []);

  const end = useCallback(() => {
    clearTimeout(timer.current);
    if (lastCopied?.owner === owner) lastCopied = null;
    apply("idle");
  }, [apply, owner]);

  const valueKey = typeof value === "string" ? value : null;
  useEffect(() => {
    end();
  }, [valueKey, end]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      clearTimeout(timer.current);
      if (lastCopied?.owner === owner) lastCopied = null;
    };
  }, [owner]);

  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if (own.current?.parentElement?.closest(NESTED)) {
      warnOnce(
        "copy-control-nested",
        "A copy control is a sibling of its value, never inside a link, button, tab, menu item, option or Popover trigger (CPY-13).",
      );
    }
  }, []);

  const failed = state === "failed";
  useOverlayEscapeClaim({ active: failed, containerRef: own, onEscape: end });

  const empty =
    value === null ||
    value === undefined ||
    value === "" ||
    value === EMPTY_VALUE;
  if (secret && !inScope) {
    if (import.meta.env.DEV) {
      throw new Error(
        "A secret copy control must sit inside SecretCopyScope, in the creation dialog only (CPY-07).",
      );
    }
    return null;
  }
  if (empty) return null;

  const showTip = () => {
    const el = own.current;
    if (!el) return;
    let focused: boolean;
    try {
      focused = document.activeElement === el && el.matches(":focus-visible");
    } catch {
      focused = false;
    }
    if (hovering.current || focused) setTipOpen(true);
  };

  const finish = (ok: boolean) => {
    clearTimeout(timer.current);
    if (ok) {
      if (lastCopied && lastCopied.owner !== owner) lastCopied.end();
      lastCopied = { owner, end };
      apply("copied");
      announce(messages.copiedAnnouncement(noun), {
        key: "copy-control:result",
      });
      timer.current = setTimeout(end, copyControlTimings.copiedMs);
    } else {
      if (lastCopied?.owner === owner) lastCopied = null;
      apply("failed");
      selectNode(valueRef?.current);
      announce(messages.failedAnnouncement(noun), {
        key: "copy-control:result",
      });
      timer.current = setTimeout(end, copyControlTimings.failedMs);
    }
    // The failure text sits in the tooltip only for the standalone form; elsewhere it is the adjacent message.
    if (ok || variant === "standalone") showTip();
  };

  const handleClick = (event: MouseEvent<HTMLElement>) => {
    (onClick as ((e: MouseEvent<HTMLElement>) => void) | undefined)?.(event);
    if (event.defaultPrevented) return;
    if (stateRef.current === "failed") end();
    const text = typeof value === "function" ? value() : (value as string);
    void writeText(text, own.current).then((ok) => {
      if (mounted.current) finish(ok);
    });
  };

  const handleBlur = (event: FocusEvent<HTMLButtonElement>) => {
    onBlur?.(event);
    if (stateRef.current === "failed") end();
  };
  const handleEnter = (event: PointerEvent<HTMLButtonElement>) => {
    hovering.current = true;
    onPointerEnter?.(event);
  };
  const handleLeave = (event: PointerEvent<HTMLButtonElement>) => {
    hovering.current = false;
    onPointerLeave?.(event);
  };

  const labelled = variant === "labelled";
  const shortLabel = showNoun ? messages.copyLabel(noun) : messages.copyShort;
  const name = messages.copyLabel(noun);
  const tipText =
    state === "copied"
      ? messages.copiedLabel
      : failed && variant === "standalone"
        ? messages.failedText(shortcut)
        : name;
  const glyph = (
    which: CopyControlState,
    icon: "copy" | "check" | "warning",
  ) => (
    <span
      className="col-start-1 row-start-1 inline-flex transition-opacity duration-fast ease-std data-[on=false]:opacity-0 motion-reduce:transition-none"
      data-on={state === which}
    >
      <Icon name={icon} size={16} />
    </span>
  );

  const glyphEl = (
    <span
      data-slot="copy-control-glyph"
      aria-hidden="true"
      className="inline-grid size-4 shrink-0 place-items-center"
    >
      {glyph("idle", "copy")}
      {glyph("copied", "check")}
      {glyph("failed", "warning")}
    </span>
  );

  const button = (
    <StateBase
      {...(rest as Omit<StateBaseProps, "state" | "children">)}
      asChild={false}
      state={state}
      leading={labelled ? glyphEl : undefined}
      ref={merged}
      type="button"
      aria-label={name}
      aria-describedby={
        failed && variant !== "standalone"
          ? messageId
          : rest["aria-describedby"]
      }
      data-slot="copy-control"
      data-variant={variant}
      className={cn(
        labelled
          ? cn(buttonVariants({ variant: buttonVariant }), labelledStateClass)
          : copyControlVariants({ variant }),
        className,
      )}
      onClick={handleClick}
      onBlur={handleBlur}
      onPointerEnter={handleEnter}
      onPointerLeave={handleLeave}
    >
      {labelled ? (
        <span
          data-slot="copy-control-label"
          className="inline-grid whitespace-nowrap text-start @max-cq-xs/vp:hidden *:col-start-1 *:row-start-1"
        >
          <span className={cn(state === "copied" && "invisible")}>
            {shortLabel}
          </span>
          {/* A status, not the label: generated content keeps it out of the label's visible text (WCAG 2.5.3); the result is announced. */}
          <span
            aria-hidden="true"
            data-text={messages.copiedLabel}
            className={cn(
              "before:content-[attr(data-text)]",
              state !== "copied" && "invisible",
            )}
          />
        </span>
      ) : (
        glyphEl
      )}
    </StateBase>
  );

  return (
    <>
      <Tooltip
        kind="explanation"
        describedBy="never"
        open={tipOpen}
        onOpenChange={setTipOpen}
      >
        <TooltipTrigger>{button}</TooltipTrigger>
        <TooltipContent>{tipText}</TooltipContent>
      </Tooltip>
      {failed && variant !== "standalone" ? (
        <span
          id={messageId}
          data-slot="copy-control-message"
          className="ms-2 text-small text-verdict-block"
        >
          {messages.failedText(shortcut)}
        </span>
      ) : null}
    </>
  );
}
