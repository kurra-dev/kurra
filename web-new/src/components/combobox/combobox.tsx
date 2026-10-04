import { Command } from "cmdk";
import { useEffect, useRef, useState, type ReactNode } from "react";

import {
  AnchoredOverlay,
  useAnchoredOverlay,
  type AnchoredOverlayContext,
} from "@/components/anchored-overlay";
import { useFieldContext } from "@/components/field";
import { useOverlayEscapeClaim } from "@/components/overlay-stack";
import {
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  warnOnce,
} from "@/hooks";

import { collectItems, findContent, type ItemInfo } from "./combobox.collect";
import { ComboboxContext, type ComboboxContextValue } from "./combobox.context";
import { refocus } from "./combobox.focus";
import { useComboboxMessages } from "./combobox.messages";
import { matchesQuery } from "./combobox.match";
import type { ComboboxProps } from "./combobox.types";

export const SEARCH_DEBOUNCE_MS = 200;
export const MIN_SEARCH_CHARS = 2;
export const MAX_ITEMS = 50;
export const MAX_RECENTS = 5;
const STATIC_MIN_ITEMS = 12;

/** Hands the overlay api (close with a reason) to the root, which sits outside the overlay. */
function OverlayBridge({
  apiRef,
}: {
  apiRef: { current: AnchoredOverlayContext | null };
}) {
  apiRef.current = useAnchoredOverlay();
  return null;
}

/**
 * Choose one value from more than 12 options or from data loaded on demand. Context only: no element of
 * its own (cmdk's root is `display: contents`); `ref` reaches the input and `className` the field box.
 */
