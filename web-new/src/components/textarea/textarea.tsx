import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react";

import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  EMPTY_VALUE,
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useTextareaMessages,
  type TextareaMessages,
} from "./textarea.messages";
import type { FieldControlProps, ValidationOutcome } from "./textarea.types";
import { counterVariants, textareaVariants } from "./textarea.variants";

const DEFAULT_MIN_ROWS = 3;
const DEFAULT_MAX_ROWS = 10;
/** TXA-03: the counter appears from 80% of the limit. */
const COUNTER_FROM = 0.8;

type TextareaNative = Omit<
  ComponentProps<"textarea">,
  | "value"
  | "defaultValue"
  | "rows"
  | "cols"
  | "maxLength"
  | "wrap"
  | "className"
  | "style"
  | "ref"
  | "disabled"
  | "readOnly"
  | "required"
  | "name"
  | "form"
  | "aria-describedby"
>;

export type TextareaControlProps = TextareaNative &
  FieldControlProps<string> & {
    value?: string;
    defaultValue?: string;
    onValueChange?: (value: string) => void;
    onSubmitShortcut?: (event: KeyboardEvent<HTMLTextAreaElement>) => void;
    minRows?: number;
    maxRows?: number;
    className?: string;
    ref?: Ref<HTMLTextAreaElement>;
  };

export type TextareaProps = Omit<
  TextareaControlProps,
  "minRows" | "maxRows" | "className"
> & {
  limit?: number;
  messages?: Partial<TextareaMessages>;
  className?: string;
  style?: CSSProperties;
  inputClassName?: string;
};

type ControlInternals = {
  /** Ids placed in `aria-describedby` after the field ids and before the consumer's own (FCC-04). */
  describedByExtra?: string | undefined;
  style?: CSSProperties;
};

const supportsFieldSizing = () =>
  typeof CSS !== "undefined" &&
  typeof CSS.supports === "function" &&
  CSS.supports("field-sizing", "content");

/** Grows the control to its content where `field-sizing: content` is missing. */
function useGrowFallback(
  el: HTMLTextAreaElement | null,
  value: string,
  active: boolean,
) {
  useLayoutEffect(() => {
    if (!el || !active) return;
    el.style.height = "auto";
    const edge = el.offsetHeight - el.clientHeight;
    el.style.height = `${el.scrollHeight + edge}px`;
  }, [el, value, active]);
}

/** FCC-05: never on focus or first keystroke; first run on blur; live after the first error. */
function useTextareaValidation(
  value: string,
  validate: FieldControlProps<string>["validate"],
  onValidityChange: FieldControlProps<string>["onValidityChange"],
) {
  const [outcome, setOutcome] = useState<ValidationOutcome | null>(null);
  const shownError = useRef(false);
  const run = useRef(0);
  const abort = useRef<AbortController | null>(null);
  const latest = useRef({ validate, onValidityChange, outcome });
  latest.current = { validate, onValidityChange, outcome };

  const settle = useCallback((next: ValidationOutcome | null) => {
    const prev = latest.current.outcome;
    if (prev?.tone === next?.tone && prev?.message === next?.message) return;
    latest.current.outcome = next;
    setOutcome(next);
    latest.current.onValidityChange?.(next);
  }, []);

  const check = useCallback(
    (next: string) => {
      const fn = latest.current.validate;
      if (!fn) return;
      abort.current?.abort();
      const controller = new AbortController();
      abort.current = controller;
      const id = ++run.current;
      const apply = (r: ValidationOutcome | null) => {
        if (id !== run.current) return;
        if (r?.tone === "error") shownError.current = true;
        settle(r);
      };
      const result = fn(next, { signal: controller.signal });
      if (result instanceof Promise) void result.then(apply, () => {});
      else apply(result);
    },
    [settle],
  );

  useEffect(() => () => abort.current?.abort(), []);

  const onChange = useCallback(
    (next: string) => {
      if (shownError.current) check(next);
    },
    [check],
  );
  const onBlur = useCallback(() => check(value), [check, value]);
  return { outcome, onChange, onBlur };
}

