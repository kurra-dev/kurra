import { useMemo, useRef } from "react";

import { CountBadge } from "@/components/count-badge";
import { MultiSelect } from "@/components/multi-select";
import {
  DateTimePicker,
  timeZoneChoices,
  type DateTimePresetId,
  type DateTimeRange,
} from "@/components/datetime-picker";

import { useActivityMessages } from "./activity.messages";
import type { PeriodPreset, PeriodState } from "./activity-state";
import type { FilterOption } from "./filter-options";

const toPreset = (id: string): PeriodPreset | null => {
  const m = /^last-(1h|24h|7d|30d)$/.exec(id);
  return m ? (m[1] as PeriodPreset) : null;
};

const PRESETS: readonly DateTimePresetId[] = [
  "last-1h",
  "last-24h",
  "last-7d",
  "last-30d",
  "custom",
];

/**
 * The period filter: the design system's range picker. A relative period (the default is the last 24 hours) shows
 * its own name; a custom range shows its bounds in the chosen time zone. What the picker emits is settled in one
 * place (a preset writes `period`, a custom range writes `from` and `to`), so the URL never holds a computed
 * "last 7 days" instant. The zone is a search preference (local, UTC or any IANA zone), not part of the URL.
 */
export function PeriodFilter({
  state,
  shown,
  onChange,
  zone,
  onZoneChange,
}: {
  state: PeriodState;
  /** The bounds to display (a relative period ends at its anchor). */
  shown: { from?: string; to?: string };
  onChange: (next: PeriodState) => void;
  zone: string;
  onZoneChange: (zone: string) => void;
}) {
  const t = useActivityMessages();
  const presetId: DateTimePresetId =
    state.kind === "preset"
      ? (`last-${state.id}` as DateTimePresetId)
      : "custom";
  // The picker commits the range and then the preset (only when it changed): read both, decide once.
  const current = useRef(presetId);
  current.current = presetId;
  const pending = useRef<{
    range: DateTimeRange;
    preset?: DateTimePresetId | null;
  } | null>(null);
  const flush = () => {
    const p = pending.current;
    pending.current = null;
    if (!p) return;
    const id = p.preset === undefined ? current.current : p.preset;
    const preset = id ? toPreset(id) : null;
    if (preset) onChange({ kind: "preset", id: preset });
    else
      onChange({
        kind: "range",
        from: p.range.from ?? undefined,
        to: p.range.to ?? undefined,
      });
  };
  const choices = useMemo(() => timeZoneChoices(), []);
  return (
    <DateTimePicker
      variant="range"
      aria-label={t.filterPeriod}
      allow="past"
      presets={PRESETS}
      value={{ from: shown.from ?? null, to: shown.to ?? null }}
      preset={presetId}
      onValueChange={(range) => {
        pending.current = { range };
        queueMicrotask(flush);
      }}
      onPresetChange={(id) => {
        if (pending.current) pending.current.preset = id;
      }}
      timeZone={zone}
      onTimeZoneChange={onZoneChange}
      timeZones={choices}
    />
  );
}

/**
 * A multi-value filter: the shared toolbar-filter multi-select (it applies when its popup closes, MSL-06) with a
 * count of the selected values, as the Search page's Ecosystem filter.
 */
export function FilterMulti({
  label,
  options,
  value,
  onValueChange,
  badge = true,
}: {
  label: string;
  options: readonly FilterOption[];
  value: readonly string[];
  onValueChange: (value: readonly string[]) => void;
  /** The count beside the label; off where the toolbar's own width (200px per filter) has no room for it. */
  badge?: boolean;
}) {
  const t = useActivityMessages();
  return (
    <div
      data-slot="activity-filter"
      className="flex min-w-0 items-center gap-2 whitespace-nowrap"
    >
      <span
        className="shrink-0 text-small whitespace-nowrap text-fg-muted"
        aria-hidden="true"
      >
        {label}
      </span>
      {badge ? (
        <CountBadge count={value.length} hideZero aria-hidden="true" />
      ) : null}
      {/* The root is w-full of a content-sized flex item, which collapses it: give it a width. */}
      <MultiSelect
        variant="filter"
        display="summary"
        className="w-32 min-w-24"
        aria-label={label}
        placeholder={t.anyValue}
        options={options.map((o) => ({ value: o.value, label: o.label }))}
        value={[...value]}
        onValueChange={onValueChange}
      />
    </div>
  );
}
