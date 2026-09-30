import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type Ref,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineValidation } from "@/components/inline-validation";
import { Kbd, useAriaKeyShortcuts } from "@/components/kbd";
import {
  useOpenModalCount,
  useOverlayEscapeClaim,
} from "@/components/overlay-stack";
import { Tag } from "@/components/tag";
import {
  TextInputAdornment,
  TextInputControl,
  textInputVariants,
} from "@/components/text-input";
import {
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
} from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  queryInputMessages,
  type QueryInputMessages,
} from "./query-input.messages";
import {
  chips as chipsOf,
  parseTokens,
  removeToken,
  runAt,
  runs as runsOf,
  segment,
  tokenAt,
  type Chip,
  type InvalidReason,
  type QueryQualifier,
  type QueryToken,
} from "./query-input.query";
import {
  boxClass,
  boxSection,
  chipClass,
  clearClass,
  contentClass,
  inputBase,
  inputLast,
  inputMiddle,
  inputSection,
  queryInputVariants,
  rowFilter,
  rowSection,
  textClass,
  type QueryInputVariants,
} from "./query-input.variants";

/** Registry id of the `/` binding (KBD-03), shared with search-field. */
const SHORTCUT_ID = "focus-search";
const DEBOUNCE_MS = 250;

export type QueryInputProps = Omit<
  ComponentProps<"input">,
  | "type"
  | "value"
  | "defaultValue"
  | "size"
  | "disabled"
  | "readOnly"
  | "required"
  | "className"
  | "style"
  | "children"
  | "ref"
  | "onSubmit"
  | "onChange"
  | "onSelect"
> &
  QueryInputVariants &
  AccessibleName & {
    /** The whole query as one string. What goes in comes out unchanged. */
    value?: string;
    defaultValue?: string;
    onValueChange?: (value: string) => void;
    /** Enter and Clear; the filter variant also 250 ms after the last edit. The exact string, not trimmed. */
    onCommit?: (value: string) => void;
    /** The recognized `key:value` filters. Anything else stays plain text (or an unknown-filter chip). */
    qualifiers: readonly QueryQualifier[];
    /** Submits `name` with the whole query as one hidden input (the visible input holds one run only). */
    name?: string;
    form?: string;
    loading?: boolean;
    shortcut?: boolean;
    messages?: Partial<QueryInputMessages>;
    className?: string;
    style?: CSSProperties;
    inputClassName?: string;
    /** Reaches the visible input, the one in the run that has the caret. */
    ref?: Ref<HTMLInputElement>;
  };

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return !!target.closest(
    'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"]',
  );
}

/** Where a click landed inside a text run, in characters; null when the browser cannot say. */
function offsetInRun(event: MouseEvent, run: HTMLElement): number | null {
  const doc = document as Document & {
    caretPositionFromPoint?: (
      x: number,
      y: number,
    ) => { offsetNode: Node; offset: number } | null;
    caretRangeFromPoint?: (x: number, y: number) => Range | null;
  };
  const { clientX: x, clientY: y } = event;
  const pos = doc.caretPositionFromPoint?.(x, y);
  if (pos) return run.contains(pos.offsetNode) ? pos.offset : null;
  const range = doc.caretRangeFromPoint?.(x, y);
  return range && run.contains(range.startContainer) ? range.startOffset : null;
}

/**
 * A search box whose `key:value` filters are chips and whose free words stay plain text. The value is one string:
 * chips and runs are views over it, and the caret decides which word is still being typed (a word under the caret
 * is text until the caret leaves it). `ref` reaches the visible input, `className` the root (R-09).
 */
