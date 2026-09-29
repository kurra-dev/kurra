import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type ComponentProps,
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type Ref,
} from "react";

import { useFieldContext } from "@/components/field";
import { InlineValidation } from "@/components/inline-validation";
import { Tag } from "@/components/tag";
import {
  TextInputControl,
  useFieldControl,
  type FieldControlProps,
  type Validator,
} from "@/components/text-input";
import { useAnnounce, useMergedRef, warnOnce } from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import { tagInputMessages, type TagInputMessages } from "./tag-input.messages";
import {
  tagInputBox,
  tagInputChip,
  tagInputControl,
  tagInputVariants,
} from "./tag-input.variants";

export const TAG_INPUT_MAX_ENTRIES = 20;
export const TAG_INPUT_LIMIT_NOTICE_AT = 16;

export type EntryValidator = (
  entry: string,
) => { tone: "error"; message: ReactNode } | null;

const EMPTY: readonly string[] = [];
const flag = (on: boolean | undefined) => (on ? "" : undefined);

type TagInputBase = Omit<
  ComponentProps<"input">,
  | "type"
  | "value"
  | "defaultValue"
  | "size"
  | "maxLength"
  | "max"
  | "children"
  | "ref"
  | "className"
  | "style"
  | "name"
  | "form"
  | "required"
  | "disabled"
  | "readOnly"
  | "aria-label"
  | "aria-labelledby"
  | "aria-describedby"
  | "autoComplete"
  | "inputMode"
> &
  Omit<FieldControlProps<readonly string[]>, "validate"> & {
    value?: readonly string[];
    defaultValue?: readonly string[];
    onValueChange?: (value: readonly string[]) => void;
    validate?: Validator<readonly string[]>;
    identifier?: boolean;
    messages?: Partial<TagInputMessages>;
    className?: string;
    style?: CSSProperties;
    /** Reaches the inner `input` (layout allowlist minus width, R-09). */
    inputClassName?: string;
    ref?: Ref<HTMLInputElement>;
  };

export type TagInputProps = TagInputBase &
  (
    | { variant?: "free"; validateEntry?: EntryValidator }
    | { variant: "validated"; validateEntry: EntryValidator }
  ) &
  Partial<AccessibleName>;

type Rejection = { entry: string; message: ReactNode };

