import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type CSSProperties,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { CopyControl } from "@/components/copy-control";
import { useFieldContext } from "@/components/field";
import { InlineValidation } from "@/components/inline-validation";
import { TextInput } from "@/components/text-input";
import type { ValidationOutcome, Validator } from "@/components/text-input";
import { TextareaControl } from "@/components/textarea";
import {
  truncateDigest,
  truncateMiddle,
  useAnnounce,
  useControllableState,
  useMergedRef,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  exceedsLimit,
  byteCount,
  lineCount,
  scanJson,
} from "./code-input.json";
import {
  useCodeInputMessages,
  type CodeInputMessages,
} from "./code-input.messages";
import type { CodeInputProps } from "./code-input.types";
import {
  codeInputMultiClass,
  codeInputSingleClass,
  codeInputTypeClass,
  codeInputVariants,
} from "./code-input.variants";

// The specimen's result line puts 6px between glyph and text.
const resultGap = "gap-pill-header";
const DIGEST = /^[a-z0-9_+.-]+:[0-9a-f]{16,}$/i;
const TRUNCATE_AT = 24;
// The specimen draws six rows; the contract says eight. The variable keeps eight as the default (HANDOFFS).
const MIN_ROWS_STYLE = {
  "--x-textarea-min-rows": "var(--x-code-input-min-rows, 8)",
} as CSSProperties;

/** Read-only display form of a long value (G-41); the input keeps the full value. */
const shorten = (value: string) =>
  DIGEST.test(value)
    ? truncateDigest(value)
    : truncateMiddle(value, TRUNCATE_AT * 2);

function checkUrl(
  value: string,
  messages: CodeInputMessages,
): ValidationOutcome | null {
  if (value === "") return null;
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return { tone: "error", message: messages.invalidUrl };
  }
  if (url.protocol !== "https:" || url.hostname === "") {
    return { tone: "error", message: messages.invalidUrl };
  }
  if (url.username !== "" || url.password !== "") {
    return { tone: "error", message: messages.credentialsInUrl };
  }
  return null;
}

function checkJson(
  value: string,
  messages: CodeInputMessages,
): ValidationOutcome | null {
  const result = scanJson(value);
  if (result.ok) return null;
  return {
    tone: "error",
    message: messages.jsonError(
      { line: result.line, column: result.column },
      messages.jsonDetail(result.detail),
    ),
  };
}

const textOf = (message: ReactNode) =>
  typeof message === "string" ? message : "";

