import {
  useEffect,
  useId,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type Ref,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { CopyControl, SecretCopyScope } from "@/components/copy-control";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import {
  TextInput,
  type FieldControlProps,
  type ValidationOutcome,
  type Validator,
} from "@/components/text-input";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  formatUtcTimestamp,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useSecretInputMessages,
  type SecretInputMessages,
} from "./secret-input.messages";
import { relativeAge } from "./secret-input.time";
import {
  SECRET_MASK_LENGTH,
  SECRET_REVEAL_TIMEOUT_MS,
  type SecretCreatedOnceProps,
  type SecretEntryProps,
  type SecretInputProps,
  type SecretStoredProps,
} from "./secret-input.types";
import {
  hintClass,
  maskClass,
  noticeClass,
  onceCopyClass,
  inputBaseClass,
  revealedClass,
  onceValueClass,
  secretInputVariants,
  setClass,
  trailingButtonClass,
} from "./secret-input.variants";

const NESTING =
  '[data-slot="table-row"],[data-slot="drawer-content"],[data-slot="toast-item"]';

function useNestingWarning(ref: { current: Element | null }) {
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if (ref.current?.closest(NESTING)) {
      warnOnce(
        "secret-input-nesting",
        "SecretInput belongs in a dialog or a full-page create form, never in a table row, drawer or toast (SEC-11).",
      );
    }
  }, [ref]);
}

// SEC-07: a validation message never echoes the value (dev only, and the value is not logged).
function guardValidator(
  validate: Validator<string> | undefined,
): Validator<string> | undefined {
  if (!validate || !import.meta.env.DEV) return validate;
  const check = (value: string, outcome: ValidationOutcome | null) => {
    if (
      value &&
      outcome &&
      typeof outcome.message === "string" &&
      outcome.message.includes(value)
    ) {
      warnOnce(
        "secret-input-echo",
        "A validation message contains the secret value (SEC-07).",
      );
    }
  };
  return (value, context) => {
    const result = validate(value, context);
    if (result && typeof (result as Promise<unknown>).then === "function") {
      return (result as Promise<ValidationOutcome | null>).then((outcome) => {
        check(value, outcome);
        return outcome;
      });
    }
    check(value, result as ValidationOutcome | null);
    return result;
  };
}

type EntryBodyProps = Omit<FieldControlProps<string>, "readOnly"> & {
  msg: SecretInputMessages;
  /** The root box, for focus containment. */
  rootRef: { current: HTMLElement | null };
  value?: string;
  defaultValue?: "";
  onValueChange?: (value: string) => void;
  onClear?: () => void;
  capsLockHint?: boolean;
  inputClassName?: string;
  ref?: Ref<HTMLInputElement>;
  id?: string;
  onKeyDown?: (event: KeyboardEvent<HTMLInputElement>) => void;
  onKeyUp?: (event: KeyboardEvent<HTMLInputElement>) => void;
  onFocus?: (event: FocusEvent<HTMLInputElement>) => void;
  onBlur?: (event: FocusEvent<HTMLInputElement>) => void;
  "aria-label"?: string;
  "aria-labelledby"?: string;
};

