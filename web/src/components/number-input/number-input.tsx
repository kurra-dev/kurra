import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react";

import { ButtonBase, buttonVariants } from "@/components/button";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { useNumericStepper } from "@/components/numeric-stepper";
import {
  TextInput,
  TextInputAdornment,
  type FieldControlProps,
  type Validator,
} from "@/components/text-input";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useNumberInputMessages,
  type NumberInputMessages,
} from "./number-input.messages";
import { decimalPlaces, formatNumber, parseNumber } from "./number-input.parse";
import {
  boxClass,
  inputClass,
  numberInputVariants,
  stepButtonClass,
  unitClass,
  unitDisabledClass,
} from "./number-input.variants";

export type { NumberInputMessages };

type NumberInputNative = Omit<
  ComponentProps<"input">,
  | "type"
  | "value"
  | "defaultValue"
  | "min"
  | "max"
  | "step"
  | "size"
  | "maxLength"
  | "name"
  | "className"
  | "style"
  | "ref"
>;

type NumberInputBase = NumberInputNative &
  Omit<FieldControlProps<number | null>, "name"> & {
    name?: string;
    value?: number | null;
    defaultValue?: number | null;
    onValueChange?: (value: number | null) => void;
    step?: number;
    decimals?: number;
    unit?: string;
    valueChars?: number;
    messages?: Partial<NumberInputMessages>;
    className?: string;
    style?: CSSProperties;
    /** Reaches the inner `input` (layout allowlist minus width, R-09). */
    inputClassName?: string;
    ref?: Ref<HTMLInputElement>;
  };

export type NumberInputProps = NumberInputBase &
  (
    | { stepper?: false; min?: number; max?: number; stepperName?: never }
    | { stepper: true; min: number; max: number; stepperName: string }
  );

const MAX_STEPPER_SPAN = 999;
const DEFAULT_CHARS = 6;

