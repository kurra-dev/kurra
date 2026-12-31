// The controls the rows hand to settings-inheritance: a switch, and a severity picker.
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { SegmentedControl } from "@/components/segmented-control";
import type { SettingControlContext } from "@/components/settings-inheritance";
import { Switch } from "@/components/switch";

import { useState } from "react";

import { Button } from "@/components/button";
import { InlineValidation } from "@/components/inline-validation";
import { TextInput } from "@/components/text-input";

import {
  MIN_AGE_ECOSYSTEMS,
  NO_FLOOR,
  SEVERITIES,
  decodeOverrides,
  encodeOverrides,
  severityRank,
} from "./policy-model";
import {
  MAX_PATTERNS,
  MAX_PATTERN_LENGTH,
  MODES,
  decodeModes,
  decodePatterns,
  encodeModes,
  encodePatterns,
  modeRank,
  type Mode,
} from "./verification-model";

/** The ecosystems in `list` that `map` lacks, ordered by display name. */
const addableByName = (
  list: readonly string[],
  map: Readonly<Record<string, unknown>>,
  name: (eco: string) => string,
) =>
  list
    .filter((e) => map[e] === undefined)
    .sort((a, b) => name(a).localeCompare(name(b)));

type SeverityLabels = {
  /** The visible name of a severity level, or of the no-minimum option. */
  severityLabel: (value: string) => string;
  /** Why an option below the organization's minimum can't be chosen. */
  belowMinimum: string;
};

export const switchControl = (reason: string) =>
  function SwitchControl(ctx: SettingControlContext) {
    return (
      <Switch
        id={ctx.id}
        name={ctx.name}
        variant="inline"
        stateText
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        checked={ctx.value === true}
        unavailable={ctx.readOnly ? { reason } : undefined}
        onCheckedChange={(on) => ctx.onValueChange(on)}
      />
    );
  };

/**
 * A tenant's severity: four options, so a segmented control (SEL-01 sends fewer than five to one). `min` disables every
 * option below the organization's minimum.
 */
export const severityControl = (
  opts: { min?: string; reason: string } & SeverityLabels,
) =>
  function SeverityControl(ctx: SettingControlContext) {
    const { severityLabel } = opts;
    const min = opts.min ? severityRank(opts.min) : -1;
    const below = (v: string) =>
      severityRank(v) < min
        ? { unavailable: { reason: opts.belowMinimum } }
        : {};
    return (
      <SegmentedControl
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={String(ctx.value)}
        unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v)}
        options={[
          {
            value: SEVERITIES[0],
            label: severityLabel(SEVERITIES[0]),
            ...below(SEVERITIES[0]),
          },
          {
            value: SEVERITIES[1],
            label: severityLabel(SEVERITIES[1]),
            ...below(SEVERITIES[1]),
          },
          {
            value: SEVERITIES[2],
            label: severityLabel(SEVERITIES[2]),
            ...below(SEVERITIES[2]),
          },
          {
            value: SEVERITIES[3],
            label: severityLabel(SEVERITIES[3]),
            ...below(SEVERITIES[3]),
          },
        ]}
      />
    );
  };

