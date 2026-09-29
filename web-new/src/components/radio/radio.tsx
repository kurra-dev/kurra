import * as RadixRadioGroup from "@radix-ui/react-radio-group";
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from "react";

import { useFieldContext } from "@/components/field";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  RadioGroupContext,
  useRadioGroupContext,
  type RadioInfo,
} from "./radio-context";
import type {
  RadioGroupLabelProps,
  RadioGroupProps,
  RadioProps,
} from "./radio.types";
import {
  radioCircleClass,
  radioDotClass,
  radioRowClass,
  radioVariants,
} from "./radio.variants";

const MAX_HORIZONTAL_OPTIONS = 3;
const MAX_HORIZONTAL_LABEL = 16;
const STEP: Record<string, 1 | -1 | "first" | "last"> = {
  ArrowDown: 1,
  ArrowRight: 1,
  ArrowUp: -1,
  ArrowLeft: -1,
  Home: "first",
  End: "last",
};

/** Choose one of 2 to 4 visible options, applied on submit. */
export function RadioGroup({
  value,
  defaultValue,
  onValueChange,
  orientation = "vertical",
  name,
  form,
  required: requiredProp,
  invalid: invalidProp,
  disabled: disabledProp,
  unavailable,
  // eslint-disable-next-line @typescript-eslint/no-unused-vars -- reserved, empty in this version
  messages: _messages,
  children,
  className,
  ref,
  onKeyDownCapture,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledby,
  "aria-describedby": describedByProp,
  id,
  ...props
}: RadioGroupProps) {
  // CC-26 and R-11: the Field supplies what the group leaves unset; explicit props win.
  const field = useFieldContext();
  const required = requiredProp ?? field?.required ?? false;
  const invalid = invalidProp ?? field?.invalid ?? false;
  const disabled = disabledProp ?? field?.disabled ?? false;
  const describedBy =
    [field?.describedBy, describedByProp].filter(Boolean).join(" ") ||
    undefined;
  const labelId = useId();
  const [hasLabel, setHasLabel] = useState(false);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(ref, rootRef);
  const registry = useRef(new Map<string, RadioInfo>());
  const initial = useRef<string | null>(value ?? defaultValue ?? null);

  const [current, setCurrent] = useControllableState<string | null>({
    value,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    name: "RadioGroup value",
  });

  const register = useCallback((id: string, info: RadioInfo) => {
    registry.current.set(id, info);
    return () => {
      registry.current.delete(id);
    };
  }, []);

  // Children register in their effects, which run before this one (RAD-01, RAD-06, RAD-08).
  useEffect(() => {
    const items = [...registry.current.values()];
    if (items.length < 2 || items.length > 4) {
      warnOnce(
        `radio-count:${labelId}`,
        `RadioGroup holds 2 to 4 options, found ${items.length}; use Select or Combobox for more (RAD-01).`,
      );
    }
    const start = items.find((i) => i.value === initial.current);
    if (start?.caution) {
      warnOnce(
        `radio-caution:${labelId}`,
        "A caution radio must not be the initial value (RAD-06).",
      );
    }
    if (orientation === "horizontal") {
      const long = items.some(
        (i) => i.labelLength !== null && i.labelLength > MAX_HORIZONTAL_LABEL,
      );
      if (items.length > MAX_HORIZONTAL_OPTIONS || long) {
        warnOnce(
          `radio-horizontal:${labelId}`,
          "A horizontal RadioGroup takes 2 to 3 options with labels of 16 characters or fewer (RAD-08).",
        );
      }
    }
  }, [labelId, orientation]);

  const ctx = useMemo(
    () => ({ labelId, setHasLabel, unavailable, register }),
    [labelId, unavailable, register],
  );

  // Arrows, Home and End move focus and select in one synchronous step. Radix moves focus on a timer
  // and selects only while an arrow key is still held, which drops Home and End and quick presses.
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
      ...(rootRef.current?.querySelectorAll<HTMLButtonElement>(
        '[role="radio"]:not(:disabled)',
      ) ?? []),
    ];
    const from = radios.indexOf(target as HTMLButtonElement);
    if (from < 0) return;
    const next =
      step === "first"
        ? radios[0]
        : step === "last"
          ? radios[radios.length - 1]
          : radios[(from + step + radios.length) % radios.length];
    if (!next) return;
    event.preventDefault();
    event.stopPropagation();
    next.focus();
    next.click();
  };

  return (
    <RadixRadioGroup.Root
      data-slot="radio-group"
      data-orientation={orientation}
      data-invalid={invalid ? "" : undefined}
      data-required={required ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      id={id ?? field?.controlId}
      aria-invalid={invalid ? true : undefined}
      aria-disabled={unavailable ? true : undefined}
      aria-describedby={describedBy}
      aria-label={ariaLabel}
      aria-labelledby={
        ariaLabelledby ??
        (ariaLabel === undefined && hasLabel ? labelId : undefined)
      }
      {...props}
      ref={mergedRef}
      value={current ?? ""}
      onValueChange={(next) => {
        if (next !== "") setCurrent(next);
      }}
      name={name}
      form={form}
      required={required}
      disabled={disabled}
      onKeyDownCapture={onKeyDownCaptureWrapped}
      className={cn(radioVariants({ orientation }), className)}
    >
      <RadioGroupContext value={ctx}>{children}</RadioGroupContext>
    </RadixRadioGroup.Root>
  );
}

