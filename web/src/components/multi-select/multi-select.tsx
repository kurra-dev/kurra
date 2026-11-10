import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";

import {
  AnchoredOverlay,
  AnchoredOverlayAnchor,
  AnchoredOverlayTrigger,
} from "@/components/anchored-overlay";
import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { Tag } from "@/components/tag";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { MultiSelectContext } from "./multi-select.context";
import { useMultiSelectMessages } from "./multi-select.messages";
import { MultiSelectPopup } from "./multi-select.popup";
import type {
  MultiSelectProps,
  MultiSelectValidity,
} from "./multi-select.types";
import {
  chevronClass,
  chipClass,
  chipsContainerClass,
  chipsClass,
  innerClass,
  multiSelectVariants,
  overflowClass,
  summaryInnerClass,
  summaryTriggerClass,
  triggerClass,
} from "./multi-select.variants";

export const MIN_OPTIONS = 7;
export const MAX_OPTIONS = 50;
export const ANNOUNCE_DEBOUNCE_MS = 300;
const VISIBLE_WIDE = 3;
const VISIBLE_NARROW = 2;
const EMPTY: readonly string[] = [];
// The specimen chip starts its text 6px in (the Tag default is 8px); inline so no utility order can win.
const chipStyle = { paddingInlineStart: "6px" } as const;

const sameSet = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length && a.every((v) => b.includes(v));

/**
 * Choose several from 7 to 50 options with search; the selection shows as chips. `form` updates per toggle,
 * `filter` holds a draft while the popup is open and applies on close (MSL-06).
 */
