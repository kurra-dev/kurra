import {
  useEffect,
  useRef,
  type ChangeEvent,
  type FocusEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  EMPTY_VALUE,
  useCoarsePointer,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import type {
  TextInputAdornmentProps,
  TextInputControlProps,
  TextInputProps,
} from "./text-input.types";
import {
  textInputControlClass,
  textInputVariants,
} from "./text-input.variants";
import { useFieldControl } from "./use-field-control";

const flag = (on: boolean | undefined) => (on ? "" : undefined);

type Built = {
  control: ReactElement;
  showBusy: boolean;
  locked: boolean;
};

/** The field logic shared by `TextInput` and `TextInputControl`: one native input, wired. */
function useTextControl(
  {
    value,
    defaultValue,
    onValueChange,
    invalid: invalidProp,
    loading,
    unavailable,
    validate,
    onValidityChange,
    trim = true,
    identifier,
    autoComplete,
    inputMode,
    type = "text",
    readOnly: readOnlyProp,
    disabled: disabledProp,
    required: requiredProp,
    name,
    form,
    placeholder,
    id,
    ref,
    onBlur,
    onChange,
    onFocus,
    className,
    "aria-describedby": describedBy,
    ...native
  }: TextInputControlProps,
  extraClass?: string,
): Built {
  if (value !== undefined && defaultValue !== undefined) {
    warnOnce(
      "text-input-value",
      "TextInput: both value and defaultValue were given; value wins (CC-22).",
    );
  }
  const coarse = useCoarsePointer();
  const reduced = useReducedMotion();
  const inputRef = useRef<HTMLInputElement>(null);
  const setRef = useMergedRef<HTMLInputElement>(ref, inputRef);
  const state = useFieldControl<string>({
    value,
    defaultValue: defaultValue ?? "",
    onValueChange,
    invalid: invalidProp,
    loading,
    unavailable,
    validate,
    onValidityChange,
    required: requiredProp,
    disabled: disabledProp,
    readOnly: readOnlyProp,
    "aria-describedby": describedBy,
  });
  const { required, disabled, readOnly } = state.resolved;
  const isUnavailable = !!unavailable && !disabled;
  const locked = !disabled && (!!readOnly || isUnavailable);

  useEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    if (
      !el.getAttribute("aria-label") &&
      !el.getAttribute("aria-labelledby") &&
      !el.labels?.length
    ) {
      warnOnce(
        "text-input-name",
        "TextInput has no accessible name: give it a field label or aria-label (TXT-01).",
      );
    }
  });

  useEffect(() => {
    const owningForm = inputRef.current?.form;
    if (!trim || !name || !owningForm) return;
    const onFormData = (event: FormDataEvent) => {
      const v = event.formData.get(name);
      if (typeof v === "string") event.formData.set(name, v.trim());
    };
    owningForm.addEventListener("formdata", onFormData);
    return () => owningForm.removeEventListener("formdata", onFormData);
  }, [trim, name, form]);

  const handleChange = (event: ChangeEvent<HTMLInputElement>) => {
    onChange?.(event);
    if (!event.defaultPrevented) state.setValue(event.target.value);
  };
  const handleBlur = (event: FocusEvent<HTMLInputElement>) => {
    onBlur?.(event);
    if (readOnly || isUnavailable || disabled) return;
    if (trim) {
      const trimmed = state.value.trim();
      if (trimmed !== state.value) state.setValue(trimmed);
    }
    state.handleBlur();
  };
  const handleFocus = (event: FocusEvent<HTMLInputElement>) => {
    onFocus?.(event);
    const el = event.currentTarget;
    if (coarse && typeof el.scrollIntoView === "function") {
      el.scrollIntoView({
        block: "center",
        behavior: reduced ? "instant" : "smooth",
      });
    }
  };

  const emptyReadOnly = locked && state.value === "";
  const input = (
    <input
      {...native}
      ref={setRef}
      type={type}
      name={name}
      form={form}
      value={state.value}
      required={required}
      disabled={disabled}
      readOnly={readOnly || isUnavailable}
      placeholder={emptyReadOnly ? EMPTY_VALUE : placeholder}
      autoComplete={autoComplete}
      inputMode={inputMode}
      {...(identifier ? { autoCapitalize: "none", spellCheck: false } : {})}
      {...state.aria}
      id={id ?? state.aria.id}
      data-slot="text-input-control"
      data-invalid={flag(state.invalid)}
      data-required={flag(required)}
      data-readonly={flag(readOnly || isUnavailable)}
      data-disabled={flag(disabled || isUnavailable)}
      data-unavailable={flag(isUnavailable)}
      data-loading={flag(state.showBusy)}
      onChange={handleChange}
      onBlur={handleBlur}
      onFocus={handleFocus}
      className={cn(
        textInputControlClass,
        identifier && "text-mono",
        emptyReadOnly && "read-only:placeholder:text-fg-default",
        extraClass,
        className,
      )}
    />
  );
  const control =
    isUnavailable && unavailable ? (
      <UnavailableTooltip reason={unavailable.reason as string}>
        {input}
      </UnavailableTooltip>
    ) : (
      input
    );
  return { control, showBusy: state.showBusy, locked };
}

/** A bare native input with the field behavior and no edge, for composites that draw their own (`tag-input`). */
export function TextInputControl(props: TextInputControlProps) {
  return useTextControl(props).control;
}

/** Padded, vertically centered holder for a node at either end of the box. */
export function TextInputAdornment({
  bleed = false,
  size = "md",
  className,
  ref,
  ...props
}: TextInputAdornmentProps) {
  return (
    <div
      {...props}
      ref={ref}
      data-slot="text-input-adornment"
      className={cn(
        "flex shrink-0 items-center self-stretch text-fg-muted",
        !bleed && (size === "sm" ? "px-1" : "px-3"),
        className,
      )}
    />
  );
}

const glyphSlot =
  "grid size-control min-w-[24px] shrink-0 cursor-default place-items-center text-fg-muted";

function Tail({
  showBusy,
  locked,
  trailing,
}: {
  showBusy: boolean;
  locked: boolean;
  trailing: ReactNode;
}) {
  return (
    <>
      {showBusy ? (
        <span data-slot="text-input-spinner" className={glyphSlot}>
          <Icon
            name="spinner"
            size={16}
            className="animate-spin duration-spin motion-reduce:animate-none"
          />
        </span>
      ) : null}
      {trailing}
      {locked && !trailing && !showBusy ? (
        <span data-slot="text-input-lock" className={glyphSlot}>
          <Icon name="lock" size={16} />
        </span>
      ) : null}
    </>
  );
}

/** A single-line field for a short free-form value. `ref` reaches the input, `className` the box (R-09). */
export function TextInput({
  className,
  style,
  inputClassName,
  leading,
  trailing,
  ...props
}: TextInputProps) {
  const { control, showBusy, locked } = useTextControl(
    { ...props, className: inputClassName },
    undefined,
  );
  return (
    <div
      data-slot="text-input"
      style={style}
      className={cn(textInputVariants(), className)}
    >
      {leading}
      {control}
      <Tail showBusy={showBusy} locked={locked} trailing={trailing} />
    </div>
  );
}
