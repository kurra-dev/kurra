import { useEffect, useId, useRef, useState } from "react";

import {
  AnchoredOverlay,
  AnchoredOverlayTrigger,
} from "@/components/anchored-overlay";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { TextInput } from "@/components/text-input";
import {
  useAnnounce,
  useCoarsePointer,
  useControllableState,
  useMergedRef,
} from "@/hooks";
import { relativeTimeFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { problemMessage, useShared } from "./datetime-picker.shared";
import { useZone, zoneName } from "./datetime-picker.zone";
import { PickerSurface, type SurfaceModel } from "./datetime-picker.surface";
import {
  DAY,
  HOUR,
  MINUTE,
  fmtDateTime,
  fmtDate,
  fmtTime,
  instantProblem,
  parseDateTime,
  parseTime,
  presetInstant,
  readIso,
  resolveZone,
  startOfDay,
  toIso,
  toWall,
  type Reason,
} from "./datetime-picker.time";
import type {
  DateTimePickerProps,
  DateTimePresetId,
  UtcTimestamp,
} from "./datetime-picker.types";
import {
  dateTimePickerVariants,
  innerVariants,
} from "./datetime-picker.variants";

type Props = Extract<DateTimePickerProps, { variant?: "single" }>;

const monthOf = (ms: number) => {
  const d = new Date(ms);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1);
};

function relative(ms: number, nowMs: number): string {
  const rtf = relativeTimeFormat({ numeric: "auto" });
  const diff = ms - nowMs;
  const abs = Math.abs(diff);
  if (abs >= DAY) return rtf.format(Math.round(diff / DAY), "day");
  if (abs >= HOUR) return rtf.format(Math.round(diff / HOUR), "hour");
  return rtf.format(Math.round(diff / MINUTE), "minute");
}