/** The native control. Stateful: owns value, validation timing, unavailable and loading. */
export function TextareaControl({
  value: valueProp,
  defaultValue,
  onValueChange,
  onSubmitShortcut,
  minRows = DEFAULT_MIN_ROWS,
  maxRows = DEFAULT_MAX_ROWS,
  invalid: invalidProp,
  required: requiredProp,
  readOnly: readOnlyProp,
  disabled: disabledProp,
  loading,
  unavailable,
  validate,
  onValidityChange,
  className,
  style,
  ref,
  onKeyDown,
  onBlur,
  describedByExtra,
  "aria-describedby": describedBy,
  ...props
}: TextareaControlProps & ControlInternals) {
  // CC-26: the Field supplies what the control leaves unset; explicit props win.
  const field = useFieldContext();
  const required = requiredProp ?? field?.required;
  const readOnly = readOnlyProp ?? field?.readOnly;
  const disabled = disabledProp ?? field?.disabled;
  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Textarea value",
  });
  const [el, setEl] = useState<HTMLTextAreaElement | null>(null);
  const merged = useMergedRef<HTMLTextAreaElement>(setEl, ref);
  const validation = useTextareaValidation(value, validate, onValidityChange);
  const showBusy = useDelayedFlag(
    loading === true || field?.validating === true,
  );
  const growFallback = useRef(!supportsFieldSizing()).current;
  useGrowFallback(el, value, growFallback);

  const named = props["aria-label"] || props["aria-labelledby"];
  useEffect(() => {
    if (!el || named) return;
    if (el.labels && el.labels.length === 0) {
      warnOnce(
        "textarea-name",
        "Textarea has no accessible name: give it a Field label, aria-label or aria-labelledby (TXT-01).",
      );
    }
  }, [el, named]);

  const isUnavailable = unavailable !== undefined && !disabled;
  const invalid =
    invalidProp ??
    (field?.invalid || validation.outcome?.tone === "error" ? true : undefined);
  // R-11: the field's description or message, then the counter, then the consumer's own.
  const describedByIds =
    [field?.describedBy, describedByExtra, describedBy]
      .filter(Boolean)
      .join(" ") || undefined;

  const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (
      onSubmitShortcut &&
      event.key === "Enter" &&
      (event.ctrlKey || event.metaKey) &&
      !event.nativeEvent.isComposing
    ) {
      event.preventDefault();
      onSubmitShortcut(event);
    }
  };
  const handleBlur = (event: FocusEvent<HTMLTextAreaElement>) => {
    onBlur?.(event);
    validation.onBlur();
  };

  const rows = {
    "--x-textarea-min-rows": minRows,
    "--x-textarea-max-rows": maxRows,
    ...style,
  } as CSSProperties;

  const control = (
    <textarea
      {...props}
      id={props.id ?? field?.controlId}
      ref={merged}
      value={value}
      onChange={(event) => {
        if (isUnavailable) return;
        setValue(event.target.value);
        validation.onChange(event.target.value);
      }}
      onKeyDown={handleKeyDown}
      onBlur={handleBlur}
      required={required}
      disabled={disabled}
      readOnly={readOnly || isUnavailable || undefined}
      placeholder={
        readOnly && value === "" && !props.placeholder
          ? EMPTY_VALUE
          : props.placeholder
      }
      {...(describedByIds ? { "aria-describedby": describedByIds } : {})}
      aria-invalid={invalid ? true : undefined}
      aria-required={required ? true : undefined}
      aria-disabled={
        isUnavailable || (field?.busy && !disabled) ? true : undefined
      }
      aria-busy={showBusy ? true : undefined}
      data-slot="textarea-control"
      data-invalid={invalid ? "" : undefined}
      data-required={required ? "" : undefined}
      data-readonly={readOnly ? "" : undefined}
      data-disabled={disabled || isUnavailable ? "" : undefined}
      data-unavailable={isUnavailable ? "" : undefined}
      data-loading={loading ? "" : undefined}
      style={rows}
      className={cn(textareaVariants(), className)}
    />
  );

  if (isUnavailable) {
    return (
      <UnavailableTooltip reason={unavailable.reason as string}>
        {control}
      </UnavailableTooltip>
    );
  }
  return control;
}

