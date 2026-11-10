import {
  useEffect,
  useRef,
  type ChangeEvent,
  type ComponentProps,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Kbd, useAriaKeyShortcuts } from "@/components/kbd";
import {
  useOpenModalCount,
  useOverlayEscapeClaim,
} from "@/components/overlay-stack";
import { TextInput, TextInputAdornment } from "@/components/text-input";
import {
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import { normalizeSearchQuery } from "./search-field.query";
import {
  useSearchFieldMessages,
  type SearchFieldMessages,
} from "./search-field.messages";
import {
  boxClass,
  boxSection,
  clearClass,
  inputBase,
  inputSection,
  searchFieldVariants,
  triggerClass,
  type SearchFieldVariants,
} from "./search-field.variants";

/** Registry id of the `/` binding (KBD-03). */
const SHORTCUT_ID = "focus-search";
const DEBOUNCE_MS = 250;

export type SearchFieldProps = Omit<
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
> &
  SearchFieldVariants &
  AccessibleName & {
    query?: string;
    defaultQuery?: string;
    onQueryChange?: (query: string) => void;
    /** Filter: 250 ms after the last change, and at once on Enter, Clear, Escape-clear. Section: Enter. Whitespace-normalized (SRC-12). */
    onCommit?: (query: string) => void;
    resultCount?: number | null;
    loading?: boolean;
    shortcut?: boolean;
    /** Default true: the root is the view's search landmark. False for a second search in the same view (SRC-01). */
    landmark?: boolean;
    /** Default true: Escape clears a non-empty query, then blurs. False keeps the query; Escape only calls `onEscape`. */
    escapeClears?: boolean;
    /** Called for Escape in the field (after the clear when `escapeClears`). With `escapeClears={false}` it replaces the blur. */
    onEscape?: () => void;
    messages?: Partial<SearchFieldMessages>;
    className?: string;
    style?: CSSProperties;
    inputClassName?: string;
    ref?: Ref<HTMLInputElement>;
  };

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return !!target.closest(
    'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"]',
  );
}

/** Free-text search: the Search section field and the filter bar field. `ref` reaches the input, `className` the root (R-09). */
export function SearchField({
  variant = "filter",
  query,
  defaultQuery,
  onQueryChange,
  onCommit,
  resultCount = null,
  loading = false,
  shortcut = true,
  landmark = true,
  escapeClears = true,
  onEscape,
  messages,
  className,
  style,
  inputClassName,
  ref,
  onKeyDown,
  onChange,
  ...rest
}: SearchFieldProps) {
  const msg = { ...useSearchFieldMessages(), ...messages };
  const announce = useAnnounce();
  const modalCount = useOpenModalCount();
  const modalRef = useRef(modalCount);
  modalRef.current = modalCount;

  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const setInputRef = useMergedRef<HTMLInputElement>(ref, inputRef);

  const [value, setValue] = useControllableState<string>({
    value: query,
    defaultValue: defaultQuery,
    fallback: "",
    onChange: onQueryChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "SearchField query",
  });

  const commitRef = useRef(onCommit);
  commitRef.current = onCommit;
  const committed = useRef<string | null>(null);
  if (committed.current === null) {
    committed.current = normalizeSearchQuery(value);
  }
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const cancel = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  const commit = (next: string) => {
    cancel();
    const normalized = normalizeSearchQuery(next);
    if (normalized === committed.current) return;
    committed.current = normalized;
    commitRef.current?.(normalized);
  };
  useEffect(() => cancel, []);

  const clear = () => {
    setValue("");
    commit("");
  };

  const spinner = useDelayedFlag(loading);
  const keyShortcuts = useAriaKeyShortcuts(SHORTCUT_ID) ?? "/";

  // SRC-06: once per distinct count, never on mount.
  const lastCount = useRef(resultCount);
  useEffect(() => {
    if (lastCount.current === resultCount) return;
    lastCount.current = resultCount;
    if (resultCount !== null) {
      announce(msg.resultCount(resultCount), {
        politeness: "polite",
        key: "search-field:count",
      });
    }
  });

  // SRC-04: the `/` key. Ctrl or Cmd K belongs to command-palette.
  useEffect(() => {
    if (!shortcut) return;
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "/" || event.defaultPrevented || event.isComposing)
        return;
      if (event.ctrlKey || event.metaKey || event.altKey) return;
      if (modalRef.current > 0 || isEditableTarget(event.target)) return;
      event.preventDefault();
      inputRef.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [shortcut]);

  // SRC-01, SRC-11: one landmark per view, one field per filter bar.
  useEffect(() => {
    const root = rootRef.current;
    if (!root || !import.meta.env.DEV) return;
    if (document.querySelectorAll('[role="search"]').length > 1) {
      warnOnce(
        "search-field:landmark",
        "More than one role=search in the view; keep one search landmark (SRC-01).",
      );
    }
    const bar = root.closest('[data-slot="toolbar"]');
    if (bar && bar.querySelectorAll('[data-slot="search-field"]').length > 1) {
      warnOnce(
        "search-field:toolbar",
        "Two search fields in one filter bar (SRC-11).",
      );
    }
  }, []);

  // One Escape clears; the overlay stack routes it here while focus is inside (OVS-08).
  const escape = () => {
    if (escapeClears) clear();
    onEscape?.();
  };
  useOverlayEscapeClaim({
    active: value !== "",
    containerRef: rootRef,
    onEscape: escape,
  });

  const handleChange = (event: ChangeEvent<HTMLInputElement>) => {
    onChange?.(event);
  };
  const handleValue = (next: string) => {
    setValue(next);
    if (variant === "filter") {
      cancel();
      timer.current = setTimeout(() => commit(next), DEBOUNCE_MS);
    }
  };
  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (event.key === "Enter") commit(value);
    else if (event.key === "Escape") {
      if (value !== "" || !escapeClears) escape();
      else event.currentTarget.blur();
    }
  };

  const hasHint = shortcut && value === "" && !spinner;
  const hasClear = value !== "" && !spinner;

  return (
    <div
      ref={rootRef}
      role={landmark ? "search" : undefined}
      data-slot="search-field"
      data-variant={variant}
      data-loading={spinner ? "" : undefined}
      style={style}
      className={cn(searchFieldVariants({ variant }), className)}
    >
      <div data-slot="search-field-inner" className="w-full min-w-0">
        <TextInput
          {...rest}
          type="search"
          trim={false}
          ref={setInputRef}
          value={value}
          onValueChange={handleValue}
          onChange={handleChange}
          onKeyDown={handleKeyDown}
          aria-busy={spinner ? true : undefined}
          aria-keyshortcuts={shortcut ? keyShortcuts : undefined}
          className={cn(boxClass, variant === "section" && boxSection)}
          inputClassName={cn(
            inputBase,
            variant === "section" && inputSection,
            inputClassName,
          )}
          leading={
            <TextInputAdornment bleed>
              <Icon name="search" size={16} />
            </TextInputAdornment>
          }
          trailing={
            <>
              {spinner ? (
                <TextInputAdornment bleed className="mr-2">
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
                  className="mr-2 @max-cq-hint/x-search-field:hidden"
                />
              ) : null}
              {hasClear ? (
                <TextInputAdornment bleed>
                  <IconButton
                    aria-label={msg.clearLabel}
                    className={clearClass}
                    onClick={() => {
                      clear();
                      inputRef.current?.focus();
                    }}
                  >
                    <Icon name="close" size={16} />
                  </IconButton>
                </TextInputAdornment>
              ) : null}
            </>
          }
        />
      </div>
    </div>
  );
}