export function Combobox(props: ComboboxProps) {
  const {
    variant = "static",
    value,
    defaultValue,
    onValueChange,
    query,
    defaultQuery,
    onQueryChange,
    open,
    defaultOpen,
    onOpenChange,
    status = "ready",
    error,
    creatable = false,
    onCommit,
    onRevert,
    unavailable,
    disabled: disabledProp,
    required: requiredProp,
    name,
    form,
    fieldName,
    total,
    recents,
    messages: messageOverrides,
    children,
    onSearch,
    resultsFor,
    className,
    style,
    inputClassName,
    ref,
  } = props;
  const field = useFieldContext();
  const announce = useAnnounce();
  const messages = { ...useComboboxMessages(), ...messageOverrides };
  const disabled = disabledProp ?? field?.disabled ?? false;
  const required = requiredProp ?? field?.required ?? false;
  const blocked = disabled || !!unavailable;

  const contentEl = findContent(children);
  const rawChildren = contentEl?.props.children;
  const collected = collectItems(rawChildren);
  const labels = useRef(new Map<string, string>());
  for (const item of collected) labels.current.set(item.value, item.label);

  const [val, setVal] = useControllableState<string | null>({
    value,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Combobox value",
  });
  const start = value ?? defaultValue ?? null;
  const [q, setQ] = useControllableState<string>({
    value: query,
    defaultValue:
      defaultQuery ?? (start !== null ? (labels.current.get(start) ?? "") : ""),
    fallback: "",
    onChange: onQueryChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Combobox query",
  });
  const [isOpen, setIsOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Combobox open",
  });
  const [typed, setTyped] = useState(false);
  const [searched, setSearched] = useState("");
  const [invalid, setInvalid] = useState(false);
  const committedLabel = val === null ? "" : (labels.current.get(val) ?? "");

  // Remote: the last accepted results stay until a response for the current search arrives (CMB-03, CMB-04).
  const accepted = useRef<{ children: ReactNode; items: ItemInfo[] } | null>(
    null,
  );
  const fresh = variant !== "remote" || resultsFor === searched;
  if (fresh || accepted.current === null) {
    accepted.current = { children: rawChildren, items: collected };
  }
  const { children: acceptedChildren, items: acceptedItems } = accepted.current;

  const filterQuery = typed ? q : "";
  const matched =
    variant === "remote"
      ? acceptedItems
      : acceptedItems.filter((i) => matchesQuery(i, filterQuery));
  const shown = matched.slice(0, MAX_ITEMS);
  const shownValues = new Set(shown.map((i) => i.value));
  const matchCount = total ?? matched.length;
  const recentItems =
    filterQuery === ""
      ? (recents ?? [])
          .slice(0, MAX_RECENTS)
          .flatMap((v) => acceptedItems.find((i) => i.value === v) ?? [])
      : [];

  const loadingActive = status === "loading";
  const loadingShown = useDelayedFlag(loadingActive);
  const expanded =
    isOpen &&
    !blocked &&
    !(status === "loading" && shown.length === 0 && !loadingShown);

  const latest = useRef({ onSearch });
  latest.current = { onSearch };
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const scheduleSearch = (text: string) => {
    if (variant !== "remote") return;
    clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      const effective = text.trim().length >= MIN_SEARCH_CHARS ? text : "";
      setSearched(effective);
      if (effective !== "") latest.current.onSearch?.(effective);
    }, SEARCH_DEBOUNCE_MS);
  };

  const fieldRef = useRef<HTMLElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const overlayApi = useRef<AnchoredOverlayContext | null>(null);

  const setOpen = (next: boolean) => {
    if (next && blocked) return;
    setIsOpen(next);
  };

  // Second Escape restores the committed text; the first closes the list (OVS-08 claim).
  useOverlayEscapeClaim({
    active: !isOpen && !blocked && q !== committedLabel,
    containerRef: fieldRef,
    onEscape: () => {
      setQ(committedLabel);
      setTyped(false);
    },
  });

  // Announcements (CMB, G-65): results debounced with the search.
  const count = total ?? shown.length;
  useEffect(() => {
    if (!expanded || status !== "ready") return;
    const t = setTimeout(() => {
      announce(
        count === 0
          ? messages.noResultsAnnouncement
          : messages.resultsAnnouncement(count),
        { politeness: "polite", key: "combobox:results" },
      );
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- messages and announce are stable enough
  }, [expanded, status, count, filterQuery]);

  useEffect(() => {
    if (
      variant === "static" &&
      collected.length > 0 &&
      collected.length <= STATIC_MIN_ITEMS
    ) {
      warnOnce(
        "combobox-few",
        "A static Combobox holds more than 12 options; use Select for 12 or fewer (CMB-01).",
      );
    }
    if (collected.length > MAX_ITEMS) {
      warnOnce(
        "combobox-many",
        `Combobox renders at most ${MAX_ITEMS} options; pass fewer and a total (CMB-05).`,
      );
    }
  }, [variant, collected.length]);

  // An uncontrolled query follows the committed label when the value changes from outside.
  const lastValue = useRef(val);
  useEffect(() => {
    if (lastValue.current === val) return;
    lastValue.current = val;
    if (query === undefined && !typed) setQ(committedLabel);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [val]);

  const context: ComboboxContextValue = {
    variant,
    fieldName,
    messages,
    value: val,
    committedLabel,
    query: q,
    filterQuery,
    open: isOpen,
    expanded,
    blocked,
    disabled,
    unavailable,
    required,
    name,
    form,
    creatable,
    invalid,
    setInvalid,
    status,
    error,
    loadingShown,
    loadingActive,
    shownValues,
    shownCount: shown.length,
    matchCount,
    acceptedChildren,
    recentItems,
    select: (next) => {
      const label = labels.current.get(next) ?? next;
      setVal(next);
      setQ(label);
      setTyped(false);
      overlayApi.current?.close("select");
      announce(messages.selectedAnnouncement(label), {
        politeness: "polite",
        key: "combobox:selected",
      });
    },
    clear: () => {
      setVal(null);
      setQ("");
      setTyped(false);
      refocus(inputRef.current);
    },
    setQuery: (next, wasTyped) => {
      setQ(next);
      setTyped(wasTyped);
      if (wasTyped) {
        setOpen(true);
        scheduleSearch(next);
      }
    },
    setOpen,
    revertOnBlur: () => {
      if (creatable || q === committedLabel) return;
      const text = q;
      setQ(committedLabel);
      setTyped(false);
      setOpen(false);
      if (text.trim() !== "") {
        onRevert?.(text);
        announce(messages.revertedAnnouncement, {
          politeness: "polite",
          key: "combobox:revert",
        });
      }
    },
    commitText: (text) => {
      onCommit?.(text);
      overlayApi.current?.close("select");
    },
    fieldRef,
    inputRef,
    className,
    style,
    inputClassName,
    inputRefProp: ref,
  };

  return (
    <ComboboxContext value={context}>
      <AnchoredOverlay
        owner="combobox"
        open={isOpen && !blocked}
        onOpenChange={setOpen}
      >
        <OverlayBridge apiRef={overlayApi} />
        <Command
          shouldFilter={false}
          vimBindings={false}
          label={fieldName}
          className="contents"
        >
          {children}
          {name ? (
            <input type="hidden" name={name} form={form} value={val ?? ""} />
          ) : null}
        </Command>
      </AnchoredOverlay>
    </ComboboxContext>
  );
}