/** A technical string entered exactly as typed: one line or JSON. `ref` reaches the control, `className` the box (R-09). */
export function CodeInput(props: CodeInputProps) {
  const {
    variant = "single",
    syntax = "text",
    value: valueProp,
    defaultValue,
    onValueChange,
    validate,
    onValidityChange,
    invalid: invalidProp,
    readOnly: readOnlyProp,
    disabled,
    copyable,
    formatButton = true,
    tooLargeAction,
    messages: messagesProp,
    className,
    style,
    inputClassName,
    ref,
    onPaste,
    "aria-describedby": describedBy,
    "aria-label": ariaLabel,
    ...rest
  } = props as CodeInputProps & {
    syntax?: "text" | "https-url";
    formatButton?: boolean;
    tooLargeAction?: ReactNode;
    onPaste?: (event: ClipboardEvent<HTMLElement>) => void;
    ref?: React.Ref<HTMLInputElement & HTMLTextAreaElement>;
  };
  const multi = variant === "multi";
  const messages = { ...useCodeInputMessages(), ...messagesProp };
  const field = useFieldContext();
  const announce = useAnnounce();
  const resultId = useId();
  const readOnly = readOnlyProp ?? field?.readOnly ?? false;
  const showCopy = (copyable ?? readOnly) && readOnly;

  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "CodeInput value",
  });

  const controlRef = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  const merged = useMergedRef<HTMLInputElement & HTMLTextAreaElement>(
    controlRef,
    ref,
  );

  // The control's own outcome, a Format outcome that replaces it until the next edit, and the size guard.
  const [outcome, setOutcome] = useState<ValidationOutcome | null>(null);
  const [override, setOverride] = useState<
    ValidationOutcome | null | undefined
  >(undefined);
  const [tooLarge, setTooLarge] = useState(false);
  const report = useCallback(
    (next: ValidationOutcome | null) => {
      setOutcome(next);
      onValidityChange?.(next);
    },
    [onValidityChange],
  );

  const builtin = (text: string) =>
    multi
      ? checkJson(text, messages)
      : syntax === "https-url"
        ? checkUrl(text, messages)
        : null;
  const composed: Validator<string> = (text, context) =>
    builtin(text) ?? validate?.(text, context) ?? null;

  const shown = override !== undefined ? override : outcome;
  const invalid =
    invalidProp ??
    (override !== undefined ? override?.tone === "error" : undefined);
  const hasResult = (!field && shown !== null) || tooLarge;
  const describedIds =
    [hasResult ? resultId : undefined, describedBy].filter(Boolean).join(" ") ||
    undefined;

  const message = tooLarge ? messages.tooLarge : textOf(shown?.message);
  useEffect(() => {
    if (message && !field) announce(message, { key: "code-input:result" });
  }, [message, field, announce]);

  const edit = (next: string) => {
    if (multi && exceedsLimit(next)) {
      const grows =
        lineCount(next) > lineCount(value) ||
        byteCount(next) > byteCount(value);
      if (grows) {
        setTooLarge(true);
        return;
      }
    }
    setTooLarge(false);
    setOverride(undefined);
    setValue(next);
  };

  // Single-line paste: trim and drop newlines, insert at the selection (COD-06).
  const caret = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (caret.current === null) return;
    controlRef.current?.setSelectionRange(caret.current, caret.current);
    caret.current = null;
  });
  const handlePaste = (event: ClipboardEvent<HTMLElement>) => {
    onPaste?.(event);
    if (event.defaultPrevented || multi || readOnly) return;
    const text = event.clipboardData.getData("text");
    const cleaned = text.trim().replace(/[\r\n]+/g, "");
    const el = event.currentTarget as HTMLInputElement;
    const start = el.selectionStart ?? value.length;
    const end = el.selectionEnd ?? start;
    event.preventDefault();
    caret.current = start + cleaned.length;
    edit(value.slice(0, start) + cleaned + value.slice(end));
  };

  const format = () => {
    const result = scanJson(value);
    if (!result.ok) {
      const next: ValidationOutcome = {
        tone: "error",
        message: messages.jsonError(
          { line: result.line, column: result.column },
          messages.jsonDetail(result.detail),
        ),
      };
      setOverride(next);
      onValidityChange?.(next);
      return;
    }
    setOverride(null);
    onValidityChange?.(null);
    if (result.text !== value) setValue(result.text);
  };

  // The copy noun comes from the accessible name of the control: "Copy digest".
  const [noun, setNoun] = useState(
    ariaLabel?.toLowerCase() ?? messages.copyNounFallback,
  );
  useEffect(() => {
    if (ariaLabel) return setNoun(ariaLabel.toLowerCase());
    const label = controlRef.current?.labels?.[0]?.textContent?.trim();
    if (label) setNoun(label.toLowerCase());
  }, [ariaLabel]);

  useEffect(() => {
    if (multi) controlRef.current?.setAttribute("wrap", "off");
  }, [multi]);

  const control = {
    ...rest,
    "aria-label": ariaLabel,
    "aria-describedby": describedIds,
    spellCheck: false,
    autoCapitalize: "none",
    autoCorrect: "off",
    autoComplete: "off",
    readOnly: readOnlyProp,
    disabled,
    invalid,
    validate: composed,
    onValidityChange: report,
    value,
    onValueChange: edit,
    onPaste: handlePaste,
  };

  const long = readOnly && !multi && value.length > TRUNCATE_AT * 2;
  const idle =
    "relative [&:not(:hover,:focus-within)_[data-slot=text-input-control]]:text-transparent [&:is(:hover,:focus-within)_[data-slot=code-input-shown]]:hidden";
  // A twin input draws the shortened text so it sits exactly where the real one does.
  const singleOverlay = long ? (
    <input
      aria-hidden
      tabIndex={-1}
      readOnly
      value={shorten(value)}
      data-slot="code-input-shown"
      className={cn(
        "pointer-events-none absolute inset-x-0 inset-y-0 my-auto w-full min-w-0 border-0 bg-transparent px-pad text-fg-default outline-none",
        codeInputTypeClass,
        codeInputSingleClass,
      )}
    />
  ) : undefined;

  return (
    <div
      data-slot="code-input"
      data-variant={variant}
      style={style}
      className={cn(codeInputVariants({ variant }), className)}
    >
      <div data-slot="code-input-inner" className="min-w-0">
        {multi ? (
          <TextareaControl
            {...(control as object)}
            ref={merged}
            minRows={8}
            maxRows={20}
            style={MIN_ROWS_STYLE}
            className={cn(
              codeInputTypeClass,
              codeInputMultiClass,
              inputClassName,
            )}
          />
        ) : (
          <TextInput
            {...(control as object)}
            ref={merged}
            trim={false}
            leading={singleOverlay}
            trailing={
              showCopy ? (
                <span data-slot="code-input-copy" className="contents">
                  <CopyControl
                    variant="standalone"
                    value={value}
                    noun={noun}
                    className="size-control"
                  />
                </span>
              ) : undefined
            }
            className={cn(long && idle)}
            inputClassName={cn(
              codeInputTypeClass,
              codeInputSingleClass,
              inputClassName,
            )}
          />
        )}
      </div>
      {hasResult ? (
        <div data-slot="code-input-result" id={resultId}>
          {tooLarge ? (
            <InlineValidation
              id={`${resultId}-msg`}
              tone="error"
              className={resultGap}
            >
              {messages.tooLarge}
            </InlineValidation>
          ) : shown ? (
            <InlineValidation
              id={`${resultId}-msg`}
              tone={shown.tone}
              className={resultGap}
            >
              {shown.message}
            </InlineValidation>
          ) : null}
          {tooLarge ? tooLargeAction : null}
        </div>
      ) : null}
      {multi && (formatButton || showCopy) ? (
        <div data-slot="code-input-actions" className="flex flex-wrap gap-2">
          {formatButton && !readOnly ? (
            <div data-slot="code-input-format">
              <Button variant="secondary" disabled={disabled} onClick={format}>
                {messages.formatLabel}
              </Button>
            </div>
          ) : null}
          {showCopy ? (
            <span data-slot="code-input-copy" className="contents">
              <CopyControl variant="labelled" value={value} noun={noun} />
            </span>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