/** An exact integer or decimal: text field with parse and format on blur, optional unit and stepper (NUM-01 to NUM-09). */
export function NumberInput(props: NumberInputProps) {
  const {
    stepper: stepperOn = false,
    stepperName,
    min,
    max,
    step = 1,
    decimals = 0,
    unit,
    valueChars,
    messages,
    value: valueProp,
    defaultValue,
    onValueChange,
    name,
    form,
    validate,
    onValidityChange,
    disabled: disabledProp,
    unavailable,
    className,
    style,
    inputClassName,
    ref,
    onKeyDown,
    onBlur,
    "aria-describedby": describedByProp,
    ...rest
  } = props;
  const msg = { ...useNumberInputMessages(), ...messages };
  const field = useFieldContext();
  const disabled = disabledProp ?? field?.disabled ?? false;
  const readOnly = props.readOnly ?? field?.readOnly ?? false;
  const inactive =
    disabled || !!unavailable || readOnly || field?.busy === true;
  const allowNegative = min === undefined || min < 0;

  const [value, setValue] = useControllableState<number | null>({
    value: valueProp,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "NumberInput value",
  });
  const [draft, setDraft] = useState(() => formatNumber(value, decimals));

  // An outside value change replaces the draft unless the draft already means it.
  const [seen, setSeen] = useState(value);
  const parsedDraft = parseNumber(draft, decimals, allowNegative);
  if (!Object.is(seen, value)) {
    setSeen(value);
    const now = parsedDraft.ok ? parsedDraft.n : null;
    if (now !== value) setDraft(formatNumber(value, decimals));
  }

  const rangeOk =
    stepperOn &&
    min !== undefined &&
    max !== undefined &&
    max - min <= MAX_STEPPER_SPAN;
  const showStepper = stepperOn && rangeOk;

  const scale = 10 ** Math.max(decimals, decimalPlaces(step));
  const tidy = (n: number) => Math.round(n * scale) / scale;

  const stepper = useNumericStepper({
    min: min ?? -1e15,
    max: max ?? 1e15,
    value,
    onValueChange: (next) => {
      const n = next === null ? null : tidy(next);
      setValue(n);
      setDraft(formatNumber(n, decimals));
    },
    inactive,
  });
  const syncStepper = stepper.setText;

  const inputRef = useRef<HTMLInputElement>(null);
  const setRef = useMergedRef<HTMLInputElement>(ref, inputRef);
  const hiddenRef = useRef<HTMLInputElement>(null);
  const unitId = useId();

  useEffect(() => {
    if (stepperOn && !rangeOk) {
      warnOnce(
        "number-input-stepper-range",
        `NumberInput: a stepper needs both bounds and a range of ${MAX_STEPPER_SPAN} or less; no buttons rendered (NUM-07).`,
      );
    }
  }, [stepperOn, rangeOk]);
  useEffect(() => {
    if (
      (min !== undefined || max !== undefined) &&
      !field?.describedBy &&
      !describedByProp
    ) {
      warnOnce(
        "number-input-help",
        "NumberInput has a range but no help text describes it: put the range and unit in the field help (NUM-04).",
      );
    }
  });

  const commit = (n: number | null) => {
    const text = formatNumber(n, decimals);
    setDraft(text);
    syncStepper(text);
    setValue(n);
  };

  const handleText = (text: string) => {
    setDraft(text);
    syncStepper(text);
    const p = parseNumber(text, decimals, allowNegative);
    const n = p.ok ? p.n : null;
    // A form reading its FormData in this same input event (dirty tracking) sees the new value, not the last render's.
    if (hiddenRef.current)
      hiddenRef.current.value = n === null ? "" : String(n);
    setValue(n);
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    (onKeyDown as ((e: KeyboardEvent<HTMLInputElement>) => void) | undefined)?.(
      event,
    );
    if (
      event.defaultPrevented ||
      inactive ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    )
      return;
    const { key, shiftKey } = event;
    if (key === "ArrowUp" || key === "ArrowDown") {
      event.preventDefault();
      const from = parsedDraft.ok ? parsedDraft.n : value;
      if (from === null) {
        commit(min ?? 0);
        return;
      }
      const delta = step * (shiftKey ? 10 : 1) * (key === "ArrowUp" ? 1 : -1);
      let next = tidy(from + delta);
      if (max !== undefined) next = Math.min(max, next);
      if (min !== undefined) next = Math.max(min, next);
      commit(next);
    } else if (
      (key === "Home" || key === "End") &&
      min !== undefined &&
      max !== undefined
    ) {
      event.preventDefault();
      commit(key === "Home" ? min : max);
    }
  };

  const handleBlur = (event: FocusEvent<HTMLInputElement>) => {
    (onBlur as ((e: FocusEvent<HTMLInputElement>) => void) | undefined)?.(
      event,
    );
    if (inactive) return;
    if (parsedDraft.ok && parsedDraft.n !== null) {
      const text = formatNumber(parsedDraft.n, decimals);
      if (text !== draft) {
        setDraft(text);
        syncStepper(text);
      }
    }
  };

  const validateText: Validator<string> = (text, ctx) => {
    const p = parseNumber(text, decimals, allowNegative);
    if (!p.ok) return { tone: "error", message: msg.notANumber };
    if (
      p.n !== null &&
      ((min !== undefined && p.n < min) || (max !== undefined && p.n > max))
    ) {
      return { tone: "error", message: msg.outOfRange({ min, max }) };
    }
    return validate ? validate(p.n, ctx) : null;
  };

  const chars =
    valueChars ??
    (max !== undefined ? formatNumber(max, decimals).length : DEFAULT_CHARS);
  const areaVars = {
    "--x-number-input-chars": chars,
    "--x-number-input-floor": chars <= 3 ? "72px" : "88px",
  } as CSSProperties;

  const { atMin, atMax } = stepper;
  const button = (kind: "decrease" | "increase", bound: boolean): ReactNode => {
    const handlers = stepper.buttonHandlers(kind === "decrease" ? -step : step);
    return (
      <ButtonBase
        {...handlers}
        data-slot={`number-input-${kind}`}
        data-variant="secondary"
        tabIndex={-1}
        aria-label={
          kind === "decrease"
            ? msg.decreaseLabel(stepperName ?? "")
            : msg.increaseLabel(stepperName ?? "")
        }
        disabled={disabled}
        unavailable={unavailable}
        {...(bound && !disabled
          ? { "aria-disabled": true, "data-disabled": "" }
          : {})}
        className={cn(
          buttonVariants({ variant: "secondary" }),
          stepButtonClass,
        )}
      >
        <Icon name={kind === "decrease" ? "minus" : "plus"} size={16} />
      </ButtonBase>
    );
  };

  const describedBy =
    [unit ? unitId : null, describedByProp].filter(Boolean).join(" ") ||
    undefined;

  return (
    <div
      data-slot="number-input"
      style={{ ...areaVars, ...style }}
      className={cn(numberInputVariants(), className)}
    >
      {showStepper ? button("decrease", atMin) : null}
      <TextInput
        {...rest}
        ref={setRef}
        value={draft}
        onValueChange={handleText}
        inputMode={decimals > 0 ? "decimal" : "numeric"}
        pattern={
          decimals > 0 ? "[0-9,.]*" : allowNegative ? "-?[0-9,]*" : "[0-9,]*"
        }
        autoComplete="off"
        trim={false}
        form={form}
        disabled={disabledProp}
        unavailable={unavailable}
        validate={validateText}
        onValidityChange={onValidityChange}
        aria-describedby={describedBy}
        onKeyDown={handleKeyDown}
        onBlur={handleBlur}
        className={boxClass}
        inputClassName={cn(inputClass, inputClassName)}
        trailing={
          unit ? (
            <TextInputAdornment
              bleed
              id={unitId}
              className={cn(unitClass, disabled && unitDisabledClass)}
            >
              <span data-slot="number-input-unit">{unit}</span>
            </TextInputAdornment>
          ) : undefined
        }
      />
      {showStepper ? button("increase", atMax) : null}
      {name ? (
        <input
          ref={hiddenRef}
          type="hidden"
          name={name}
          form={form}
          value={value === null ? "" : String(value)}
        />
      ) : null}
    </div>
  );
}
