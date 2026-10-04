import * as RadixRadioGroup from "@radix-ui/react-radio-group";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from "react";

import { Icon, type IconName } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  useAnnounce,
  useContainerWidth,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { useLensSwitcherMessages } from "./lens-switcher.messages";
import type {
  LensId,
  LensOption,
  LensSwitcherMessages,
  LensSwitcherProps,
} from "./lens-switcher.types";
import { labelClass, segmentClass, trackClass } from "./lens-switcher.variants";

const ORDER: readonly LensId[] = ["list", "table", "timeline"];
const GLYPH: Record<LensId, IconName> = {
  list: "list",
  table: "table",
  timeline: "clock",
};
const ICON_ONLY_UNDER_PX = 480;
const COUNT_WINDOW_MS = 3000;

type Step = 1 | -1 | "first" | "last";
const STEP: Record<string, Step> = {
  ArrowDown: 1,
  ArrowRight: 1,
  ArrowUp: -1,
  ArrowLeft: -1,
  Home: "first",
  End: "last",
};

function Segment({
  option,
  label,
  iconOnly,
  checked,
}: {
  option: LensOption;
  label: string;
  iconOnly: boolean;
  checked: boolean;
}) {
  const [open, setOpen] = useState(false);
  const own = option.unavailable;
  const enabled = own !== undefined || iconOnly;

  const item = (
    <RadixRadioGroup.Item
      data-slot="lens-switcher-segment"
      // The tooltip trigger would overwrite data-state with its open state (CC-19).
      data-state={checked ? "checked" : "unchecked"}
      // The tooltip's focus handler prevents default, which stops Radix recording the tab stop.
      tabIndex={checked ? 0 : -1}
      data-unavailable={own ? "" : undefined}
      aria-disabled={own ? true : undefined}
      value={option.id}
      onClick={(event: MouseEvent<HTMLButtonElement>) => {
        // Blocks the click that arrow focus issues on an unavailable lens (CC-27).
        if (own) event.preventDefault();
      }}
      className={segmentClass}
    >
      <Icon name={GLYPH[option.id]} size={16} />
      <span
        data-slot="lens-switcher-label"
        data-t={label}
        className={labelClass}
      >
        <span>{label}</span>
      </span>
    </RadixRadioGroup.Item>
  );

  return (
    <Tooltip
      kind={own ? "explanation" : "name"}
      describedBy={own ? "always" : "never"}
      open={enabled && open}
      onOpenChange={setOpen}
    >
      <TooltipTrigger>{item}</TooltipTrigger>
      {enabled ? (
        <TooltipContent>{own ? (own.reason as string) : label}</TooltipContent>
      ) : null}
    </Tooltip>
  );
}

/** Switch how one dataset is presented: List, Table or Timeline. The lens lives in the URL. */
export function LensSwitcher({
  lenses,
  value,
  onValueChange,
  selectionCount = 0,
  resultCount,
  messages,
  className,
  ref,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledby,
  onKeyDownCapture,
  ...rest
}: LensSwitcherProps) {
  const defaults = useLensSwitcherMessages();
  const msg: LensSwitcherMessages = useMemo(
    () => ({ ...defaults, ...messages }),
    [defaults, messages],
  );
  const announce = useAnnounce();
  const { ref: vpRef, width } = useContainerWidth("vp");
  const rootRef = useRef<HTMLDivElement | null>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(ref, rootRef, vpRef);
  const iconOnly = width !== null && width < ICON_ONLY_UNDER_PX;
  const pending = useRef<{ before: number | undefined } | null>(null);
  const pendingTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const name =
    ariaLabelledby !== undefined
      ? { "aria-labelledby": ariaLabelledby }
      : { "aria-label": ariaLabel ?? msg.groupLabel };

  useEffect(() => {
    const ids = lenses.map((l) => l.id);
    if (ids.length < 2 || ids.length > 4) {
      warnOnce(
        "lns-count",
        `LensSwitcher holds 2 to 4 lenses, found ${ids.length} (LNS-01).`,
      );
    }
    if (new Set(ids).size !== ids.length) {
      warnOnce("lns-dup", "LensSwitcher lens ids are unique (LNS-01).");
    }
    const rank = ids.map((id) => ORDER.indexOf(id));
    if (rank.some((r, i) => i > 0 && r < (rank[i - 1] as number))) {
      warnOnce(
        "lns-order",
        "LensSwitcher lenses go in the order list, table, timeline (LNS-08).",
      );
    }
  }, [lenses]);

  useEffect(() => {
    if (rootRef.current?.parentElement?.closest('[data-surface="subtle"]')) {
      warnOnce(
        "lns-surface",
        "LensSwitcher on a --bg-subtle host: the track disappears (LNS placement, G-15).",
      );
    }
  }, []);

  useEffect(() => () => clearTimeout(pendingTimer.current), []);

  // The result count is announced once, only when it differs from before the change.
  useEffect(() => {
    const p = pending.current;
    if (!p || resultCount === undefined || resultCount === p.before) return;
    pending.current = null;
    announce(msg.resultCountAnnouncement(resultCount), {
      key: "lens-switcher:count",
    });
  }, [resultCount, announce, msg]);

  const change = (next: string) => {
    const id = next as LensId;
    if (id === value) return;
    const option = lenses.find((l) => l.id === id);
    if (!option || option.unavailable) return;
    const parts = [msg.selectedAnnouncement(msg.lensLabels[id])];
    if (selectionCount > 0) parts.push(msg.selectionClearedAnnouncement);
    announce(parts.join(". "), { key: "lens-switcher:change" });
    pending.current = { before: resultCount };
    clearTimeout(pendingTimer.current);
    pendingTimer.current = setTimeout(() => {
      pending.current = null;
    }, COUNT_WINDOW_MS);
    onValueChange?.(id);
  };

  // Arrows, Home and End move focus and select in one step; unavailable lenses take focus only.
  const onKeyDownCaptureWrapped = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDownCapture?.(event);
    if (event.defaultPrevented) return;
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey)
      return;
    const target = event.target as HTMLElement;
    if (target.getAttribute("role") !== "radio") return;
    const step = STEP[event.key];
    if (step === undefined) return;
    const radios = [
      ...event.currentTarget.querySelectorAll<HTMLButtonElement>(
        '[role="radio"]',
      ),
    ];
    const from = radios.indexOf(target as HTMLButtonElement);
    if (from < 0) return;
    const ends = radios.filter(
      (r) => r.getAttribute("aria-disabled") !== "true",
    );
    const next =
      step === "first"
        ? ends[0]
        : step === "last"
          ? ends[ends.length - 1]
          : radios[(from + step + radios.length) % radios.length];
    if (!next) return;
    event.preventDefault();
    event.stopPropagation();
    next.focus();
    next.click();
  };

  return (
    <RadixRadioGroup.Root
      data-slot="lens-switcher"
      data-surface="subtle"
      {...(rest as object)}
      {...name}
      ref={mergedRef}
      value={value}
      onValueChange={change}
      orientation="horizontal"
      onKeyDownCapture={onKeyDownCaptureWrapped}
      className={cn(trackClass, className)}
    >
      {lenses.map((option, i) => (
        <Segment
          key={`${option.id}:${i}`}
          option={option}
          label={msg.lensLabels[option.id]}
          iconOnly={iconOnly}
          checked={option.id === value}
        />
      ))}
    </RadixRadioGroup.Root>
  );
}
