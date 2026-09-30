import * as RadixSlider from "@radix-ui/react-slider";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type Ref,
} from "react";

import { useFieldContext } from "@/components/field";
import { UnavailableTooltip } from "@/components/tooltip";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import type { AccessibleName, Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import "./slider.css";
import type { SliderMessages } from "./slider.messages";
import {
  controlVariants,
  endsVariants,
  headerVariants,
  labelVariants,
  rangeVariants,
  sliderVariants,
  thumbVariants,
  tickVariants,
  trackVariants,
  valueVariants,
  type SliderVariants,
} from "./slider.variants";

export type { AccessibleName };

export type SliderProps = Omit<
  ComponentProps<"span">,
  "defaultValue" | "onChange" | "children" | "dir"
> &
  SliderVariants &
  AccessibleName & {
    min: number;
    max: number;
    step?: number;
    value?: number;
    defaultValue?: number;
    onValueChange?: (value: number) => void;
    onValueCommit?: (value: number) => void;
    formatValue: (value: number) => string;
    formatAriaValueText?: (value: number) => string;
    unavailable?: Unavailable;
    disabled?: boolean;
    name?: string;
    form?: string;
    thumbRef?: Ref<HTMLSpanElement>;
    messages?: Partial<SliderMessages>;
  };

const MIN_POSITIONS = 3;
const MAX_POSITIONS = 101;
const MAX_TICKS = 10;
const MISPLACED =
  'table,[role="table"],[role="grid"],[role="treegrid"],[role="toolbar"]';

/** One thumb over a numeric range for an approximate value (SLD-01 to SLD-07). */
export function Slider({
  variant = "continuous",
  min,
  max,
  step = 1,
  value: valueProp,
  defaultValue,
  onValueChange,
  onValueCommit,
  formatValue,
  formatAriaValueText,
  unavailable,
  disabled: disabledProp,
  name,
  form,
  thumbRef,
  messages,
  className,
  style,
  ref,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": describedByProp,
  "aria-invalid": invalidProp,
  onPointerDown,
  ...rest
}: SliderProps) {
  void messages; // owns no copy (CC-36)
  // CC-26 and R-11: the Field supplies what the slider leaves unset; explicit props win.
  const field = useFieldContext();
  const disabled = disabledProp ?? field?.disabled;
  const describedBy =
    [field?.describedBy, describedByProp].filter(Boolean).join(" ") ||
    undefined;
  const invalid = invalidProp ?? (field?.invalid ? true : undefined);
  const rootRef = useRef<HTMLSpanElement>(null);
  const mergedRef = useMergedRef<HTMLSpanElement>(ref, rootRef);
  const [value, setValue] = useControllableState<number>({
    value: valueProp,
    defaultValue,
    fallback: min,
    onChange: onValueChange,
    name: "Slider value",
  });
  const [dragging, setDragging] = useState(false);
  const inactive = Boolean(disabled) || Boolean(unavailable);

  const positions = Math.floor((max - min) / step + 1e-9) + 1;
  useEffect(() => {
    if (positions < MIN_POSITIONS || positions > MAX_POSITIONS) {
      warnOnce(
        "slider-positions",
        `Slider has ${positions} positions; use 3 to 101 (SLD-03).`,
      );
    }
    if (variant === "stepped" && positions > MAX_TICKS) {
      warnOnce(
        "slider-ticks",
        `A stepped Slider has ${positions} stops; ticks render for 10 or fewer (SLD-07).`,
      );
    }
  }, [positions, variant]);
  useEffect(() => {
    if (rootRef.current?.closest(MISPLACED)) {
      warnOnce(
        "slider-placement",
        "A Slider does not belong in a table or toolbar (SLD-01).",
      );
    }
  }, []);

  useEffect(() => {
    if (!dragging) return;
    const end = () => setDragging(false);
    window.addEventListener("pointerup", end);
    window.addEventListener("pointercancel", end);
    return () => {
      window.removeEventListener("pointerup", end);
      window.removeEventListener("pointercancel", end);
    };
  }, [dragging]);

  const handleChange = useCallback(
    (next: number[]) => {
      if (unavailable || next[0] === undefined) return;
      setValue(next[0]);
    },
    [unavailable, setValue],
  );
  const handleCommit = useCallback(
    (next: number[]) => {
      if (unavailable || next[0] === undefined) return;
      onValueCommit?.(next[0]);
    },
    [unavailable, onValueCommit],
  );

  const span = max - min;
  const ratio = span > 0 ? Math.min(1, Math.max(0, (value - min) / span)) : 0;
  const ticks =
    variant === "stepped" &&
    positions >= MIN_POSITIONS &&
    positions <= MAX_TICKS
      ? Array.from({ length: positions }, (_, i) => i / (positions - 1))
      : [];
  const text = formatValue(value);
  const label = ariaLabel && !ariaLabelledBy ? ariaLabel : undefined;

  const thumb = (
    <RadixSlider.Thumb
      ref={thumbRef}
      id={rest.id === undefined ? field?.controlId : undefined}
      data-slot="slider-thumb"
      data-dragging={dragging ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      data-disabled={inactive ? "" : undefined}
      aria-disabled={inactive ? true : undefined}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-describedby={describedBy}
      aria-invalid={invalid}
      aria-valuetext={(formatAriaValueText ?? formatValue)(value)}
      className={thumbVariants()}
    />
  );

  return (
    <span
      {...rest}
      ref={mergedRef}
      data-slot="slider"
      data-variant={variant}
      data-orientation="horizontal"
      data-dragging={dragging ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      data-disabled={inactive ? "" : undefined}
      style={style}
      className={cn(sliderVariants({ variant }), className)}
    >
      <span className={headerVariants()}>
        {label !== undefined && (
          <span
            data-slot="slider-label"
            aria-hidden="true"
            className={labelVariants()}
          >
            {label}
          </span>
        )}
        <span
          data-slot="slider-value"
          aria-hidden="true"
          className={valueVariants()}
        >
          {text}
        </span>
      </span>
      <RadixSlider.Root
        data-slot="slider-control"
        data-unavailable={unavailable ? "" : undefined}
        data-disabled={inactive ? "" : undefined}
        min={min}
        max={max}
        step={step}
        value={[value]}
        disabled={disabled}
        name={name}
        form={form}
        orientation="horizontal"
        onValueChange={handleChange}
        onValueCommit={handleCommit}
        onPointerDown={(event) => {
          onPointerDown?.(event);
          if (!inactive) setDragging(true);
        }}
        style={{ "--sld-p": ratio } as CSSProperties}
        className={controlVariants()}
      >
        <RadixSlider.Track data-slot="slider-track" className={trackVariants()}>
          {ticks.map((at) => (
            <span
              key={at}
              data-slot="slider-tick"
              aria-hidden="true"
              style={{ left: `${at * 100}%` }}
              className={tickVariants()}
            />
          ))}
          <RadixSlider.Range
            data-slot="slider-range"
            className={rangeVariants()}
          />
        </RadixSlider.Track>
        {unavailable && typeof unavailable.reason === "string" ? (
          <UnavailableTooltip reason={unavailable.reason}>
            {thumb}
          </UnavailableTooltip>
        ) : (
          thumb
        )}
      </RadixSlider.Root>
      <span className={endsVariants()}>
        <span data-slot="slider-min" aria-hidden="true">
          {formatValue(min)}
        </span>
        <span data-slot="slider-max" aria-hidden="true">
          {formatValue(max)}
        </span>
      </span>
    </span>
  );
}