/** The password field, reveal toggle, Clear and Caps Lock hint. Shared by the entry and the replace step. */
function EntryBody({
  msg,
  rootRef,
  value: valueProp,
  defaultValue,
  onValueChange,
  onClear,
  capsLockHint = true,
  inputClassName,
  validate,
  ref,
  id,
  disabled: disabledProp,
  unavailable,
  onKeyDown,
  onKeyUp,
  onFocus,
  onBlur,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": describedBy,
  ...rest
}: EntryBodyProps) {
  const field = useFieldContext();
  const hintId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const setInputRef = useMergedRef<HTMLInputElement>(ref, inputRef);
  const [touched, setTouched] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [within, setWithin] = useState(false);
  const [caps, setCaps] = useState(false);

  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "SecretInput value",
  });

  useEffect(() => {
    if (valueProp && import.meta.env.DEV) {
      warnOnce(
        "secret-input-prefill",
        "SecretInput was given a prefilled value: the reveal toggle stays hidden until the person types or pastes (SEC-03).",
      );
    }
    // Mount only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // SEC-04: re-mask on focus leaving the component, on a hidden tab, and after 30 seconds.
  useEffect(() => {
    if (!revealed) return;
    const timer = setTimeout(
      () => setRevealed(false),
      SECRET_REVEAL_TIMEOUT_MS,
    );
    const onVisibility = () => {
      if (document.visibilityState === "hidden") setRevealed(false);
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [revealed]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const onFocusOut = (event: globalThis.FocusEvent) => {
      const next = event.relatedTarget as Node | null;
      if (next && root.contains(next)) return;
      setRevealed(false);
      setWithin(false);
      setCaps(false);
    };
    const onFocusIn = () => setWithin(true);
    root.addEventListener("focusout", onFocusOut);
    root.addEventListener("focusin", onFocusIn);
    return () => {
      root.removeEventListener("focusout", onFocusOut);
      root.removeEventListener("focusin", onFocusIn);
    };
  }, [rootRef]);

  const disabled = disabledProp ?? field?.disabled ?? false;
  const locked = disabled || !!unavailable;
  const showToggle = touched && !locked;
  const showClear = !!onClear && value !== "" && !locked;
  const hintShown = capsLockHint && within && caps;

  const handleValue = (next: string) => {
    setTouched(true);
    setValue(next);
  };
  const syncCaps = (event: KeyboardEvent<HTMLInputElement>) => {
    // eslint-disable-next-line lingui/no-unlocalized-strings -- keyboard modifier name, not copy
    setCaps(event.getModifierState("CapsLock"));
  };

  const trailing = locked ? undefined : (
    <>
      <span
        data-slot="secret-input-visible"
        className={cn(
          "self-center pr-1 text-small text-fg-muted",
          !(showToggle && revealed) && "invisible",
        )}
      >
        {msg.visibleLabel}
      </span>
      {showToggle ? (
        <span data-slot="secret-input-reveal" className="contents">
          <IconButton
            aria-label={revealed ? msg.hideLabel : msg.showLabel}
            aria-pressed={revealed}
            className={trailingButtonClass}
            onClick={() => setRevealed((on) => !on)}
          >
            <Icon name={revealed ? "eye-off" : "eye"} size={16} />
          </IconButton>
        </span>
      ) : (
        <span aria-hidden="true" className="size-control min-w-6 shrink-0" />
      )}
      {showClear ? (
        <span data-slot="secret-input-clear" className="contents">
          <IconButton
            aria-label={msg.clearLabel}
            className={cn(trailingButtonClass, "ms-2")}
            onClick={() => {
              setValue("");
              onClear?.();
              inputRef.current?.focus();
            }}
          >
            <Icon name="close" size={16} />
          </IconButton>
        </span>
      ) : null}
    </>
  );

  return (
    <>
      <TextInput
        {...rest}
        id={id}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        aria-describedby={
          [describedBy, hintShown ? hintId : undefined]
            .filter(Boolean)
            .join(" ") || undefined
        }
        disabled={disabledProp}
        unavailable={unavailable}
        validate={guardValidator(validate)}
        type={revealed ? "text" : "password"}
        trim={false}
        autoComplete="off"
        spellCheck={false}
        autoCapitalize="none"
        autoCorrect="off"
        data-1p-ignore=""
        data-lpignore="true"
        data-bwignore="true"
        data-form-type="other"
        ref={setInputRef}
        value={value}
        onValueChange={handleValue}
        onKeyDown={(event) => {
          onKeyDown?.(event);
          syncCaps(event);
        }}
        onKeyUp={(event) => {
          onKeyUp?.(event);
          syncCaps(event);
        }}
        onFocus={onFocus}
        onBlur={onBlur}
        inputClassName={cn(
          inputBaseClass,
          revealed && revealedClass,
          inputClassName,
        )}
        trailing={trailing}
      />
      {hintShown ? (
        <p id={hintId} data-slot="secret-input-hint" className={hintClass}>
          <Icon name="warning" size={12} />
          {msg.capsLockHint}
        </p>
      ) : null}
    </>
  );
}

function SecretEntry({
  className,
  style,
  messages,
  variant: _variant,
  ref,
  inputClassName,
  onClear,
  capsLockHint,
  onValueChange,
  value,
  defaultValue,
  name,
  form,
  required,
  disabled,
  invalid,
  loading,
  unavailable,
  validate,
  onValidityChange,
  id,
  onKeyDown,
  onKeyUp,
  onFocus,
  onBlur,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": describedBy,
  ...root
}: SecretEntryProps) {
  void _variant;
  const msg = { ...useSecretInputMessages(), ...messages };
  const rootRef = useRef<HTMLDivElement>(null);
  useNestingWarning(rootRef);
  return (
    <div
      {...root}
      ref={rootRef}
      data-slot="secret-input"
      data-secret=""
      data-variant="entry"
      data-density="comfortable"
      style={style}
      className={cn(secretInputVariants({ variant: "entry" }), className)}
    >
      <div data-slot="secret-input-inner" className="grid gap-1">
        <EntryBody
          msg={msg}
          rootRef={rootRef}
          ref={ref}
          inputClassName={inputClassName}
          onClear={onClear}
          capsLockHint={capsLockHint}
          onValueChange={onValueChange}
          value={value}
          defaultValue={defaultValue}
          name={name}
          form={form}
          required={required}
          disabled={disabled}
          invalid={invalid}
          loading={loading}
          unavailable={unavailable}
          validate={validate}
          onValidityChange={onValidityChange}
          id={id}
          onKeyDown={onKeyDown}
          onKeyUp={onKeyUp}
          onFocus={onFocus}
          onBlur={onBlur}
          aria-label={ariaLabel}
          aria-labelledby={ariaLabelledBy}
          aria-describedby={describedBy}
        />
      </div>
    </div>
  );
}

function CreatedOnce({
  value,
  copyControlRef,
  ref,
  messages,
  className,
  style,
  variant: _variant,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": describedBy,
  ...root
}: SecretCreatedOnceProps) {
  void _variant;
  const msg = { ...useSecretInputMessages(), ...messages };
  const field = useFieldContext();
  const noticeId = useId();
  const rootRef = useRef<HTMLDivElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const setBoxRef = useMergedRef<HTMLDivElement>(ref, boxRef);
  useNestingWarning(rootRef);

  const labelledBy = ariaLabelledBy ?? (ariaLabel ? undefined : field?.labelId);
  useEffect(() => {
    if (!ariaLabel && !labelledBy) {
      warnOnce(
        "secret-input-name",
        "SecretInput has no accessible name: give it a field label or aria-label (CC-40).",
      );
    }
  }, [ariaLabel, labelledBy]);

  return (
    <div
      {...root}
      ref={rootRef}
      data-slot="secret-input"
      data-secret=""
      data-variant="created-once"
      data-density="comfortable"
      style={style}
      className={cn(
        secretInputVariants({ variant: "created-once" }),
        className,
      )}
    >
      <div
        ref={setBoxRef}
        data-slot="secret-input-value"
        role="textbox"
        aria-readonly="true"
        aria-multiline="true"
        tabIndex={0}
        aria-label={ariaLabel}
        aria-labelledby={labelledBy}
        aria-describedby={[describedBy ?? field?.describedBy, noticeId]
          .filter(Boolean)
          .join(" ")}
        className={onceValueClass}
      >
        {value}
      </div>
      <div className="flex flex-wrap items-start gap-2">
        <SecretCopyScope>
          <CopyControl
            secret
            variant="labelled"
            value={value}
            noun={msg.copyNoun}
            valueRef={boxRef}
            ref={copyControlRef}
            className={onceCopyClass}
            messages={{ copiedAnnouncement: () => msg.copiedAnnouncement }}
          />
        </SecretCopyScope>
      </div>
      {msg.onceOnlyNotice ? (
        <p
          id={noticeId}
          data-slot="secret-input-notice"
          className={noticeClass}
        >
          <Icon name="info" size={12} />
          {msg.onceOnlyNotice}
        </p>
      ) : null}
    </div>
  );
}

function Stored({
  updatedAt,
  replacing: replacingProp,
  defaultReplacing,
  onReplacingChange,
  onValueChange,
  onCancel,
  unavailable,
  capsLockHint,
  inputClassName,
  ref,
  messages,
  className,
  style,
  variant: _variant,
  name,
  form,
  required,
  invalid,
  validate,
  onValidityChange,
  id,
  onKeyDown,
  onKeyUp,
  onFocus,
  onBlur,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": describedBy,
  ...root
}: SecretStoredProps) {
  void _variant;
  const msg = { ...useSecretInputMessages(), ...messages };
  const rootRef = useRef<HTMLDivElement>(null);
  const setRootRef = useMergedRef<HTMLDivElement>(ref, rootRef);
  const replaceRef = useRef<HTMLButtonElement>(null);
  const entryRef = useRef<HTMLInputElement>(null);
  const focusNext = useRef<"entry" | "replace" | null>(null);
  const [now] = useState(() => Date.now());

  const [replacing, setReplacing] = useControllableState<boolean>({
    value: replacingProp,
    defaultValue: defaultReplacing,
    fallback: false,
    onChange: onReplacingChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "SecretInput replacing",
  });

  // After Replace focus moves to the entry field, after Cancel back to Replace (9.3).
  useEffect(() => {
    if (focusNext.current === "entry" && replacing) entryRef.current?.focus();
    if (focusNext.current === "replace" && !replacing) {
      replaceRef.current?.focus();
    }
    focusNext.current = null;
  }, [replacing]);

  const relative = relativeAge(updatedAt, now, msg.justNow);
  const absolute = formatUtcTimestamp(updatedAt);

  const shared = {
    "data-slot": "secret-input",
    "data-secret": "",
    "data-variant": "stored",
    "data-density": "comfortable",
  } as const;

  if (replacing) {
    return (
      <div
        {...root}
        {...shared}
        ref={setRootRef}
        style={style}
        className={cn(
          secretInputVariants({ variant: "stored" }),
          "items-start gap-2",
          className,
        )}
      >
        <div
          data-slot="secret-input-inner"
          className="grid min-w-field flex-1 gap-1"
        >
          <EntryBody
            msg={msg}
            rootRef={rootRef}
            ref={entryRef}
            inputClassName={inputClassName}
            capsLockHint={capsLockHint}
            onValueChange={onValueChange}
            name={name}
            form={form}
            required={required}
            invalid={invalid}
            validate={validate}
            onValidityChange={onValidityChange}
            id={id}
            onKeyDown={onKeyDown}
            onKeyUp={onKeyUp}
            onFocus={onFocus}
            onBlur={onBlur}
            aria-label={ariaLabel}
            aria-labelledby={ariaLabelledBy}
            aria-describedby={describedBy}
          />
        </div>
        <span data-slot="secret-input-cancel" className="contents">
          <Button
            variant="secondary"
            onClick={() => {
              focusNext.current = "replace";
              setReplacing(false);
              onCancel?.();
            }}
          >
            {msg.cancelLabel}
          </Button>
        </span>
      </div>
    );
  }

  return (
    <div
      {...root}
      {...shared}
      ref={setRootRef}
      style={style}
      className={cn(secretInputVariants({ variant: "stored" }), className)}
    >
      <span
        aria-hidden="true"
        data-slot="secret-input-mask"
        className={maskClass}
      >
        {"•".repeat(SECRET_MASK_LENGTH)}
      </span>
      <span data-slot="secret-input-status" className={setClass}>
        <Icon name="check" size={12} />
        {msg.setLabel}
      </span>
      {relative ? (
        <Tooltip kind="explanation">
          <TooltipTrigger>
            <time
              dateTime={updatedAt}
              tabIndex={0}
              className="focus-ring rounded-sm text-small text-fg-muted"
            >
              {msg.updatedLabel(relative)}
            </time>
          </TooltipTrigger>
          <TooltipContent>{absolute}</TooltipContent>
        </Tooltip>
      ) : null}
      <span data-slot="secret-input-replace" className="contents">
        <Button
          ref={replaceRef}
          variant="secondary"
          aria-label={msg.replaceLabel}
          unavailable={unavailable}
          onClick={() => {
            focusNext.current = "entry";
            setReplacing(true);
          }}
        >
          {msg.replaceShort}
        </Button>
      </span>
    </div>
  );
}

/** A secret field: entry, shown-once, or stored. Never displays a stored value (SEC-02, G-53). */
export function SecretInput(props: SecretInputProps): ReactNode {
  if (props.variant === "created-once") return <CreatedOnce {...props} />;
  if (props.variant === "stored") return <Stored {...props} />;
  return <SecretEntry {...props} />;
}
