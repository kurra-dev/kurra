import { useId, useState } from "react";

import {
  AnchoredOverlay,
  AnchoredOverlayTrigger,
} from "@/components/anchored-overlay";
import { Button } from "@/components/button";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  EMPTY_VALUE,
  useAnnounce,
  useContainerWidth,
  useControllableState,
} from "@/hooks";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { problemMessage, useShared } from "./datetime-picker.shared";
import { PickerSurface, type SurfaceModel } from "./datetime-picker.surface";
import {
  DAY,
  MINUTE,
  fmtDate,
  fmtDateTime,
  fmtMonthDay,
  fmtShortDay,
  floorMinute,
  parseDateTime,
  presetRange,
  rangeProblem,
  readIso,
  resolveZone,
  startOfDay,
  toIso,
  toWall,
  type Reason,
} from "./datetime-picker.time";
import { useZone, zoneName } from "./datetime-picker.zone";
import type {
  DateTimePickerProps,
  DateTimePresetId,
  DateTimeRange,
} from "./datetime-picker.types";
import { dateTimePickerVariants } from "./datetime-picker.variants";

type Props = Extract<DateTimePickerProps, { variant: "range" }>;

const DEFAULT_PRESETS: readonly DateTimePresetId[] = [
  "last-1h",
  "last-24h",
  "last-7d",
  "last-30d",
  "custom",
];
const monthOf = (ms: number) => {
  const d = new Date(ms);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1);
};
const flag = (on: boolean | undefined) => (on ? "" : undefined);

// Whole literals so Tailwind sees them; `@max-[N]` is width < N. The container is the root, never the viewport (DTP-12).
// 14px mono needs 410px for the full text, so 400 to 409 drops to 13px; below 240 the chevron goes and the UTC suffix stays.
const tier = {
  full: "@max-[400px]/x-datetime-trigger:hidden @max-[410px]/x-datetime-trigger:text-mono",
  short: "hidden @max-[400px]/x-datetime-trigger:inline",
  mid: "hidden text-mono @min-[240px]/x-datetime-trigger:@max-[400px]/x-datetime-trigger:inline",
  tiny: "hidden text-mono-small @max-[240px]/x-datetime-trigger:inline",
};

/** The tier the CSS above shows at a container width; null (not measured) is the widest. */
const tierAt = (width: number | null, labelled: boolean) =>
  width === null || width >= 400
    ? "full"
    : labelled
      ? "short"
      : width >= 240
        ? "mid"
        : "tiny";

