import {
  Suspense,
  lazy,
  useEffect,
  useId,
  useRef,
  type KeyboardEvent,
} from "react";

import {
  AnchoredOverlayBody,
  AnchoredOverlayContent,
  AnchoredOverlayFooter,
  AnchoredOverlayHeader,
  AnchoredOverlayTitle,
  useAnchoredOverlay,
} from "@/components/anchored-overlay";
import { Button } from "@/components/button";
import { TextInput } from "@/components/text-input";
import { useContainerWidth, useMergedRef } from "@/hooks";

import { loadCalendar } from "./datetime-picker.preload";
import { zoneName } from "./datetime-picker.zone";
import type { Limits } from "./datetime-picker.time";
import type {
  DateTimePickerMessages,
  DateTimePresetId,
} from "./datetime-picker.types";
import {
  bodyVariants,
  fieldsVariants,
  footerVariants,
  presetsVariants,
  surfaceVariants,
} from "./datetime-picker.variants";

const Calendar = lazy(() =>
  loadCalendar().then((module) => ({ default: module.Calendar })),
);

/** Overlay root width from which two months sit side by side (DTP-09). */
export const TWO_MONTHS_FROM_PX = 720;

export type SurfaceField = {
  key: "time" | "start" | "end";
  label: string;
  value: string;
  invalid: boolean;
  onChange: (text: string) => void;
  onBlur: () => void;
  /** ArrowUp and ArrowDown on a time field step one minute. */
  onStep?: (minutes: 1 | -1) => void;
};

export type SurfaceModel = {
  mode: "single" | "range";
  label: string;
  messages: DateTimePickerMessages;
  limits: Limits;
  presets: readonly DateTimePresetId[];
  activePreset: DateTimePresetId | null;
  onPreset: (id: DateTimePresetId) => void;
  from: number | null;
  to: number | null;
  month: number;
  setMonth: (monthStart: number) => void;
  pick: (dayStart: number) => void;
  fields: SurfaceField[];
  error: string | null;
  summary: string;
  /** The zone's short name at the value, shown after the fields ("UTC"). */
  zoneLabel: string;
  /** The zone control; absent means the zone is fixed. */
  zone?: {
    value: string;
    choices: readonly string[];
    onChange: (zone: string) => void;
  };
  apply: () => void;
  cancel: () => void;
};

const DAY_BUTTON = '[data-slot="datetime-picker-grid"] button[tabindex="0"]';

function Presets({ model, two }: { model: SurfaceModel; two: boolean }) {
  if (model.presets.length === 0) return null;
  return (
    <div
      role="group"
      aria-label={model.messages.dialogLabel}
      data-slot="datetime-picker-presets"
      style={{ rowGap: 2 }}
      className={presetsVariants({ two })}
    >
      {model.presets.map((id) => (
        <Button
          key={id}
          variant="ghost"
          aria-pressed={model.activePreset === id}
          onClick={() => model.onPreset(id)}
          className="justify-start aria-pressed:bg-brand-tint aria-pressed:text-fg-default"
        >
          {model.messages.presetLabel(id)}
        </Button>
      ))}
    </div>
  );
}

function Field({
  field,
  zoneLabel,
}: {
  field: SurfaceField;
  zoneLabel: string;
}) {
  const id = useId();
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (!field.onStep) return;
    if (event.key === "ArrowUp" || event.key === "ArrowDown") {
      event.preventDefault();
      field.onStep(event.key === "ArrowUp" ? 1 : -1);
    }
  };
  return (
    <div
      data-slot={`datetime-picker-${field.key}`}
      className={
        field.key === "time"
          ? "grid w-(--x-dtp-time-w) gap-1"
          : "grid min-w-0 flex-1 gap-1"
      }
    >
      <label htmlFor={id} className="text-small text-fg-muted">
        {field.label}
      </label>
      <TextInput
        id={id}
        value={field.value}
        onValueChange={field.onChange}
        onBlur={field.onBlur}
        onKeyDown={onKeyDown}
        invalid={field.invalid || undefined}
        autoComplete="off"
        spellCheck={false}
        inputMode="numeric"
        className="min-w-0 max-w-none"
        inputClassName={
          field.key === "time"
            ? "text-center text-input-mono"
            : "text-input-mono"
        }
        trailing={
          field.key === "time" ? undefined : (
            <span className="grid place-items-center px-2 text-mono-small text-fg-subtle">
              {zoneLabel}
            </span>
          )
        }
      />
    </div>
  );
}

/**
 * The zone control: a native select (the list holds every IANA zone, and a native list searches by typing and adds no
 * second popover inside this one, G-75). Local and UTC come first.
 */