const codePoints = (text: string) => Array.from(text).length;

function LimitAnnouncer({
  count,
  limit,
  message,
}: {
  count: number;
  limit: number;
  message: string;
}) {
  const announce = useAnnounce();
  const previous = useRef(count);
  useEffect(() => {
    if (previous.current < limit && count >= limit) {
      announce(message, { politeness: "polite", key: "textarea:limit" });
    }
    previous.current = count;
  }, [count, limit, message, announce]);
  return null;
}

export function TextareaCounter({
  id,
  state,
  text,
}: {
  id?: string;
  state: "ok" | "warn" | "over";
  text: string;
}) {
  return (
    <p
      id={id}
      data-slot="textarea-counter"
      data-state={state}
      className={counterVariants({ state })}
    >
      {state === "warn" ? <Icon name="warning" size={12} /> : null}
      {text}
    </p>
  );
}

/** Wrapper, control and counter. `countOverride` exists for the gallery, which draws fixed counts. */
export function TextareaInternal({
  limit,
  messages: messagesProp,
  className,
  style,
  inputClassName,
  value: valueProp,
  defaultValue,
  onValueChange,
  validate,
  invalid,
  countOverride,
  loading,
  ...props
}: TextareaProps & { countOverride?: number }): ReactNode {
  const messages = { ...useTextareaMessages(), ...messagesProp };
  const counterId = useId();
  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Textarea value",
  });
  const showSpinner = useDelayedFlag(loading === true);
  const count = countOverride ?? codePoints(value);
  const hasLimit = limit !== undefined;
  const over = hasLimit && count > limit;
  const shown = hasLimit && count >= Math.ceil(limit * COUNTER_FROM);
  const state = over ? "over" : hasLimit && count === limit ? "warn" : "ok";

  const composed: FieldControlProps<string>["validate"] = hasLimit
    ? (next, context) => {
        const extra = codePoints(next) - limit;
        return extra > 0
          ? { tone: "error", message: messages.overLimit(extra) }
          : (validate?.(next, context) ?? null);
      }
    : validate;

  return (
    <div
      data-slot="textarea"
      className={cn("relative grid w-full min-w-0 max-w-form gap-1", className)}
      style={style}
    >
      <TextareaControl
        {...props}
        value={value}
        onValueChange={setValue}
        validate={composed}
        loading={loading}
        invalid={invalid ?? (over ? true : undefined)}
        describedByExtra={shown ? counterId : undefined}
        className={inputClassName}
      />
      {showSpinner ? (
        <span
          aria-hidden
          data-slot="textarea-spinner"
          className="pointer-events-none absolute top-2 right-3 text-fg-muted"
        >
          <Icon
            name="spinner"
            size={16}
            className="animate-spin duration-spin motion-reduce:animate-none"
          />
        </span>
      ) : null}
      {hasLimit ? (
        shown ? (
          <TextareaCounter
            id={counterId}
            state={state}
            text={messages.characterCount(count, limit)}
          />
        ) : (
          <span
            aria-hidden
            data-slot="textarea-counter-space"
            className="h-4"
          />
        )
      ) : null}
      {hasLimit ? (
        <LimitAnnouncer
          count={count}
          limit={limit}
          message={messages.limitReachedAnnouncement}
        />
      ) : null}
    </div>
  );
}

export function Textarea(props: TextareaProps): ReactNode {
  return <TextareaInternal {...props} />;
}