/** One UTC date and time: a typed field with a UTC suffix and a calendar popover (expiry). */
export function SinglePicker(props: Props) {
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
    presets = [],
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
    relativeHint = false,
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
  ];
  const zone = useZone(props);
  const shared = useShared(props, "any", zone.iana);
  const { messages, dateOnly, limits, nowInstant } = shared;
  const field = useFieldContext();
  const announce = useAnnounce();
  const coarse = useCoarsePointer();
  const suffixId = useId();
  const hintId = useId();
  const inputRef = useRef<HTMLInputElement | null>(null);
  const mergedRef = useMergedRef<HTMLInputElement>(
    inputRef,
    ref as React.Ref<HTMLInputElement>,
  );

  const [val, setVal] = useControllableState<UtcTimestamp | null>({
    value,
    defaultValue,
    fallback: null,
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
    defaultValue: defaultPreset,
    fallback: null,
    onChange: onPresetChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "DateTimePicker preset",
  });

  const valueInstant = readIso(val);
  const valueMs = valueInstant === null ? null : zone.wall(valueInstant);
  const zlabel = zone.label(valueInstant ?? nowInstant());
  const show = (ms: number | null) =>
    ms === null ? "" : dateOnly ? fmtDate(ms) : fmtDateTime(ms);
  const [text, setText] = useState(show(valueMs));
  const [parseFailed, setParseFailed] = useState(false);
  useEffect(() => {
    setText(show(valueMs));
    setParseFailed(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- follows the value and the zone only
  }, [val, dateOnly, zone.iana]);

  const isDisabled = disabled ?? field?.disabled ?? false;
  const blocked = isDisabled || !!unavailable;
  const open = isOpen && !blocked;
  const invalid = invalidProp ?? (parseFailed ? true : undefined);

  const reject = (
    target: "single",
    raw: string,
    reason: Reason,
    startMs?: number,
  ): string => {
    const message = problemMessage(
      reason,
      messages,
      limits(),
      dateOnly,
      startMs,
      zlabel,
    );
    onInvalidInput?.({ target, text: raw, reason, message });
    return message;
  };

  /** `ms` is a wall clock in the zone (a preset passes its instant through `wall`). */
  const commit = (ms: number, nextPreset: DateTimePresetId | null) => {
    const iso = toIso(zone.unwall(ms));
    setVal(iso);
    setPreset(nextPreset);
    setText(show(ms));
    setParseFailed(false);
    announce(
      messages.appliedAnnouncement(
        `${show(ms)} ${zone.label(zone.unwall(ms))}`,
      ),
      {
        politeness: "polite",
        key: "datetime-picker:applied",
      },
    );
  };

  const handleBlur = (event: React.FocusEvent<HTMLInputElement>) => {
    onBlur?.(event);
    const raw = event.currentTarget.value.trim();
    if (raw === "") {
      if (val !== null) {
        setVal(null);
        setPreset(null);
      }
      setParseFailed(false);
      return;
    }
    const ms = parseDateTime(raw, dateOnly);
    if (ms === null) {
      setParseFailed(true);
      reject("single", raw, "format");
      return;
    }
    const reason = instantProblem(ms, limits());
    if (reason) {
      setParseFailed(true);
      reject("single", raw, reason);
      return;
    }
    if (toIso(zone.unwall(ms)) === val) {
      setText(show(ms));
      setParseFailed(false);
    } else commit(ms, null);
  };

  // Draft inside the popover: Apply commits it, Cancel and Escape discard it (DTP-04).
  const [draftDay, setDraftDay] = useState<number | null>(null);
  const [draftTime, setDraftTime] = useState("00:00");
  const [month, setMonth] = useState(monthOf(limits().nowMs));
  const [error, setError] = useState<string | null>(null);
  const [timeBad, setTimeBad] = useState(false);
  const [wasOpen, setWasOpen] = useState(false);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      const v = valueMs;
      setDraftDay(v === null ? null : startOfDay(v));
      setDraftTime(v === null ? "00:00" : fmtTime(v));
      setMonth(monthOf(v ?? limits().nowMs));
      setError(null);
      setTimeBad(false);
    }
  }

  const stepTime = (minutes: 1 | -1) => {
    const at = parseTime(draftTime) ?? 0;
    const next = (at + minutes + 1440) % 1440;
    setDraftTime(
      `${String(Math.floor(next / 60)).padStart(2, "0")}:${String(next % 60).padStart(2, "0")}`,
    );
    setTimeBad(false);
  };

  const apply = () => {
    if (draftDay === null) {
      setError(reject("single", "", "format"));
      return;
    }
    const minutes = dateOnly ? 0 : parseTime(draftTime);
    if (minutes === null) {
      setTimeBad(true);
      setError(reject("single", draftTime, "format"));
      return;
    }
    const ms = draftDay + minutes * MINUTE;
    const reason = instantProblem(ms, limits());
    if (reason) {
      setError(reject("single", fmtDateTime(ms), reason));
      return;
    }
    commit(ms, null);
    setOpen(false);
  };

  // A zone change keeps the instant: the draft day and the text are re-read on the new wall clock.
  const changeZone = (next: string) => {
    const nextIana = resolveZone(next);
    if (draftDay !== null) {
      const at = parseTime(draftTime) ?? 0;
      const moved = toWall(zone.unwall(draftDay + at * MINUTE), nextIana);
      setDraftDay(startOfDay(moved));
      if (!dateOnly) setDraftTime(fmtTime(moved));
      setMonth(monthOf(moved));
    }
    setError(null);
    setTimeBad(false);
    zone.setZone(next);
    announce(messages.zoneChangedAnnouncement(zoneName(next, messages)), {
      politeness: "polite",
      key: "datetime-picker:zone",
    });
  };

  const model: SurfaceModel = {
    mode: "single",
    label: messages.dialogLabel,
    messages,
    limits: limits(),
    presets,
    activePreset: preset,
    onPreset: (id) => {
      const iso = presetInstant(id, nowInstant());
      if (iso === null) return;
      commit(zone.wall(Date.parse(iso)), id);
      setOpen(false);
    },
    from: draftDay,
    to: null,
    month,
    setMonth,
    pick: (day) => {
      setDraftDay(day);
      setError(null);
    },
    fields: dateOnly
      ? []
      : [
          {
            key: "time",
            label: messages.timeLabel,
            value: draftTime,
            invalid: timeBad,
            onChange: (t) => {
              setDraftTime(t);
              setTimeBad(false);
            },
            onBlur: () => {
              if (parseTime(draftTime) === null && draftTime.trim() !== "") {
                setTimeBad(true);
              }
            },
            onStep: stepTime,
          },
        ],
    error,
    summary:
      draftDay === null
        ? ""
        : `${dateOnly ? fmtDate(draftDay) : `${fmtDate(draftDay)} ${draftTime}`} ${zlabel}`,
    zoneLabel: zlabel,
    zone: timeZones?.length
      ? { value: zone.zone, choices: timeZones, onChange: changeZone }
      : undefined,
    apply,
    cancel: () => setOpen(false),
  };

  const hint =
    relativeHint && valueMs !== null
      ? messages.relativeHint(relative(valueInstant as number, nowInstant()))
      : null;

  const control = (
    <>
      <TextInput
        ref={mergedRef}
        value={text}
        onValueChange={setText}
        onBlur={handleBlur}
        onFocus={onFocus as never}
        onKeyDown={onKeyDown as never}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledby}
        aria-describedby={hint ? `${suffixId} ${hintId}` : suffixId}
        invalid={invalid}
        required={required}
        disabled={disabled}
        unavailable={unavailable}
        placeholder={dateOnly ? "YYYY-MM-DD" : "YYYY-MM-DD HH:mm"}
        autoComplete="off"
        inputMode="numeric"
        spellCheck={false}
        data-state={open ? "open" : "closed"}
        className="min-w-0 max-w-none flex-1"
        inputClassName="text-input-mono"
      />
    </>
  );

  return (
    <div
      {...rest}
      data-slot="datetime-picker"
      data-variant="single"
      style={style}
      className={cn(dateTimePickerVariants({ variant: "single" }), className)}
    >
      <div
        data-slot="datetime-picker-inner"
        className={innerVariants({ variant: "single" })}
      >
        {control}
        {/* The field stays outside the overlay: the sheet and popper branches are different trees and would remount it. */}
        <AnchoredOverlay
          owner="datetime"
          align="end"
          open={open}
          onOpenChange={setOpen}
        >
          <AnchoredOverlayTrigger
            asChild
            onClick={() => {
              if (!coarse) inputRef.current?.focus();
            }}
          >
            <IconButton
              variant="secondary"
              aria-label={messages.openCalendarLabel}
              aria-expanded={open}
              disabled={disabled}
              unavailable={unavailable}
              data-state={open ? "open" : "closed"}
            >
              <Icon name="calendar" size={16} />
            </IconButton>
          </AnchoredOverlayTrigger>
          <PickerSurface model={model} />
        </AnchoredOverlay>
        <span
          id={suffixId}
          data-slot="datetime-picker-suffix"
          className="self-center text-mono-small text-fg-subtle"
        >
          {zlabel}
        </span>
      </div>
      {hint ? (
        <p
          id={hintId}
          data-slot="datetime-picker-hint"
          className="m-0 text-small text-fg-muted"
        >
          {hint}
        </p>
      ) : null}
      {name ? (
        <input type="hidden" name={name} form={form} value={val ?? ""} />
      ) : null}
    </div>
  );
}