export type SearchTriggerProps = Omit<
  ComponentProps<"button">,
  "type" | "children" | "ref"
> & {
  messages?: Partial<SearchFieldMessages>;
  ref?: Ref<HTMLButtonElement>;
};

/** The top-bar button that looks like a field and takes the person to Search (SRC-08). */
export function SearchTrigger({
  messages,
  className,
  ref,
  ...rest
}: SearchTriggerProps): ReactNode {
  const msg = { ...useSearchFieldMessages(), ...messages };
  const keyShortcuts = useAriaKeyShortcuts(SHORTCUT_ID);
  return (
    <button
      aria-keyshortcuts={keyShortcuts}
      {...rest}
      ref={ref}
      type="button"
      data-slot="search-trigger"
      data-variant="trigger"
      className={cn(triggerClass, className)}
    >
      <Icon name="search" size={16} />
      <span className="flex-1 @max-[768px]/vp:sr-only">{msg.triggerLabel}</span>
      <Kbd shortcut={SHORTCUT_ID} className="@max-[768px]/vp:hidden" />
    </button>
  );
}

export type SearchHighlightProps = Omit<ComponentProps<"mark">, "children"> & {
  text: string;
  query: string;
};

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** Marks each case-insensitive query term in `text`; the text itself never changes (SRC-09). */
export function SearchHighlight({
  text,
  query,
  className,
  ...rest
}: SearchHighlightProps): ReactNode {
  const terms = [
    ...new Set(normalizeSearchQuery(query).toLowerCase().split(" ")),
  ]
    .filter(Boolean)
    .sort((a, b) => b.length - a.length);
  if (terms.length === 0) return text;
  const parts = text.split(
    new RegExp(`(${terms.map(escapeRegExp).join("|")})`, "i"),
  );
  return (
    <>
      {parts.map((part, i) =>
        i % 2 === 1 ? (
          <mark
            key={i}
            {...rest}
            data-slot="search-highlight"
            className={cn(
              "rounded-[2px] bg-match-bg px-px font-semibold text-fg-default",
              className,
            )}
          >
            {part}
          </mark>
        ) : (
          part
        ),
      )}
    </>
  );
}