/** The organization's minimum: the four severities plus "No minimum", five options. */
export const floorControl = (
  reason: string,
  severityLabel: SeverityLabels["severityLabel"],
) =>
  function FloorControl(ctx: SettingControlContext) {
    return (
      <Select
        value={String(ctx.value)}
        onValueChange={(v) => {
          if (v !== null) ctx.onValueChange(v);
        }}
      >
        <SelectTrigger
          id={ctx.id}
          aria-labelledby={ctx["aria-labelledby"]}
          aria-describedby={ctx["aria-describedby"]}
          unavailable={ctx.readOnly ? { reason } : undefined}
        />
        <SelectContent>
          <SelectItem value={NO_FLOOR}>{severityLabel(NO_FLOOR)}</SelectItem>
          {SEVERITIES.map((s) => (
            <SelectItem key={s} value={s}>
              {severityLabel(s)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  };

/** A number of days, where 0 turns the check off. At tenant level `min` is the organization's floor; empty is `notSet`. */
export const daysControl = (opts: {
  min: number;
  reason: string;
  unit: string;
  notSet: string;
}) =>
  function DaysControl(ctx: SettingControlContext) {
    const n =
      typeof ctx.value === "number" && ctx.value >= 0 ? ctx.value : null;
    return (
      <NumberInput
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={n}
        min={opts.min}
        unit={opts.unit}
        unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v ?? opts.notSet)}
      />
    );
  };

/** A tenant's pick of a few values (block or allow; off, report or block). */
export const choiceControl = (
  values: readonly [string, string, ...string[]],
  label: (value: string) => string,
  reason: string,
) =>
  function ChoiceControl(ctx: SettingControlContext) {
    const [first, second, ...rest] = values;
    return (
      <SegmentedControl
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={String(ctx.value)}
        unavailable={ctx.readOnly ? { reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v)}
        options={[
          { value: first, label: label(first) },
          { value: second, label: label(second) },
          ...rest.map((v) => ({ value: v, label: label(v) })),
        ]}
      />
    );
  };

/** The organization's pick: the two values plus "Not set", which removes the key. */
export const optionalChoiceControl = (
  notSet: string,
  values: readonly [string, string],
  label: (value: string) => string,
  reason: string,
) =>
  function OptionalChoiceControl(ctx: SettingControlContext) {
    return (
      <Select
        value={String(ctx.value)}
        onValueChange={(v) => {
          if (v !== null) ctx.onValueChange(v);
        }}
      >
        <SelectTrigger
          id={ctx.id}
          aria-labelledby={ctx["aria-labelledby"]}
          aria-describedby={ctx["aria-describedby"]}
          unavailable={ctx.readOnly ? { reason } : undefined}
        />
        <SelectContent>
          {[notSet, ...values].map((v) => (
            <SelectItem key={v} value={v}>
              {label(v)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  };

type OverridesLabels = {
  ecosystemName: (eco: string) => string;
  daysLabel: (eco: string) => string;
  removeLabel: (eco: string) => string;
  removeBlocked: string;
  addLabel: string;
  none: string;
  unit: string;
  reason: string;
};

/**
 * The per-ecosystem days: one row per ecosystem that has a value, plus a menu to add another. `floors` is the least a
 * row may hold; `fixed` rows (the organization sets them) can't be removed. The value is the encoded map.
 */
export const overridesControl = (
  opts: {
    floors: Readonly<Record<string, number>>;
    fixed: readonly string[];
  } & OverridesLabels,
) =>
  function OverridesControl(ctx: SettingControlContext) {
    const map = decodeOverrides(ctx.value);
    const set = (next: Record<string, number>) =>
      ctx.onValueChange(encodeOverrides(next));
    const rows = MIN_AGE_ECOSYSTEMS.filter((e) => map[e] !== undefined);
    const addable = addableByName(MIN_AGE_ECOSYSTEMS, map, opts.ecosystemName);
    return (
      <div
        id={ctx.id}
        role="group"
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        className="flex min-w-0 flex-col gap-2"
      >
        {rows.length === 0 && ctx.readOnly ? <span>{opts.none}</span> : null}
        {rows.map((eco) => (
          <div key={eco} className="flex items-center gap-2">
            <span className="min-w-20">{opts.ecosystemName(eco)}</span>
            <NumberInput
              aria-label={opts.daysLabel(eco)}
              value={map[eco] ? map[eco] : null}
              min={opts.floors[eco] ?? 0}
              unit={opts.unit}
              unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
              onValueChange={(v) => set({ ...map, [eco]: v ?? 0 })}
            />
            {ctx.readOnly ? null : (
              <IconButton
                aria-label={opts.removeLabel(opts.ecosystemName(eco))}
                unavailable={
                  opts.fixed.includes(eco)
                    ? { reason: opts.removeBlocked }
                    : undefined
                }
                onClick={() => {
                  const { [eco]: _removed, ...rest } = map;
                  void _removed;
                  set(rest);
                }}
              >
                <Icon name="close" size={16} />
              </IconButton>
            )}
          </div>
        ))}
        {ctx.readOnly || addable.length === 0 ? null : (
          <Select
            value={null}
            onValueChange={(v) => {
              if (v !== null)
                set({ ...map, [v]: Math.max(opts.floors[v] ?? 0, 1) });
            }}
          >
            <SelectTrigger
              aria-label={opts.addLabel}
              placeholder={opts.addLabel}
            />
            <SelectContent>
              {addable.map((e) => (
                <SelectItem key={e} value={e}>
                  {opts.ecosystemName(e)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
    );
  };

/** Off, warn or require, as a segmented control. `min` makes every mode below the organization's floor unavailable. */
export const modeControl = (opts: {
  min?: Mode;
  reason: string;
  label: (mode: string) => string;
  belowMinimum: string;
}) =>
  function ModeControl(ctx: SettingControlContext) {
    const min = opts.min ? modeRank(opts.min) : -1;
    const option = (mode: Mode) => ({
      value: mode,
      label: opts.label(mode),
      ...(modeRank(mode) < min
        ? { unavailable: { reason: opts.belowMinimum } }
        : {}),
    });
    return (
      <SegmentedControl
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={String(ctx.value)}
        unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v)}
        options={[option(MODES[0]), option(MODES[1]), option(MODES[2])]}
      />
    );
  };

type ModeOverridesLabels = {
  ecosystemName: (eco: string) => string;
  modeLabel: (mode: string) => string;
  modeAriaLabel: (eco: string) => string;
  removeLabel: (eco: string) => string;
  removeBlocked: string;
  addLabel: string;
  none: string;
  belowMinimum: string;
  reason: string;
};

/** One mode of an ecosystem's row; unavailable when it is less strict than that ecosystem's floor. */
const modeOption = (
  opts: {
    floors: Readonly<Record<string, Mode>>;
    modeLabel: (mode: string) => string;
    belowMinimum: string;
  },
  eco: string,
  mode: Mode,
) => ({
  value: mode,
  label: opts.modeLabel(mode),
  ...(modeRank(mode) < modeRank(opts.floors[eco] ?? "off")
    ? { unavailable: { reason: opts.belowMinimum } }
    : {}),
});

/**
 * The per-ecosystem modes: one row per ecosystem that has one, plus a menu to add another. `floors` is the least strict
 * mode a row may hold; `fixed` rows (the organization sets them) can't be removed. The value is the encoded map.
 */
export const modeOverridesControl = (
  opts: {
    ecosystems: readonly string[];
    floors: Readonly<Record<string, Mode>>;
    fixed: readonly string[];
  } & ModeOverridesLabels,
) =>
  function ModeOverridesControl(ctx: SettingControlContext) {
    const map = decodeModes(ctx.value, opts.ecosystems);
    const set = (next: Record<string, Mode>) =>
      ctx.onValueChange(encodeModes(next, opts.ecosystems));
    const rows = opts.ecosystems.filter((e) => map[e] !== undefined);
    const addable = addableByName(opts.ecosystems, map, opts.ecosystemName);
    const first = (eco: string): Mode =>
      modeRank(opts.floors[eco] ?? "off") > modeRank("warn")
        ? (opts.floors[eco] as Mode)
        : "warn";
    return (
      <div
        id={ctx.id}
        role="group"
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        className="flex min-w-0 flex-col gap-2"
      >
        {rows.length === 0 && ctx.readOnly ? <span>{opts.none}</span> : null}
        {rows.map((eco) => (
          <div key={eco} className="flex flex-wrap items-center gap-2">
            <span className="min-w-20">{opts.ecosystemName(eco)}</span>
            <SegmentedControl
              aria-label={opts.modeAriaLabel(eco)}
              value={map[eco]!}
              unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
              onValueChange={(v) => set({ ...map, [eco]: v as Mode })}
              options={[
                modeOption(opts, eco, "warn"),
                modeOption(opts, eco, "require"),
              ]}
            />
            {ctx.readOnly ? null : (
              <IconButton
                aria-label={opts.removeLabel(opts.ecosystemName(eco))}
                unavailable={
                  opts.fixed.includes(eco)
                    ? { reason: opts.removeBlocked }
                    : undefined
                }
                onClick={() => {
                  const { [eco]: _removed, ...rest } = map;
                  void _removed;
                  set(rest);
                }}
              >
                <Icon name="close" size={16} />
              </IconButton>
            )}
          </div>
        ))}
        {ctx.readOnly || addable.length === 0 ? null : (
          <Select
            value={null}
            onValueChange={(v) => {
              if (v !== null) set({ ...map, [v]: first(v) });
            }}
          >
            <SelectTrigger
              aria-label={opts.addLabel}
              placeholder={opts.addLabel}
            />
            <SelectContent>
              {addable.map((e) => (
                <SelectItem key={e} value={e}>
                  {opts.ecosystemName(e)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
    );
  };

type PatternListLabels = {
  /** Accessible name of the text field that takes a new pattern. */
  fieldLabel: string;
  placeholder: string;
  addButton: string;
  removeLabel: (pattern: string) => string;
  /** Why a pattern the organization set can't be removed. */
  removeBlocked: string;
  none: string;
  tooLong: string;
  tooMany: string;
  duplicate: string;
  reason: string;
};

/**
 * A list of patterns: the entries so far, each with a remove button (`fixed` ones, which the organization sets, can't be
 * removed), and a field to add another. The value is the encoded list.
 */
export const patternListControl = (
  opts: { fixed: readonly string[] } & PatternListLabels,
) =>
  function PatternListControl(ctx: SettingControlContext) {
    const [draft, setDraft] = useState("");
    const [problem, setProblem] = useState<string | null>(null);
    const list = decodePatterns(ctx.value);
    const set = (next: readonly string[]) =>
      ctx.onValueChange(encodePatterns(next));
    const add = () => {
      const pattern = draft.trim();
      if (pattern === "") return;
      if (pattern.length > MAX_PATTERN_LENGTH) return setProblem(opts.tooLong);
      if (list.includes(pattern)) return setProblem(opts.duplicate);
      if (list.length >= MAX_PATTERNS) return setProblem(opts.tooMany);
      setProblem(null);
      setDraft("");
      set([...list, pattern]);
    };
    return (
      <div
        id={ctx.id}
        role="group"
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        className="flex min-w-0 flex-col gap-2"
      >
        {list.length === 0 && ctx.readOnly ? <span>{opts.none}</span> : null}
        {list.map((pattern) => (
          <div key={pattern} className="flex min-w-0 items-center gap-2">
            <code className="min-w-0 break-all font-mono">{pattern}</code>
            {ctx.readOnly ? null : (
              <IconButton
                aria-label={opts.removeLabel(pattern)}
                unavailable={
                  opts.fixed.includes(pattern)
                    ? { reason: opts.removeBlocked }
                    : undefined
                }
                onClick={() => set(list.filter((p) => p !== pattern))}
              >
                <Icon name="close" size={16} />
              </IconButton>
            )}
          </div>
        ))}
        {ctx.readOnly ? null : (
          <div className="flex min-w-0 items-center gap-2">
            <TextInput
              aria-label={opts.fieldLabel}
              placeholder={opts.placeholder}
              autoComplete="off"
              inputMode="text"
              spellCheck={false}
              className="min-w-0 flex-1 font-mono"
              value={draft}
              onValueChange={(v) => {
                setDraft(v);
                setProblem(null);
              }}
              onKeyDown={(event) => {
                if (event.key !== "Enter") return;
                event.preventDefault();
                add();
              }}
            />
            <Button onClick={add} disabled={draft.trim() === ""}>
              {opts.addButton}
            </Button>
          </div>
        )}
        {problem ? (
          <InlineValidation id={`${ctx.id}-problem`}>
            {problem}
          </InlineValidation>
        ) : null}
      </div>
    );
  };