export function RadioGroupLabel({
  className,
  ref,
  ...props
}: RadioGroupLabelProps) {
  const { labelId, setHasLabel } = useRadioGroupContext("RadioGroupLabel");
  useLayoutEffect(() => {
    setHasLabel(true);
    return () => setHasLabel(false);
  }, [setHasLabel]);
  return (
    <span
      data-slot="radio-group-label"
      id={labelId}
      {...props}
      ref={ref}
      className={cn("text-body-strong text-fg-default", className)}
    />
  );
}

export function Radio({
  value,
  children,
  description,
  caution = false,
  disabled = false,
  unavailable: ownUnavailable,
  className,
  style,
  ref,
  onClick,
  "aria-describedby": describedBy,
  ...props
}: RadioProps) {
  const group = useRadioGroupContext("Radio");
  const unavailable = ownUnavailable ?? group.unavailable;
  const id = useId();
  const textId = `${id}-label`;
  const descId = `${id}-desc`;
  const { register } = group;
  const labelLength = typeof children === "string" ? children.length : null;

  useEffect(
    () => register(id, { value, caution, labelLength }),
    [register, id, value, caution, labelLength],
  );

  // Blocks the click Radix issues on arrow focus too, so selection never changes (CC-27).
  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    onClick?.(event);
    if (unavailable) event.preventDefault();
  };

  const item = (
    <RadixRadioGroup.Item
      data-slot="radio"
      data-unavailable={unavailable ? "" : undefined}
      aria-disabled={unavailable ? true : undefined}
      aria-labelledby={textId}
      aria-describedby={
        [describedBy, description ? descId : undefined]
          .filter(Boolean)
          .join(" ") || undefined
      }
      {...props}
      ref={ref}
      value={value}
      disabled={disabled}
      style={style}
      onClick={handleClick}
      className={cn(radioCircleClass, className)}
    >
      <RadixRadioGroup.Indicator
        data-slot="radio-circle"
        className={radioDotClass}
      />
    </RadixRadioGroup.Item>
  );

  return (
    <label
      data-slot="radio-row"
      data-disabled={disabled ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      className={radioRowClass}
    >
      {unavailable ? (
        <Tooltip kind="explanation" describedBy="always">
          <TooltipTrigger>{item}</TooltipTrigger>
          <TooltipContent>{unavailable.reason as string}</TooltipContent>
        </Tooltip>
      ) : (
        item
      )}
      <span className="grid">
        <span id={textId} data-slot="radio-label">
          {children}
        </span>
        {description ? (
          <span
            id={descId}
            data-slot="radio-description"
            className="text-small text-fg-muted"
          >
            {description}
          </span>
        ) : null}
      </span>
    </label>
  );
}