/** A list of short free-form values as removable chips (Enter, comma or paste adds). */
export function TagInput({
  variant = "free",
  value,
  defaultValue,
  onValueChange,
  validate,
  onValidityChange,
  validateEntry,
  identifier = false,
  placeholder,
  messages,
  className,
  style,
  inputClassName,
  ref,
  invalid,
  required,
  disabled,
  readOnly,
  loading,
  unavailable,
  name,
  form,
  id,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  onKeyDown,
  onPaste,
  onBlur,
  ...native
}: TagInputProps) {
  const m = { ...tagInputMessages, ...messages };
  const field = useFieldContext();
  const announce = useAnnounce();
  const statusId = useId();
  const errorId = useId();
  const listRef = useRef<HTMLUListElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const setRef = useMergedRef<HTMLInputElement>(ref, inputRef);
  const [draft, setDraft] = useState("");
  const [error, setError] = useState<ReactNode>(null);
  const [stop, setStop] = useState(0);

  const state = useFieldControl<readonly string[]>({
    value,
    defaultValue: defaultValue ?? EMPTY,
    onValueChange,
    invalid,
    loading,
    unavailable,
    validate,
    onValidityChange,
    required,
    disabled,
    readOnly,
  });
  const entries = state.value;
  const count = entries.length;
  const off = state.resolved.disabled === true;
  const ro = state.resolved.readOnly === true;
  const blocked = !off && unavailable !== undefined;
  const locked = off || ro || blocked;
  const atLimit = count >= TAG_INPUT_MAX_ENTRIES;
  const shownInvalid = state.invalid || error !== null;

  useEffect(() => {
    if (variant === "validated" && !validateEntry) {
      warnOnce(
        "tag-input-validate-entry",
        "TagInput variant validated needs validateEntry (TGI section 3).",
      );
    }
  }, [variant, validateEntry]);

  const buttons = () =>
    Array.from(
      listRef.current?.querySelectorAll<HTMLElement>(
        '[data-slot="tag-remove"] button',
      ) ?? [],
    );

  // One roving tab stop for the chips, then the input (TGI-03, G-85).
  useLayoutEffect(() => {
    const at = Math.min(stop, count - 1);
    buttons().forEach((b, i) =>
      b.setAttribute("tabindex", i === at ? "0" : "-1"),
    );
  });

  const focusChip = (i: number) => {
    const list = buttons();
    const at = Math.max(0, Math.min(i, list.length - 1));
    setStop(at);
    list[at]?.focus();
  };

  const remove = (i: number) => {
    if (locked) return;
    const entry = entries[i];
    if (entry === undefined) return;
    const next = entries.filter((_, at) => at !== i);
    state.setValue(next);
    announce(m.removedAnnouncement(entry, next.length), {
      key: "tag-input:announce",
    });
    setStop(Math.max(0, Math.min(i, next.length - 1)));
    inputRef.current?.focus();
  };

  const addEntries = (tokens: readonly string[], pasted: boolean) => {
    const next = [...entries];
    const rejected: Rejection[] = [];
    for (const raw of tokens) {
      const entry = raw.trim();
      if (!entry) continue;
      if (next.includes(entry)) {
        rejected.push({ entry, message: m.duplicate(entry) });
      } else if (next.length >= TAG_INPUT_MAX_ENTRIES) {
        rejected.push({
          entry,
          message: m.limitNotice(TAG_INPUT_MAX_ENTRIES),
        });
      } else {
        const outcome = validateEntry?.(entry) ?? null;
        if (outcome) rejected.push({ entry, message: outcome.message });
        else next.push(entry);
      }
    }
    const added = next.length - count;
    if (added > 0) {
      state.setValue(next);
      announce(
        m.addedAnnouncement(next[next.length - 1] as string, next.length),
        {
          key: "tag-input:announce",
        },
      );
    }
    if (pasted) {
      if (rejected.length > 0) {
        const left = rejected.map((r) => r.entry);
        setDraft(left.join(" "));
        setError(m.rejectedEntries(left));
      } else {
        setError(null);
      }
    } else if (rejected.length > 0) {
      setError(rejected[0]?.message ?? null);
    } else {
      setDraft("");
      setError(null);
    }
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented || locked) return;
    const typed = draft.trim();
    if (event.key === "Enter" || event.key === ",") {
      if (event.key === "," || typed) event.preventDefault();
      if (typed) addEntries([typed], false);
    } else if (event.key === "Tab") {
      if (typed) addEntries([typed], false);
    } else if (
      (event.key === "Backspace" || event.key === "ArrowLeft") &&
      draft === "" &&
      count > 0
    ) {
      event.preventDefault();
      focusChip(count - 1);
    }
  };

  const handlePaste = (event: ClipboardEvent<HTMLInputElement>) => {
    onPaste?.(event);
    if (event.defaultPrevented || locked) return;
    const text = event.clipboardData.getData("text");
    if (!/[,\s]/.test(text.trim())) return;
    event.preventDefault();
    addEntries(text.split(/[,\s]+/), true);
  };

  const handleChipKeyDown = (event: KeyboardEvent<HTMLUListElement>) => {
    const button = (event.target as HTMLElement).closest("button");
    if (!button) return;
    const i = buttons().indexOf(button);
    if (i < 0) return;
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      if (i > 0) focusChip(i - 1);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      if (i < count - 1) focusChip(i + 1);
      else inputRef.current?.focus();
    } else if (event.key === "Backspace" || event.key === "Delete") {
      event.preventDefault();
      remove(i);
    }
  };

  const handleChipFocus = (event: FocusEvent<HTMLUListElement>) => {
    const button = (event.target as HTMLElement).closest("button");
    const i = button ? buttons().indexOf(button) : -1;
    if (i >= 0) setStop(i);
  };

  const handleBlur = (event: FocusEvent<HTMLInputElement>) => {
    onBlur?.(event);
  };

  const handleGroupBlur = (event: FocusEvent<HTMLDivElement>) => {
    if (event.currentTarget.contains(event.relatedTarget as Node | null))
      return;
    if (!locked) state.handleBlur();
  };

  const handleBoxClick = (event: MouseEvent<HTMLDivElement>) => {
    if (event.target === event.currentTarget) inputRef.current?.focus();
  };

  const statusText =
    count >= TAG_INPUT_LIMIT_NOTICE_AT
      ? m.limitNotice(TAG_INPUT_MAX_ENTRIES)
      : m.statusText(count);
  const describedBy = [statusId, error !== null ? errorId : undefined]
    .filter(Boolean)
    .join(" ");
  const groupName =
    ariaLabelledBy === undefined && ariaLabel === undefined && field
      ? { "aria-labelledby": field.labelId }
      : { "aria-label": ariaLabel, "aria-labelledby": ariaLabelledBy };

  return (
    <div
      data-slot="tag-input"
      data-variant={variant}
      style={style}
      className={cn(tagInputVariants({ variant }), className)}
    >
      <div
        role="group"
        {...groupName}
        data-slot="tag-input-box"
        data-invalid={flag(shownInvalid)}
        data-readonly={flag(ro || blocked)}
        data-disabled={flag(off)}
        onClick={handleBoxClick}
        onBlur={handleGroupBlur}
        className={tagInputBox}
      >
        <ul
          ref={listRef}
          data-slot="tag-input-list"
          className="contents"
          onKeyDown={handleChipKeyDown}
          onFocus={handleChipFocus}
        >
          {entries.map((entry, i) => (
            <Tag
              key={`${entry}:${i}`}
              data-slot="tag-input-item"
              label={entry}
              mono={identifier}
              disabled={off}
              unavailable={blocked ? unavailable : undefined}
              messages={{ removeLabel: m.removeLabel }}
              onRemove={() => remove(i)}
              className={cn(
                tagInputChip,
                ro && "[&_[data-slot=tag-remove]]:hidden ps-2 pe-2",
              )}
            />
          ))}
        </ul>
        <TextInputControl
          {...native}
          id={id}
          ref={setRef}
          {...(field
            ? {}
            : { "aria-label": ariaLabel, "aria-labelledby": ariaLabelledBy })}
          value={draft}
          onValueChange={(next) => {
            setDraft(next);
            setError(null);
          }}
          placeholder={atLimit ? undefined : placeholder}
          {...(identifier
            ? ({
                identifier: true,
                autoComplete: "off",
                inputMode: "text",
              } as const)
            : {})}
          readOnly={ro || atLimit}
          disabled={off}
          required={state.resolved.required}
          unavailable={unavailable}
          invalid={shownInvalid}
          loading={loading}
          trim={false}
          aria-disabled={atLimit ? true : undefined}
          aria-describedby={describedBy}
          onKeyDown={handleKeyDown}
          onPaste={handlePaste}
          onBlur={handleBlur}
          className={cn(
            tagInputControl,
            count > 0 && "read-only:placeholder:text-transparent",
            inputClassName,
          )}
        />
        {name
          ? entries.map((entry, i) => (
              <input
                key={`${entry}:${i}`}
                type="hidden"
                name={name}
                form={form}
                value={entry}
                disabled={off}
              />
            ))
          : null}
      </div>
      <p
        id={statusId}
        data-slot="tag-input-status"
        className="m-0 text-small text-fg-muted"
      >
        {statusText}
      </p>
      {error !== null ? (
        <InlineValidation
          id={errorId}
          data-slot="tag-input-error"
          tone="error"
          className="gap-pill-header"
        >
          {error}
        </InlineValidation>
      ) : null}
    </div>
  );
}
