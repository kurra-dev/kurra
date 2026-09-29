import {
  useEffect,
  useId,
  useRef,
  type ComponentProps,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react";

import { ButtonBase, buttonVariants } from "@/components/button";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { TextInput } from "@/components/text-input";
import { useMergedRef, warnOnce } from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import type { NumericStepperMessages } from "./numeric-stepper.messages";
import {
  controlVariants,
  hintVariants,
  inputBoxVariants,
  inputSlotVariants,
  inputVariants,
  numericStepperVariants,
  rowVariants,
  stepButtonVariants,
  unitVariants,
} from "./numeric-stepper.variants";
import {
  spanProblem,
  useNumericStepper,
  type NumericStepperInvalid,
} from "./use-numeric-stepper";

export type { NumericStepperInvalid };

export type NumericStepperProps = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange" | "children" | "role"
> & {
  min: number;
  max: number;
  label: string;
  value?: number | null;
  defaultValue?: number | null;
  onValueChange?: (value: number | null) => void;
  onInvalidInput?: (info: NumericStepperInvalid) => void;
  invalid?: boolean;
  required?: boolean;
  disabled?: boolean;
  unavailable?: Unavailable;
  name?: string;
  form?: string;
  unit?: ReactNode;
  inputRef?: Ref<HTMLInputElement>;
  messages?: Partial<NumericStepperMessages>;
};

const MISPLACED =
  'table,[role="table"],[role="grid"],[role="treegrid"],[role="toolbar"]';
const flag = (on: boolean | undefined) => (on ? "" : undefined);

/** Plus and minus buttons around a typed whole number, for a range of 99 or less (STP-01 to STP-07). */
export function NumericStepper({
  min,
  max,
  label,
  value: valueProp,
  defaultValue,
  onValueChange,
  onInvalidInput,
  invalid: invalidProp,
  required: requiredProp,
  disabled: disabledProp,
  unavailable,
  name,
  form,
  unit,
  inputRef,
  messages,
  className,
  ref,
  onKeyDown,
  onBlur,
  onFocus,
  "aria-describedby": describedByProp,
  ...rest
}: NumericStepperProps) {
  const field = useFieldContext();
  const disabled = disabledProp ?? field?.disabled ?? false;
  const required = requiredProp ?? field?.required;
  const inactive = disabled || !!unavailable || field?.busy === true;
  const stepper = useNumericStepper({
    min,
    max,
    value: valueProp,
    defaultValue,
    onValueChange,
    onInvalidInput,
    messages,
    inactive,
  });
  const { atMin, atMax, rejected } = stepper;
  const invalid = invalidProp ?? (rejected ? true : undefined);
  const hintId = useId();
  const hint = atMin
    ? stepper.messages.atMinimum(min)
    : atMax
      ? stepper.messages.atMaximum(max)
      : null;

  const rootRef = useRef<HTMLDivElement>(null);
  const setRoot = useMergedRef<HTMLDivElement>(ref, rootRef);

  useEffect(() => {
    const problem = spanProblem(min, max);
    if (problem && import.meta.env.DEV) console.error(`[kurra] ${problem}`);
  }, [min, max]);
  useEffect(() => {
    if (rootRef.current?.closest(MISPLACED)) {
      warnOnce(
        "numeric-stepper-placement",
        "A NumericStepper does not belong in a table row or toolbar (STP-07).",
      );
    }
  }, []);

  const decrease = stepper.buttonHandlers(-1);
  const increase = stepper.buttonHandlers(1);
  const describedBy =
    [hint ? hintId : null, describedByProp].filter(Boolean).join(" ") ||
    undefined;
  const isInvalid = invalid === true || field?.invalid === true;

  const button = (
    kind: "decrease" | "increase",
    bound: boolean,
    handlers: typeof decrease,
  ) => (
    <ButtonBase
      {...handlers}
      data-slot={`numeric-stepper-${kind}`}
      data-variant="secondary"
      aria-label={
        kind === "decrease"
          ? stepper.messages.decreaseLabel(label)
          : stepper.messages.increaseLabel(label)
      }
      disabled={disabled}
      unavailable={unavailable}
      {...(bound && !disabled
        ? { "aria-disabled": true, "data-disabled": "" }
        : {})}
      className={cn(
        buttonVariants({ variant: "secondary" }),
        stepButtonVariants(),
      )}
    >
      <Icon name={kind === "decrease" ? "minus" : "plus"} size={16} />
    </ButtonBase>
  );

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    (onKeyDown as ((e: KeyboardEvent<HTMLInputElement>) => void) | undefined)?.(
      event,
    );
    stepper.onInputKeyDown(event);
  };
  const handleBlur = (event: FocusEvent<HTMLInputElement>) => {
    (onBlur as ((e: FocusEvent<HTMLInputElement>) => void) | undefined)?.(
      event,
    );
    stepper.validate();
  };

  return (
    <div
      {...rest}
      ref={setRoot}
      role="group"
      aria-label={label}
      aria-invalid={isInvalid ? true : undefined}
      data-slot="numeric-stepper"
      data-invalid={flag(isInvalid)}
      data-disabled={flag(disabled || !!unavailable)}
      data-unavailable={flag(!!unavailable)}
      data-required={flag(required)}
      className={cn(numericStepperVariants(), className)}
    >
      <div className={rowVariants()}>
        <div className={controlVariants()}>
          {button("decrease", atMin, decrease)}
          <div
            data-slot="numeric-stepper-input"
            className={inputSlotVariants()}
          >
            <TextInput
              ref={inputRef}
              role="spinbutton"
              inputMode="numeric"
              autoComplete="off"
              spellCheck={false}
              aria-label={label}
              aria-valuemin={min}
              aria-valuemax={max}
              aria-valuenow={stepper.now ?? undefined}
              value={stepper.text}
              onValueChange={stepper.setText}
              invalid={invalid}
              required={required}
              disabled={disabledProp}
              unavailable={unavailable}
              aria-describedby={describedBy}
              onKeyDown={handleKeyDown}
              onBlur={handleBlur}
              onFocus={
                onFocus as
                  ((e: FocusEvent<HTMLInputElement>) => void) | undefined
              }
              className={inputBoxVariants()}
              inputClassName={inputVariants()}
            />
          </div>
          {button("increase", atMax, increase)}
        </div>
        {unit ? (
          <span data-slot="numeric-stepper-unit" className={unitVariants()}>
            {unit}
          </span>
        ) : null}
      </div>
      {hint ? (
        <span
          id={hintId}
          data-slot="numeric-stepper-hint"
          className={hintVariants()}
        >
          {hint}
        </span>
      ) : null}
      {name ? (
        <input
          type="hidden"
          name={name}
          form={form}
          value={stepper.value === null ? "" : String(stepper.value)}
        />
      ) : null}
    </div>
  );
}
