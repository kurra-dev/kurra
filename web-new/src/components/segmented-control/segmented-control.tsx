import * as RadixRadioGroup from "@radix-ui/react-radio-group";
import {
  useEffect,
  useId,
  useRef,
  type KeyboardEvent,
  type MouseEvent,
} from "react";

import { CountBadge } from "@/components/count-badge";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { useSegmentedMessages } from "./segmented-control.messages";
import type {
  SegmentedIconOption,
  SegmentedControlProps,
  SegmentedMessages,
  SegmentedOption,
  SegmentedTextOption,
} from "./segmented-control.types";
import {
  collapsedClass,
  countClass,
  fewSegmentClass,
  groupVariants,
  iconSegmentClass,
  innerClass,
  labelClass,
  segmentClass,
  segmentedControlVariants,
} from "./segmented-control.variants";

const MAX_TEXT = 7;
const MAX_ICON = 3;
const MAX_LABEL = 14;
const COLLAPSE_OVER = 4;

type Step = 1 | -1 | "first" | "last";
const STEP: Record<string, Step> = {
  ArrowDown: 1,
  ArrowRight: 1,
  ArrowUp: -1,
  ArrowLeft: -1,
  Home: "first",
  End: "last",
};

const isIcon = (o: SegmentedOption): o is SegmentedIconOption => "icon" in o;

function Segment({
  option,
  variant,
  few,
  unavailable,
  msg,
}: {
  option: SegmentedOption;
  variant: "text" | "icon";
  few: boolean;
  unavailable: { reason: React.ReactNode } | undefined;
  msg: SegmentedMessages;
}) {
  const own = option.unavailable ?? unavailable;
  const count = "count" in option ? option.count : undefined;
  const icon = isIcon(option);

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    // Blocks the click that arrow focus issues on an unavailable segment (CC-27).
    if (own) event.preventDefault();
  };

  const item = (
    <RadixRadioGroup.Item
      data-slot="segmented-control-segment"
      data-unavailable={own ? "" : undefined}
      aria-disabled={own ? true : undefined}
      aria-label={icon ? option.label : undefined}
      value={option.value}
      disabled={option.disabled}
      onClick={handleClick}
      className={cn(
        segmentClass,
        variant === "icon" && iconSegmentClass,
        few && fewSegmentClass,
      )}
    >
      {icon ? (
        option.icon
      ) : (
        <>
          <span
            data-slot="segmented-control-label"
            data-text={option.label}
            aria-hidden={count !== undefined ? true : undefined}
            className={labelClass}
          >
            <span>{option.label}</span>
          </span>
          {count !== undefined ? (
            <>
              <span
                aria-hidden="true"
                data-slot="segmented-control-count"
                className={cn("inline-flex", countClass)}
              >
                <CountBadge count={count} />
              </span>
              <span className="sr-only">
                {msg.labelWithCount(option.label, count)}
              </span>
            </>
          ) : null}
        </>
      )}
    </RadixRadioGroup.Item>
  );

  if (own) {
    return (
      <Tooltip kind="explanation" describedBy="always">
        <TooltipTrigger>{item}</TooltipTrigger>
        <TooltipContent>{own.reason as string}</TooltipContent>
      </Tooltip>
    );
  }
  if (icon) {
    return (
      <Tooltip kind="name" describedBy="never">
        <TooltipTrigger>{item}</TooltipTrigger>
        <TooltipContent>{option.label}</TooltipContent>
      </Tooltip>
    );
  }
  return item;
}