export function MultiSelect(props: MultiSelectProps) {
  const {
    variant = "form",
    options,
    value,
    defaultValue,
    onValueChange,
    open,
    defaultOpen,
    onOpenChange,
    query,
    defaultQuery,
    onQueryChange,
    status = "ready",
    error,
    invalid: invalidProp,
    min,
    max,
    onValidityChange,
    selectAll = false,
    unavailable,
    disabled: disabledProp,
    required: requiredProp,
    name,
    form,
    placeholder,
    display = "chips",
    renderOption,
    triggerRef,
    messages: messageOverrides,
    className,
    style,
    ref,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    ...rest
  } = props;
  const field = useFieldContext();
  const announce = useAnnounce();
  const format = useFormat();
  const messages = { ...useMultiSelectMessages(), ...messageOverrides };
  const disabled = disabledProp ?? field?.disabled ?? false;
  const required = requiredProp ?? field?.required ?? false;
  const invalid = invalidProp ?? field?.invalid ?? false;
  const attrs = useUnavailable(unavailable, disabled);
  const blocked = disabled || attrs.blocked;

  const [committed, setCommitted] = useControllableState<readonly string[]>({
    value,
    defaultValue,
    fallback: EMPTY,
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "MultiSelect value",
  });
  const [isOpen, setIsOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "MultiSelect open",
  });
  const [q, setQ] = useControllableState<string>({
    value: query,
    defaultValue: defaultQuery,
    fallback: "",
    onChange: onQueryChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "MultiSelect query",
  });

  const expanded = isOpen && !blocked;
  const catalogOrder = useCallback(
    (values: readonly string[]) =>
      options.filter((o) => values.includes(o.value)).map((o) => o.value),
    [options],
  );

  // Filter: a draft while open, applied on any close (MSL-06, open question 4).
  const [draft, setDraft] = useState<readonly string[] | null>(null);
  const draftRef = useRef<readonly string[] | null>(null);
  const committedRef = useRef(committed);
  committedRef.current = committed;
  const wasOpen = useRef(false);
  useEffect(() => {
    if (variant !== "filter") return;
    if (expanded) {
      draftRef.current = committed;
      setDraft(committed);
    } else if (wasOpen.current) {
      const pending = draftRef.current;
      draftRef.current = null;
      setDraft(null);
      if (pending && !sameSet(pending, committedRef.current)) {
        setCommitted(catalogOrder(pending));
      }
    }
    wasOpen.current = expanded;
    // A controlled value change during open replaces the draft.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expanded, variant, committed]);
  // An uncontrolled query resets when the popup closes.
  useEffect(() => {
    if (!expanded) setQ("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expanded]);

  const usingDraft = variant === "filter" && expanded && draft !== null;
  const current = catalogOrder(usingDraft ? draft : committed);
  const selected = useMemo(() => new Set(current), [current.join("\u0000")]); // eslint-disable-line react-hooks/exhaustive-deps

  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const validityOf = (n: number): MultiSelectValidity => {
    if ((min !== undefined && n < min) || (max !== undefined && n > max)) {
      return {
        valid: false,
        reason: min !== undefined && n < min ? "min" : "max",
        message: messages.limitMessage(min, max),
      };
    }
    return { valid: true };
  };
  const change = (next: readonly string[]) => {
    const ordered = catalogOrder(next);
    if (sameSet(ordered, current)) return;
    if (usingDraft) {
      draftRef.current = ordered;
      setDraft(ordered);
    } else {
      setCommitted(ordered);
    }
    onValidityChange?.(validityOf(ordered.length));
    clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      announce(messages.selectedCount(ordered.length), {
        politeness: "polite",
        key: "multi-select:count",
      });
    }, ANNOUNCE_DEBOUNCE_MS);
  };

  const groups = new Set(options.map((o) => o.group ?? ""));
  const canSelectAll =
    selectAll && groups.size <= 1 && options.length <= MAX_OPTIONS;
  useEffect(() => {
    if (options.length < MIN_OPTIONS || options.length > MAX_OPTIONS) {
      warnOnce(
        "multi-select-count",
        `MultiSelect holds ${MIN_OPTIONS} to ${MAX_OPTIONS} options; use a checkbox group or a grouped checklist (MSL-01).`,
      );
    }
    if (selectAll && !canSelectAll) {
      warnOnce(
        "multi-select-select-all",
        "MultiSelect selectAll needs one group of 50 or fewer options (MSL-10).",
      );
    }
  }, [options.length, selectAll, canSelectAll]);

  const needle = q.trim().toLowerCase();
  const filtered = needle
    ? options.filter(
        (o) =>
          o.label.toLowerCase().includes(needle) ||
          o.value.toLowerCase().includes(needle),
      )
    : options;

  const loadingShown = useDelayedFlag(status === "loading");

  const root = useRef<HTMLDivElement | null>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const skipRestore = useRef(false);
  const pendingFocus = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (expanded) {
      pendingFocus.current = null;
      return;
    }
    // The page behind a sheet is inert until the layer store settles: retry for a few frames.
    const el = pendingFocus.current;
    pendingFocus.current = null;
    if (!el) return;
    let tries = 0;
    let frame = 0;
    const tick = () => {
      el.focus();
      if (document.activeElement !== el && tries++ < 20) {
        frame = requestAnimationFrame(tick);
      }
    };
    tick();
    return () => cancelAnimationFrame(frame);
  }, [expanded]);
  const mergedRoot = useMergedRef<HTMLDivElement>(ref, root);
  const mergedTrigger = useMergedRef<HTMLButtonElement>(triggerRef, trigger);

  const setOpen = (next: boolean) => {
    if (next && blocked) return;
    setIsOpen(next);
  };

  const removeButtons = () =>
    Array.from(
      root.current?.querySelectorAll<HTMLElement>(
        '[data-slot="multi-select-chips"] [data-slot="tag-remove"] button',
      ) ?? [],
    );
  const focusLastChip = () => {
    const buttons = removeButtons();
    const last =
      [...buttons].reverse().find((b) => b.getClientRects().length > 0) ??
      buttons[buttons.length - 1];
    if (!last) return false;
    // Focus after the surface has unmounted: a sheet traps focus until then.
    skipRestore.current = true;
    pendingFocus.current = last;
    setOpen(false);
    return true;
  };
  const removeChip = (chipValue: string) => {
    if (blocked) return;
    const buttons = removeButtons();
    const at = current.indexOf(chipValue);
    const target = buttons[at - 1] ?? trigger.current;
    change(current.filter((v) => v !== chipValue));
    queueMicrotask(() => target?.focus());
  };

  const generated = useId();
  const listId = `${generated}-list`;
  const triggerId = field?.controlId ?? `${generated}-trigger`;
  const title =
    ariaLabel ??
    (ariaLabelledby
      ? document.getElementById(ariaLabelledby)?.textContent
      : undefined) ??
    "";
  const flag = (on: boolean) => (on ? "" : undefined);

  const chips = options.filter((o) => selected.has(o.value));
  const summary = display === "summary";
  const visibleChips = summary ? [] : chips.slice(0, VISIBLE_WIDE);
  const count = chips.length;
  const summaryText =
    count === 0
      ? placeholder
      : count === 1
        ? chips[0]!.label
        : messages.selectedCount(count);
  const describedBy = field?.describedBy;

  const onChipKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== "Backspace" && event.key !== "Delete") return;
    const target = event.target as Element;
    if (!target.closest('[data-slot="tag-remove"]')) return;
    const chipValue = target
      .closest('[data-slot="multi-select-chip"]')
      ?.getAttribute("data-value");
    if (chipValue === null || chipValue === undefined) return;
    event.preventDefault();
    removeChip(chipValue);
  };

  const triggerButton = (
    <AnchoredOverlayTrigger asChild>
      <button
        type="button"
        role="combobox"
        ref={mergedTrigger}
        id={triggerId}
        data-slot="multi-select-trigger"
        data-state={expanded ? "open" : "closed"}
        aria-label={ariaLabel}
        aria-labelledby={
          ariaLabelledby ?? (!ariaLabel && field ? field.labelId : undefined)
        }
        aria-haspopup="listbox"
        aria-expanded={expanded}
        aria-controls={expanded ? listId : undefined}
        aria-invalid={invalid ? true : undefined}
        aria-required={required ? true : undefined}
        aria-describedby={describedBy}
        disabled={disabled}
        {...attrs.attrs}
        title={
          summary && count > 0
            ? format.list(chips.map((o) => o.label))
            : undefined
        }
        className={cn(triggerClass, summary && summaryTriggerClass)}
        onClick={(event) => {
          if (attrs.block(event)) return;
        }}
      >
        {summary ? (
          <span
            data-slot="multi-select-summary"
            className={cn("min-w-0 truncate", count > 0 && "text-fg-default")}
          >
            {summaryText}
          </span>
        ) : count === 0 ? (
          placeholder
        ) : null}
      </button>
    </AnchoredOverlayTrigger>
  );

  const context = {
    options,
    filtered,
    messages,
    selected,
    count,
    query: q,
    setQuery: setQ,
    toggle: (v: string) =>
      change(
        selected.has(v) ? current.filter((x) => x !== v) : [...current, v],
      ),
    clearAll: () => change([]),
    selectAll: () =>
      change(options.filter((o) => !o.unavailable).map((o) => o.value)),
    canSelectAll,
    loadingShown,
    status,
    error,
    renderOption,
    listId,
    title: title || messages.searchLabel,
    triggerRef: trigger,
    focusLastChip,
    closeToTrigger: () => {
      setOpen(false);
      trigger.current?.focus();
    },
    skipRestore,
  };

  return (
    <div
      data-slot="multi-select"
      data-variant={variant}
      data-invalid={flag(invalid)}
      data-disabled={flag(blocked)}
      data-unavailable={flag(attrs.blocked && !disabled)}
      data-loading={flag(loadingShown)}
      {...rest}
      ref={mergedRoot}
      style={style}
      className={cn(
        multiSelectVariants({ variant }),
        !summary && chipsContainerClass,
        className,
      )}
    >
      <MultiSelectContext value={context}>
        <AnchoredOverlay
          owner="combobox"
          open={expanded}
          onOpenChange={setOpen}
        >
          <AnchoredOverlayAnchor asChild>
            <div
              data-slot="multi-select-inner"
              data-state={expanded ? "open" : "closed"}
              data-invalid={flag(invalid)}
              data-disabled={flag(blocked)}
              className={cn(innerClass, summary && summaryInnerClass)}
            >
              {attrs.reason ? (
                <UnavailableTooltip reason={attrs.reason}>
                  {triggerButton}
                </UnavailableTooltip>
              ) : (
                triggerButton
              )}
              {!summary && count > 0 ? (
                <div
                  role="list"
                  data-slot="multi-select-chips"
                  className={chipsClass}
                  onKeyDown={onChipKeyDown}
                >
                  {visibleChips.map((o, i) => (
                    <Tag
                      key={o.value}
                      data-value={o.value}
                      data-slot="multi-select-chip"
                      style={chipStyle}
                      label={o.label}
                      mono={o.mono}
                      disabled={disabled}
                      unavailable={disabled ? undefined : unavailable}
                      messages={{ removeLabel: messages.removeLabel }}
                      onRemove={() => removeChip(o.value)}
                      className={cn(
                        chipClass,
                        i >= VISIBLE_NARROW &&
                          "@max-cq-sm/x-multi-select:hidden",
                      )}
                    />
                  ))}
                </div>
              ) : null}
              {!summary && count > VISIBLE_WIDE ? (
                <button
                  type="button"
                  data-slot="multi-select-overflow"
                  aria-label={messages.overflowLabel(count - VISIBLE_WIDE)}
                  disabled={disabled}
                  {...attrs.attrs}
                  className={cn(
                    overflowClass,
                    "@max-cq-sm/x-multi-select:hidden",
                  )}
                  onClick={(event) => {
                    if (!attrs.block(event)) setOpen(true);
                  }}
                >
                  {messages.overflowText(count - VISIBLE_WIDE)}
                </button>
              ) : null}
              {!summary && count > VISIBLE_NARROW ? (
                <button
                  type="button"
                  data-slot="multi-select-overflow"
                  aria-label={messages.overflowLabel(count - VISIBLE_NARROW)}
                  disabled={disabled}
                  {...attrs.attrs}
                  className={cn(
                    overflowClass,
                    "hidden @max-cq-sm/x-multi-select:inline-flex",
                  )}
                  onClick={(event) => {
                    if (!attrs.block(event)) setOpen(true);
                  }}
                >
                  {messages.overflowText(count - VISIBLE_NARROW)}
                </button>
              ) : null}
              <span
                data-slot="multi-select-icon"
                aria-hidden="true"
                className={chevronClass}
              >
                <Icon name="chevron-down" size={16} />
              </span>
            </div>
          </AnchoredOverlayAnchor>
          {expanded ? <MultiSelectPopup /> : null}
        </AnchoredOverlay>
        {name
          ? current.map((v) => (
              <input key={v} type="hidden" name={name} form={form} value={v} />
            ))
          : null}
      </MultiSelectContext>
    </div>
  );
}