export function QueryInput({
  variant = "filter",
  value: valueProp,
  defaultValue,
  onValueChange,
  onCommit,
  qualifiers,
  name,
  form,
  loading = false,
  shortcut = true,
  messages,
  className,
  style,
  inputClassName,
  ref,
  placeholder,
  onKeyDown,
  onFocus,
  onBlur,
  ...rest
}: QueryInputProps) {
  const m = { ...queryInputMessages, ...messages };
  const announce = useAnnounce();
  const modalCount = useOpenModalCount();
  const modalRef = useRef(modalCount);
  modalRef.current = modalCount;
  const problemsId = useId();

  const rootRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const setInputRef = useMergedRef<HTMLInputElement>(ref, inputRef);

  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    name: "QueryInput value",
  });

  // Where the caret is in `value` (null: the field does not have focus) and whether the person is typing.
  const [caret, setCaret] = useState<number | null>(null);
  const [editing, setEditing] = useState(false);
  const [, setTick] = useState(0);
  // Set when focus and caret must survive a re-render that moves the input to another run.
  const keep = useRef<{ caret: number } | null>(null);
  const userEdit = useRef(false);

  const tokens = useMemo(
    () => parseTokens(value, qualifiers),
    [value, qualifiers],
  );
  const at = Math.min(caret ?? value.length, value.length);
  const editingToken = caret !== null && editing ? tokenAt(tokens, at) : null;
  const segments = useMemo(
    () => segment(value, tokens, editingToken),
    [value, tokens, editingToken],
  );
  const allRuns = runsOf(segments);
  const allChips = chipsOf(segments);
  const active = runAt(allRuns, at);
  const isLast = active.ordinal === allRuns.length - 1;

  const commitRef = useRef(onCommit);
  commitRef.current = onCommit;
  const committed = useRef(value);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const cancel = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  const commit = (next: string) => {
    cancel();
    if (next === committed.current) return;
    committed.current = next;
    commitRef.current?.(next);
  };
  useEffect(() => cancel, []);

  const focusAt = (offset: number) => {
    keep.current = { caret: offset };
    setCaret(offset);
    setEditing(false);
    setTick((t) => t + 1);
  };

  const removeChip = (chip: Chip) => {
    const next = removeToken(value, chip);
    const word = chip.token.raw;
    userEdit.current = false;
    setValue(next.value);
    announce(m.removedAnnouncement(word, allChips.length - 1), {
      key: "query-input:announce",
    });
    focusAt(next.caret);
    commit(next.value);
  };

  const focusChip = (ordinal: number) => {
    contentRef.current
      ?.querySelector<HTMLElement>(
        `[data-slot="query-input-chip"][data-ordinal="${ordinal}"] button`,
      )
      ?.focus();
  };

  const clear = () => {
    setValue("");
    commit("");
    focusAt(0);
  };

  const edit = (next: string) => {
    const el = inputRef.current;
    let pos = el?.selectionStart ?? next.length;
    const before = value.slice(active.start, active.end);
    // A word typed straight against a chip starts a new word, so it cannot fuse into the chip's token.
    if (
      active.ordinal > 0 &&
      !/\s/.test(value[active.start - 1] ?? "") &&
      next.length > before.length &&
      next !== "" &&
      !/^\s/.test(next)
    ) {
      next = ` ${next}`;
      pos += 1;
    }
    // ...and one typed straight before the next chip gets a space after it.
    if (
      !isLast &&
      next.length > before.length &&
      next !== "" &&
      !/\s$/.test(next)
    ) {
      next = `${next} `;
    }
    const whole = value.slice(0, active.start) + next + value.slice(active.end);
    keep.current = { caret: active.start + pos };
    userEdit.current = true;
    setCaret(active.start + pos);
    setEditing(true);
    setValue(whole);
    if (variant === "filter") {
      cancel();
      timer.current = setTimeout(() => commit(whole), DEBOUNCE_MS);
    }
  };

  // Put focus and caret back after the input moved to another run (its DOM node was reinserted).
  useLayoutEffect(() => {
    const k = keep.current;
    if (!k) return;
    keep.current = null;
    const el = inputRef.current;
    if (!el) return;
    const pos = Math.max(0, Math.min(k.caret - active.start, el.value.length));
    if (document.activeElement !== el) el.focus();
    if (el.selectionStart !== pos || el.selectionEnd !== pos) {
      el.setSelectionRange(pos, pos);
    }
  });

  // One polite message per chip that typing produced.
  const seen = useRef<string[] | null>(null);
  useEffect(() => {
    const now = allChips.map((c) => c.token.raw);
    const prev = seen.current;
    seen.current = now;
    if (prev && userEdit.current && now.length > prev.length) {
      const pool = [...prev];
      const added = now.filter((raw) => {
        const i = pool.indexOf(raw);
        if (i >= 0) pool.splice(i, 1);
        return i < 0;
      });
      const last = added[added.length - 1];
      if (last !== undefined) {
        announce(m.addedAnnouncement(last, now.length), {
          key: "query-input:announce",
        });
      }
    }
    userEdit.current = false;
  });

  // The `/` key. Ctrl or Cmd K belongs to command-palette.
  useEffect(() => {
    if (!shortcut) return;
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "/" || event.defaultPrevented || event.isComposing)
        return;
      if (event.ctrlKey || event.metaKey || event.altKey) return;
      if (modalRef.current > 0 || isEditableTarget(event.target)) return;
      event.preventDefault();
      focusAt(value.length);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  });

  // One Escape clears; the overlay stack routes it here while focus is inside (OVS-08).
  useOverlayEscapeClaim({
    active: value !== "",
    containerRef: rootRef,
    onEscape: clear,
  });

  const spinner = useDelayedFlag(loading);
  const keyShortcuts = useAriaKeyShortcuts(SHORTCUT_ID) ?? "/";

  const problems = allChips.filter((c) => c.token.kind === "invalid");
  const problemText = (t: QueryToken) => {
    const reason = t.reason as InvalidReason;
    const label = t.label ?? t.key ?? "";
    return reason === "unknown"
      ? m.unknownFilter(t.raw)
      : reason === "negation"
        ? m.negationUnsupported(t.raw, label)
        : m.invalidValue(t.raw, label);
  };

  const runText = value.slice(active.start, active.end);
  const collapsed = () => {
    const el = inputRef.current;
    return !!el && el.selectionStart === el.selectionEnd;
  };
  const blankBefore = () =>
    (
      inputRef.current?.value.slice(0, inputRef.current.selectionStart ?? 0) ??
      ""
    ).trim() === "";
  const blankAfter = () =>
    (
      inputRef.current?.value.slice(inputRef.current.selectionEnd ?? 0) ?? ""
    ).trim() === "";

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (event.key === "Enter") {
      if (event.nativeEvent.isComposing) return;
      event.preventDefault();
      setEditing(false);
      commit(value);
    } else if (event.key === "Escape") {
      if (value !== "") {
        event.preventDefault();
        clear();
      } else event.currentTarget.blur();
    } else if (
      event.shiftKey ||
      event.altKey ||
      event.metaKey ||
      event.ctrlKey
    ) {
      return;
    } else if (
      event.key === "Backspace" &&
      collapsed() &&
      active.ordinal > 0 &&
      blankBefore()
    ) {
      const chip = allChips[active.ordinal - 1];
      if (chip) {
        event.preventDefault();
        removeChip(chip);
      }
    } else if (
      event.key === "ArrowLeft" &&
      collapsed() &&
      active.ordinal > 0 &&
      blankBefore()
    ) {
      event.preventDefault();
      focusChip(active.ordinal - 1);
    } else if (
      event.key === "ArrowRight" &&
      collapsed() &&
      !isLast &&
      blankAfter()
    ) {
      event.preventDefault();
      focusChip(active.ordinal);
    }
  };

  const handleChipKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const host = (event.target as HTMLElement).closest<HTMLElement>(
      '[data-slot="query-input-chip"]',
    );
    if (!host || !(event.target as HTMLElement).closest("button")) return;
    const i = Number(host.dataset.ordinal);
    const chip = allChips[i];
    if (!chip) return;
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      const before = allRuns[i];
      const text = before ? value.slice(before.start, before.end) : "";
      if (i > 0 && text.trim() === "") focusChip(i - 1);
      else focusAt(before?.end ?? 0);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      const next = allRuns[i + 1];
      const text = next ? value.slice(next.start, next.end) : "";
      if (i + 1 < allChips.length && text.trim() === "") focusChip(i + 1);
      else focusAt(next?.start ?? value.length);
    } else if (event.key === "Backspace" || event.key === "Delete") {
      event.preventDefault();
      removeChip(chip);
    }
  };

  const handleBoxMouseDown = (event: MouseEvent<HTMLDivElement>) => {
    const target = event.target as HTMLElement;
    if (target.closest("button, input, [data-slot=kbd]")) return;
    event.preventDefault();
    const chip = target.closest<HTMLElement>('[data-slot="query-input-chip"]');
    if (chip) {
      focusChip(Number(chip.dataset.ordinal));
      return;
    }
    const text = target.closest<HTMLElement>("[data-run]");
    const run = text ? allRuns[Number(text.dataset.run)] : undefined;
    if (text && run) {
      const inside = offsetInRun(event, text);
      focusAt(run.start + (inside ?? run.end - run.start));
    } else focusAt(value.length);
  };

  const chipEl = (chip: Chip) => (
    <Tag
      key={`${chip.token.raw}:${chip.ordinal}`}
      data-slot="query-input-chip"
      data-ordinal={chip.ordinal}
      label={chip.token.raw}
      lead={chip.token.lead}
      invalid={chip.token.kind === "invalid"}
      removeTabIndex={-1}
      messages={{ removeLabel: m.removeLabel }}
      onRemove={() => removeChip(chip)}
      className={chipClass}
    />
  );

  const nodes: ReactNode[] = [];
  let cluster: Chip[] = [];
  const flush = () => {
    const first = cluster[0];
    if (!first) return;
    nodes.push(
      <ul
        key={`chips-${first.ordinal}`}
        role="list"
        aria-label={m.filtersLabel}
        data-slot="query-input-chips"
        className="contents"
        onKeyDown={handleChipKeyDown}
      >
        {cluster.map(chipEl)}
      </ul>,
    );
    cluster = [];
  };
  for (const seg of segments) {
    if (seg.kind === "chip") {
      cluster.push(seg);
      continue;
    }
    if (seg.ordinal === active.ordinal) {
      flush();
      nodes.push(
        <TextInputControl
          {...rest}
          key="input"
          type="search"
          trim={false}
          ref={setInputRef}
          value={runText}
          onValueChange={edit}
          placeholder={value === "" ? placeholder : undefined}
          aria-busy={spinner ? true : undefined}
          aria-keyshortcuts={shortcut ? keyShortcuts : undefined}
          aria-describedby={problems.length > 0 ? problemsId : undefined}
          onKeyDown={handleKeyDown}
          onFocus={(event) => {
            onFocus?.(event);
            if (caret === null) {
              setCaret(
                active.start + (event.currentTarget.selectionStart ?? 0),
              );
            }
          }}
          onSelect={(event) =>
            setCaret(active.start + (event.currentTarget.selectionStart ?? 0))
          }
          onBlur={onBlur}
          className={cn(
            inputBase,
            isLast ? inputLast : inputMiddle,
            variant === "section" && inputSection,
            inputClassName,
          )}
        />,
      );
      continue;
    }
    const text = value.slice(seg.start, seg.end);
    if (!/\S/.test(text)) continue;
    flush();
    nodes.push(
      <span
        key={`run-${seg.ordinal}`}
        data-slot="query-input-text"
        data-run={seg.ordinal}
        className={textClass}
      >
        {text}
      </span>,
    );
  }
  flush();

  const row = variant === "section" ? rowSection : rowFilter;
  const hasHint = shortcut && value === "" && !spinner;
  const hasClear = value !== "" && !spinner;

  return (
    <div
      ref={rootRef}
      role="search"
      data-slot="query-input"
      data-variant={variant}
      data-loading={spinner ? "" : undefined}
      style={style}
      onBlur={(event) => {
        if (keep.current) return;
        if (event.currentTarget.contains(event.relatedTarget as Node | null))
          return;
        setCaret(null);
        setEditing(false);
      }}
      className={cn(queryInputVariants({ variant }), className)}
    >
      <div
        data-slot="query-input-box"
        onMouseDown={handleBoxMouseDown}
        className={cn(
          textInputVariants(),
          boxClass,
          variant === "section" && boxSection,
        )}
      >
        <TextInputAdornment bleed className={cn("self-start pl-3 pr-2", row)}>
          <Icon name="search" size={16} />
        </TextInputAdornment>
        <div
          ref={contentRef}
          data-slot="query-input-content"
          className={cn(contentClass, row)}
        >
          {nodes}
        </div>
        <div className={cn("flex shrink-0 items-center self-start", row)}>
          {spinner ? (
            <TextInputAdornment bleed className="mr-2 self-auto">
              <Icon
                name="spinner"
                size={16}
                className="animate-spin duration-spin motion-reduce:animate-none"
              />
            </TextInputAdornment>
          ) : null}
          {hasHint ? (
            <Kbd
              shortcut={SHORTCUT_ID}
              className="mr-2 @max-cq-hint/x-query-input:hidden"
            />
          ) : null}
          {hasClear ? (
            <IconButton
              aria-label={m.clearLabel}
              className={clearClass}
              onClick={clear}
            >
              <Icon name="close" size={16} />
            </IconButton>
          ) : null}
        </div>
      </div>
      {name ? (
        <input type="hidden" name={name} form={form} value={value} />
      ) : null}
      {problems.length > 0 ? (
        <div
          id={problemsId}
          data-slot="query-input-problems"
          className="grid gap-1"
        >
          {problems.map((c) => (
            <InlineValidation
              key={`${c.token.raw}:${c.ordinal}`}
              id={`${problemsId}-${c.ordinal}`}
              tone="warning"
            >
              {problemText(c.token)}
            </InlineValidation>
          ))}
        </div>
      ) : null}
    </div>
  );
}