/** Switch a view or filter between 2 to 7 peers, applied at once. */
export function SegmentedControl({
  variant = "text",
  options,
  value,
  defaultValue,
  onValueChange,
  disabled = false,
  unavailable,
  messages,
  className,
  ref,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledby,
  onKeyDownCapture,
  onKeyDown,
  ...rest
}: SegmentedControlProps) {
  const msg = { ...useSegmentedMessages(), ...messages };
  const list = options as readonly SegmentedOption[];
  const id = useId();
  const rootRef = useRef<HTMLDivElement | null>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(ref, rootRef);
  const [current, setCurrent] = useControllableState<string>({
    value,
    defaultValue,
    fallback: list[0]?.value ?? "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- a name for dev errors, not copy
    name: "SegmentedControl value",
  });

  useEffect(() => {
    const max = variant === "icon" ? MAX_ICON : MAX_TEXT;
    if (list.length < 2 || list.length > max) {
      warnOnce(
        `seg-count:${id}`,
        `SegmentedControl holds 2 to ${max} options in the ${variant} variant, found ${list.length} (SEG-01, SEG-07).`,
      );
    }
    if (variant === "text" && list.some((o) => o.label.length > MAX_LABEL)) {
      warnOnce(
        `seg-label:${id}`,
        `SegmentedControl labels are ${MAX_LABEL} characters or fewer (SEG-01).`,
      );
    }
    if (variant === "icon" && list.some((o) => "count" in o)) {
      warnOnce(
        `seg-count-icon:${id}`,
        "An icon segment takes no count (SEG-07).",
      );
    }
  }, [id, list, variant]);

  // SEG-08: one per toolbar, never in a table row.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const toolbar = el.closest('[data-slot="toolbar"], [role="toolbar"]');
    const others = toolbar?.querySelectorAll('[data-slot="segmented-control"]');
    if (others && others.length > 1) {
      warnOnce(
        `seg-toolbar:${id}`,
        "One SegmentedControl per toolbar (SEG-08).",
      );
    }
    if (el.closest('tr, [role="row"]')) {
      warnOnce(
        `seg-row:${id}`,
        "SegmentedControl does not go in a table row (SEG-08).",
      );
    }
  }, [id]);

  const collapsible = variant === "text" && list.length > COLLAPSE_OVER;
  const shape = variant === "icon" ? "icon" : collapsible ? "many" : "few";

  // Arrows, Home and End move focus and select in one step; Radix selects on arrows only.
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
        '[role="radio"]:not(:disabled)',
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
    onKeyDown?.(event);
    event.stopPropagation();
    next.focus();
    next.click();
  };

  const name = { "aria-label": ariaLabel, "aria-labelledby": ariaLabelledby };
  const change = (next: string) => {
    if (next !== "" && next !== current) setCurrent(next);
  };

  return (
    <div
      data-slot="segmented-control"
      data-variant={variant}
      {...rest}
      onKeyDown={onKeyDown}
      ref={mergedRef}
      className={cn(segmentedControlVariants({ variant }), className)}
    >
      <div data-slot="segmented-control-inner" className={innerClass}>
        <RadixRadioGroup.Root
          data-slot="segmented-control-group"
          data-variant={variant}
          data-surface="surface"
          data-unavailable={unavailable ? "" : undefined}
          aria-disabled={unavailable ? true : undefined}
          {...name}
          value={current}
          onValueChange={change}
          disabled={disabled}
          orientation="horizontal"
          onKeyDownCapture={onKeyDownCaptureWrapped}
          className={groupVariants({ shape })}
        >
          {list.map((option) => (
            <Segment
              key={option.value}
              option={option}
              variant={variant}
              few={shape === "few"}
              unavailable={unavailable}
              msg={msg}
            />
          ))}
        </RadixRadioGroup.Root>
        {collapsible ? (
          <div
            data-slot="segmented-control-select"
            className={cn("w-full max-w-form", collapsedClass)}
          >
            <Select
              value={current}
              onValueChange={(v) => v && change(v)}
              disabled={disabled}
            >
              <SelectTrigger {...(name as { "aria-label": string })} />
              <SelectContent>
                {list.map((o) => (
                  <SelectItem
                    key={o.value}
                    value={o.value}
                    disabled={o.disabled || !!(o.unavailable ?? unavailable)}
                  >
                    {(o as SegmentedTextOption).count !== undefined
                      ? msg.labelWithCount(
                          o.label,
                          (o as SegmentedTextOption).count!,
                        )
                      : o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        ) : null}
      </div>
    </div>
  );
}