/** A UTC range with presets: a trigger whose text is chosen by its own width (DTP-12). */
export function RangePicker(props: Props) {
  const {
    variant: _variant,
    value,
    defaultValue,
    onValueChange,
    open: openProp,
    defaultOpen,
    onOpenChange,
    preset: presetProp,
    defaultPreset,
    onPresetChange,
    presets = DEFAULT_PRESETS,
    onInvalidInput,
    timeZone: _timeZone,
    defaultTimeZone: _defaultTimeZone,
    onTimeZoneChange: _onTimeZoneChange,
    timeZones,
    allow: _allow,
    min: _min,
    max: _max,
    maxRangeDays: _maxRangeDays,
    granularity: _granularity,
    now: _now,
    relativeHint: _relativeHint,
    invalid: invalidProp,
    disabled,
    required,
    form,
    name,
    unavailable,
    messages: _messages,
    className,
    style,
    ref,
    onBlur,
    onFocus,
    onKeyDown,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    ...rest
  } = props;
  void [
    _timeZone,
    _defaultTimeZone,
    _onTimeZoneChange,
    _variant,
    _allow,
    _min,
    _max,
    _maxRangeDays,
    _granularity,
    _now,
    _messages,
    _relativeHint,
  ];
  const zone = useZone(props);
  const shared = useShared(props, "past", zone.iana);
  const { messages, dateOnly, limits, nowInstant } = shared;
  const field = useFieldContext();
  const announce = useAnnounce();

  const seeded = value !== undefined || defaultValue !== undefined;
  const [initial] = useState<DateTimeRange>(() => {
    if (defaultValue) return defaultValue;
    return (
      presetRange(defaultPreset ?? "last-24h", nowInstant()) ?? {
        from: null,
        to: null,
      }
    );
  });
  const [val, setVal] = useControllableState<DateTimeRange>({
    value,
    defaultValue: value === undefined ? initial : undefined,
    fallback: { from: null, to: null },
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "DateTimePicker value",
  });
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "DateTimePicker open",
  });
  const [preset, setPreset] = useControllableState<DateTimePresetId | null>({
    value: presetProp,
    defaultValue:
      presetProp === undefined
        ? (defaultPreset ?? (seeded ? null : "last-24h"))
        : undefined,
    fallback: null,
    onChange: onPresetChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "DateTimePicker preset",
  });

  const isDisabled = disabled ?? field?.disabled ?? false;
  const blocked = isDisabled || !!unavailable;
  const open = isOpen && !blocked;
  const fromInstant = readIso(val.from);
  const toInstant = readIso(val.to);
  const fromMs = fromInstant === null ? null : zone.wall(fromInstant);
  const toMs = toInstant === null ? null : zone.wall(toInstant);
  const fmt = dateOnly ? fmtDate : fmtDateTime;
  // The zone's short name at the range start (daylight saving can change it inside a range; the start names it).
  const zlabel = zone.label(fromInstant ?? nowInstant());

  const full =
    fromMs === null || toMs === null
      ? EMPTY_VALUE
      : `${messages.rangeJoin(fmt(fromMs), fmt(toMs))} ${zlabel}`;
  const mid =
    fromMs === null || toMs === null
      ? EMPTY_VALUE
      : `${messages.rangeJoin(fmtShortDay(fromMs), fmtShortDay(toMs))} ${zlabel}`;
  const tiny =
    fromMs === null || toMs === null
      ? EMPTY_VALUE
      : messages.rangeJoin(fmtMonthDay(fromMs), fmtMonthDay(toMs));
  const labelled = preset !== null && preset !== "custom";

  // Draft in the popover: Apply commits, Cancel and Escape discard, presets commit at once (DTP-04).
  const [startText, setStartText] = useState("");
  const [endText, setEndText] = useState("");
  const [from, setFrom] = useState<number | null>(null);
  const [to, setTo] = useState<number | null>(null);
  const [awaitingEnd, setAwaitingEnd] = useState(false);
  const [draftPreset, setDraftPreset] = useState<DateTimePresetId | null>(null);
  const [month, setMonth] = useState(monthOf(limits().nowMs));
  const [error, setError] = useState<string | null>(null);
  const [bad, setBad] = useState<"start" | "end" | null>(null);
  const [wasOpen, setWasOpen] = useState(false);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setFrom(fromMs);
      setTo(toMs);
      setStartText(fromMs === null ? "" : fmt(fromMs));
      setEndText(toMs === null ? "" : fmt(toMs));
      setAwaitingEnd(false);
      setDraftPreset(preset);
      setMonth(monthOf(fromMs ?? limits().nowMs));
      setError(null);
      setBad(null);
    }
  }

  const reject = (
    target: "start" | "end",
    raw: string,
    reason: Reason,
    startMs?: number,
  ) => {
    const message = problemMessage(
      reason,
      messages,
      limits(),
      dateOnly,
      startMs,
      zlabel,
    );
    onInvalidInput?.({ target, text: raw, reason, message });
    setError(message);
    setBad(
      reason === "order" || reason === "retention" || reason === "future"
        ? "end"
        : target,
    );
    return message;
  };

  /** `range` is two instants; the announcement reads them on the zone's wall clock. */
  const commit = (
    range: { from: number; to: number },
    next: DateTimePresetId | null,
  ) => {
    setVal({ from: toIso(range.from), to: toIso(range.to) });
    setPreset(next);
    announce(
      messages.appliedAnnouncement(
        `${messages.rangeJoin(fmt(zone.wall(range.from)), fmt(zone.wall(range.to)))} ${zone.label(range.from)}`,
      ),
      { politeness: "polite", key: "datetime-picker:applied" },
    );
  };

  // A picked end defaults to the end of that day, held to now when only the past is allowed.
  const endOfDayFor = (day: number) => {
    const l = limits();
    const end = day + DAY - MINUTE;
    return l.allow === "past" ? Math.min(end, floorMinute(l.nowMs)) : end;
  };
  const setStart = (ms: number | null) => {
    setFrom(ms);
    setStartText(ms === null ? "" : fmt(ms));
  };
  const setEnd = (ms: number | null) => {
    setTo(ms);
    setEndText(ms === null ? "" : fmt(ms));
  };
  const pick = (day: number) => {
    setError(null);
    setBad(null);
    setDraftPreset("custom");
    if (!awaitingEnd || from === null) {
      setStart(day);
      setEnd(null);
      setAwaitingEnd(true);
      return;
    }
    setAwaitingEnd(false);
    if (day < startOfDay(from)) {
      const oldStart = startOfDay(from);
      setStart(day);
      setEnd(dateOnly ? oldStart : endOfDayFor(oldStart));
    } else {
      setEnd(dateOnly ? day : endOfDayFor(day));
    }
  };

  const fieldBlur = (target: "start" | "end") => () => {
    const raw = (target === "start" ? startText : endText).trim();
    if (raw === "") return;
    const ms = parseDateTime(raw, dateOnly);
    if (ms === null) {
      reject(target, raw, "format");
      return;
    }
    setError(null);
    setBad(null);
    setDraftPreset("custom");
    if (target === "start") setStart(ms);
    else setEnd(ms);
    setAwaitingEnd(false);
    setMonth(monthOf(ms));
  };

  const apply = () => {
    const s = parseDateTime(startText.trim(), dateOnly);
    if (s === null) {
      reject("start", startText, "format");
      return;
    }
    const e = parseDateTime(endText.trim(), dateOnly);
    if (e === null) {
      reject("end", endText, "format");
      return;
    }
    const reason = rangeProblem(s, e, limits());
    if (reason) {
      reject("end", endText, reason, s);
      return;
    }
    commit(
      { from: zone.unwall(s), to: zone.unwall(e) },
      draftPreset === "custom" || draftPreset === null ? "custom" : draftPreset,
    );
    setOpen(false);
  };

  // A zone change keeps the instants: the draft is re-read on the new wall clock and the texts are rewritten.
  const changeZone = (next: string) => {
    const nextIana = resolveZone(next);
    const move = (wall: number | null) =>
      wall === null ? null : toWall(zone.unwall(wall), nextIana);
    const nf = move(from);
    const nt = move(to);
    setFrom(nf);
    setTo(nt);
    if (nf !== null) setStartText(fmt(nf));
    if (nt !== null) setEndText(fmt(nt));
    setError(null);
    setBad(null);
    setMonth(monthOf(nf ?? toWall(nowInstant(), nextIana)));
    zone.setZone(next);
    announce(messages.zoneChangedAnnouncement(zoneName(next, messages)), {
      politeness: "polite",
      key: "datetime-picker:zone",
    });
  };

  const model: SurfaceModel = {
    mode: "range",
    label: messages.rangeDialogLabel,
    messages,
    limits: limits(),
    presets,
    activePreset: draftPreset,
    onPreset: (id) => {
      if (id === "custom") {
        setDraftPreset("custom");
        return;
      }
      const range = presetRange(id, nowInstant());
      if (!range) return;
      commit({ from: Date.parse(range.from!), to: Date.parse(range.to!) }, id);
      setOpen(false);
    },
    from: from === null ? null : startOfDay(from),
    to: to === null ? null : startOfDay(to),
    month,
    setMonth,
    pick,
    fields: [
      {
        key: "start",
        label: messages.startLabel,
        value: startText,
        invalid: bad === "start",
        onChange: setStartText,
        onBlur: fieldBlur("start"),
      },
      {
        key: "end",
        label: messages.endLabel,
        value: endText,
        invalid: bad === "end",
        onChange: setEndText,
        onBlur: fieldBlur("end"),
      },
    ],
    error,
    summary:
      from === null || to === null
        ? ""
        : `${messages.rangeJoin(fmt(from), fmt(to))} ${zlabel}`,
    zoneLabel: zlabel,
    zone: timeZones?.length
      ? {
          value: zone.zone,
          choices: timeZones,
          onChange: changeZone,
        }
      : undefined,
    apply,
    cancel: () => setOpen(false),
  };

  const invalid = invalidProp ?? field?.invalid ?? undefined;
  const summaryId = useId();
  const format = useFormat();
  const { ref: containerRef, width } = useContainerWidth("x-datetime-trigger");
  const shownTier = tierAt(width, labelled);
  const shownText = {
    full,
    short: labelled ? messages.presetLabel(preset) : full,
    mid,
    tiny: `${tiny} ${zlabel}`,
  }[shownTier];
  // The name starts with the summary on screen and keeps the full range (DTP-12, WCAG 2.5.3).
  const summary =
    shownText === full
      ? full
      : format.list([shownText, full], { type: "unit" });
  // The name is the consumer's label plus the summary; a Field label stands in when there is none.
  const labelledby = ariaLabelledby
    ? `${ariaLabelledby} ${summaryId}`
    : !ariaLabel && field
      ? `${field.labelId} ${summaryId}`
      : undefined;

  const trigger = (
    <AnchoredOverlayTrigger asChild>
      <Button
        ref={ref as React.Ref<HTMLButtonElement>}
        id={field?.controlId}
        aria-label={
          labelledby
            ? undefined
            : ariaLabel
              ? `${ariaLabel}: ${summary}`
              : summary
        }
        aria-labelledby={labelledby}
        aria-describedby={field?.describedBy}
        aria-expanded={open}
        aria-invalid={invalid ? true : undefined}
        aria-required={required ? true : undefined}
        disabled={disabled}
        unavailable={unavailable}
        leading={<Icon name="calendar" size={16} />}
        trailing="chevron"
        onBlur={onBlur as never}
        onFocus={onFocus as never}
        onKeyDown={onKeyDown as never}
        data-state={open ? "open" : "closed"}
        data-invalid={flag(!!invalid)}
        className="w-fit min-w-44 max-w-full justify-between @max-[400px]/x-datetime-trigger:w-full @max-[240px]/x-datetime-trigger:gap-1 @max-[240px]/x-datetime-trigger:[&>[data-slot=button-trailing]]:hidden [&>[data-slot=button-label]]:min-w-0 [&>[data-slot=button-label]]:overflow-hidden [&>[data-slot=button-label]]:text-ellipsis"
      >
        <span id={summaryId} hidden>
          {summary}
        </span>
        <span
          data-slot="datetime-picker-summary-full"
          className={cn("font-mono tabular-nums", tier.full)}
        >
          {full}
        </span>
        {labelled ? (
          <span
            data-slot="datetime-picker-summary-short"
            className={tier.short}
          >
            {messages.presetLabel(preset)}
          </span>
        ) : (
          <>
            <span
              data-slot="datetime-picker-summary-short"
              className={tier.mid}
            >
              {mid}
            </span>
            <span
              data-slot="datetime-picker-summary-tiny"
              className={tier.tiny}
            >
              {tiny}{" "}
              <span
                data-slot="datetime-picker-suffix"
                className="text-fg-subtle"
              >
                {zlabel}
              </span>
            </span>
          </>
        )}
      </Button>
    </AnchoredOverlayTrigger>
  );

  return (
    <div
      {...rest}
      data-slot="datetime-picker"
      data-variant="range"
      style={style}
      className={cn(dateTimePickerVariants({ variant: "range" }), className)}
    >
      <AnchoredOverlay owner="datetime" open={open} onOpenChange={setOpen}>
        <div
          ref={containerRef}
          data-slot="datetime-picker-inner"
          className="flex min-w-0"
        >
          <Tooltip kind="explanation" describedBy="never">
            <TooltipTrigger>{trigger}</TooltipTrigger>
            <TooltipContent>{full}</TooltipContent>
          </Tooltip>
        </div>
        <PickerSurface model={model} />
      </AnchoredOverlay>
      {name ? (
        <>
          <input
            type="hidden"
            name={name.from}
            form={form}
            value={val.from ?? ""}
          />
          <input
            type="hidden"
            name={name.to}
            form={form}
            value={val.to ?? ""}
          />
        </>
      ) : null}
    </div>
  );
}