function ZoneSelect({
  model,
  zone,
}: {
  model: SurfaceModel;
  zone: NonNullable<SurfaceModel["zone"]>;
}) {
  const id = useId();
  const choices = zone.choices.includes(zone.value)
    ? zone.choices
    : [zone.value, ...zone.choices];
  const common = choices.filter((z) => z === "utc" || z === "local");
  const rest = choices.filter((z) => z !== "utc" && z !== "local");
  const option = (z: string) => (
    <option key={z} value={z}>
      {zoneName(z, model.messages)}
    </option>
  );
  return (
    <div data-slot="datetime-picker-zone" className="grid gap-1">
      <label htmlFor={id} className="text-small text-fg-muted">
        {model.messages.zoneLabel}
      </label>
      <select
        id={id}
        value={zone.value}
        onChange={(event) => zone.onChange(event.target.value)}
        className="focus-ring h-control w-full min-w-0 rounded-control border border-solid border-border-control bg-bg-surface px-pad text-body text-fg-default"
      >
        {common.length > 0 ? common.map(option) : null}
        {rest.length > 0 ? (
          <optgroup label={model.messages.zoneLabel}>
            {rest.map(option)}
          </optgroup>
        ) : null}
      </select>
    </div>
  );
}

function SurfaceBody({
  model,
  sheet,
}: {
  model: SurfaceModel;
  sheet: boolean;
}) {
  const { ref, width } = useContainerWidth("vp");
  const two =
    model.mode === "range" &&
    !sheet &&
    width !== null &&
    width >= TWO_MONTHS_FROM_PX;
  const rootRef = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(rootRef, ref);

  // Focus goes to the selected day, else today, once the surface can take it.
  useEffect(() => {
    let frames = 0;
    let frame = 0;
    const tryFocus = () => {
      const target = rootRef.current?.querySelector<HTMLElement>(DAY_BUTTON);
      target?.focus({ preventScroll: true });
      if (target && document.activeElement === target) return;
      if (frames++ < 60) frame = requestAnimationFrame(tryFocus);
    };
    tryFocus();
    return () => cancelAnimationFrame(frame);
  }, []);

  return (
    <div ref={merged} data-months={two ? 2 : 1} className="grid min-h-0 gap-3">
      <AnchoredOverlayHeader>
        <AnchoredOverlayTitle>{model.label}</AnchoredOverlayTitle>
      </AnchoredOverlayHeader>
      <AnchoredOverlayBody className="grid gap-3">
        <div className={bodyVariants({ two, sheet })}>
          <Presets model={model} two={two} />
          <Suspense fallback={<div aria-hidden="true" className="min-h-72" />}>
            <Calendar
              mode={model.mode}
              messages={model.messages}
              from={model.from}
              to={model.to}
              month={model.month}
              onMonthChange={model.setMonth}
              months={two ? 2 : 1}
              limits={model.limits}
              onPick={model.pick}
            />
          </Suspense>
        </div>
        <div className={fieldsVariants({ two })}>
          {model.fields.map((field) => (
            <Field key={field.key} field={field} zoneLabel={model.zoneLabel} />
          ))}
        </div>
        {model.zone ? <ZoneSelect model={model} zone={model.zone} /> : null}
        {model.error ? (
          <p
            role="alert"
            data-slot="datetime-picker-error"
            className="m-0 text-small text-verdict-block"
          >
            {model.error}
          </p>
        ) : null}
      </AnchoredOverlayBody>
      <AnchoredOverlayFooter className={footerVariants()}>
        <span className="min-w-0 text-mono-small text-fg-muted">
          {model.summary}
        </span>
        <span className="flex gap-2">
          <Button onClick={model.cancel}>{model.messages.cancelLabel}</Button>
          <Button onClick={model.apply}>{model.messages.applyLabel}</Button>
        </span>
      </AnchoredOverlayFooter>
    </div>
  );
}

/** The dialog content: presets, header and grids, the time or start and end fields, footer (DTP-03, DTP-09). */
export function PickerSurface({ model }: { model: SurfaceModel }) {
  const overlay = useAnchoredOverlay();
  const sheet = overlay.presentation === "sheet";
  return (
    <AnchoredOverlayContent
      role="dialog"
      aria-label={model.label}
      data-slot="datetime-picker-popover"
      onOpenAutoFocus={(event) => event.preventDefault()}
      className={surfaceVariants({ sheet })}
    >
      <SurfaceBody model={model} sheet={sheet} />
    </AnchoredOverlayContent>
  );
}
