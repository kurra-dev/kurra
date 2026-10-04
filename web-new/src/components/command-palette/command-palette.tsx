import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
} from "react";

import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
  useOverlayStack,
  useShortcutGate,
} from "@/components/overlay-stack";
import { suppressTooltipFocus } from "@/components/tooltip";
import {
  useAnnounce,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { PaletteBody } from "./command-palette.body";
import {
  buildEntries,
  type PaletteEntry,
  type PaletteSearchRow,
} from "./command-palette.entries";
import {
  PACKAGE_MIN_CHARS,
  groupCommandResults,
} from "./command-palette.group";
import { useCommandPaletteMessages } from "./command-palette.messages";
import type {
  CommandPackage,
  CommandPaletteProps,
  CommandSelectEvent,
} from "./command-palette.types";
import {
  panelMotion,
  panelPlacement,
  panelSkin,
} from "./command-palette.variants";

/** Set as `aria-keyshortcuts` on the trigger host (R-35). */
// eslint-disable-next-line lingui/no-unlocalized-strings -- aria-keyshortcuts value, not text
export const COMMAND_PALETTE_SHORTCUTS = "Control+K Meta+K";

const DEBOUNCE_MS = 200;
const EMPTY: readonly never[] = [];

type Result = {
  for: string;
  status: "ready" | "error";
  packages: readonly CommandPackage[];
};

/** @internal The panel skin without the overlay: the states draw the static palette inside a stage. */
export function PaletteSurface({
  className,
  ref,
  ...rest
}: ComponentProps<"div">) {
  return (
    <div
      role="dialog"
      aria-modal="true"
      data-slot="command-palette"
      {...rest}
      ref={ref}
      className={cn(panelSkin, className)}
    />
  );
}

/** Keyboard-first overlay: go to a section, find a package in the Tenant, run a creation action. */
export function CommandPalette({
  open: openProp,
  defaultOpen,
  onOpenChange,
  query: queryProp,
  defaultQuery,
  onQueryChange,
  hotkey = "mod+k",
  destinations,
  recent = EMPTY,
  actions = EMPTY,
  tenant,
  searchPackages,
  searchPageHref,
  onSelect,
  messages,
  className,
  ref,
  ...rest
}: CommandPaletteProps & {
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onInteractOutside?: (event: Event) => void;
}) {
  const { onEscapeKeyDown, onInteractOutside, ...panelProps } =
    rest as typeof rest & {
      onEscapeKeyDown?: (event: KeyboardEvent) => void;
      onInteractOutside?: (event: Event) => void;
    };
  const defaultMessages = useCommandPaletteMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const announce = useAnnounce();
  const gate = useShortcutGate();
  const stack = useOverlayStack();

  const [open, setOpen] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a warning
    name: "CommandPalette open",
  });
  const [query, setQuery] = useControllableState<string>({
    value: queryProp,
    defaultValue: defaultQuery,
    fallback: "",
    onChange: onQueryChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a warning
    name: "CommandPalette query",
  });
  const trimmed = query.trim();

  const latest = useRef({ open, gate, stack, setOpen, searchPackages });
  useEffect(() => {
    latest.current = { open, gate, stack, setOpen, searchPackages };
  });

  // Ctrl or Cmd K: the palette owns the chord and its registration (CMD-01, R-07).
  useEffect(() => {
    if (hotkey !== "mod+k") return;
    const onKey = (event: KeyboardEvent) => {
      if (event.isComposing || event.altKey || event.shiftKey) return;
      if (!(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== "k")
        return;
      const now = latest.current;
      if (now.open) {
        event.preventDefault();
        return;
      }
      const verdict = now.gate(event, "palette-chord");
      if (verdict === "suppress") return;
      event.preventDefault();
      if (verdict === "close-overlays-then-fire")
        now.stack.closeAll({ restoreFocus: false });
      now.setOpen(true);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [hotkey]);

  // The query resets when the palette closes (CMD-09).
  const wasOpen = useRef(open);
  useEffect(() => {
    if (wasOpen.current && !open) setQuery("");
    wasOpen.current = open;
  }, [open, setQuery]);

  // Package search (CMD-10): debounce, abort, drop stale results, keep old results until replaced.
  const wanted =
    searchPackages !== undefined && trimmed.length >= PACKAGE_MIN_CHARS;
  const [debounced, setDebounced] = useState(trimmed);
  useEffect(() => {
    if (!open) {
      setDebounced(trimmed);
      return;
    }
    const timer = setTimeout(() => setDebounced(trimmed), DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [trimmed, open]);
  const [result, setResult] = useState<Result | null>(null);
  const hasSearch = searchPackages !== undefined;
  useEffect(() => {
    if (!open) {
      setResult(null);
      return;
    }
    const search = latest.current.searchPackages;
    if (!hasSearch || !search || debounced.length < PACKAGE_MIN_CHARS) {
      setResult(null);
      return;
    }
    const controller = new AbortController();
    search(debounced, { signal: controller.signal }).then(
      (packages) => {
        if (controller.signal.aborted) return;
        setResult({ for: debounced, status: "ready", packages });
      },
      () => {
        if (controller.signal.aborted) return;
        setResult({ for: debounced, status: "error", packages: EMPTY });
      },
    );
    return () => controller.abort();
  }, [debounced, open, hasSearch]);

  const settling = trimmed !== debounced;
  const pending = wanted && (settling || result?.for !== debounced);
  const packages = wanted ? (result?.packages ?? EMPTY) : EMPTY;
  const status = !wanted
    ? "idle"
    : pending
      ? "loading"
      : (result?.status ?? "idle");
  const delayed = useDelayedFlag(pending);
  const showSkeleton = delayed && pending && packages.length === 0;

  const groups = useMemo(
    () =>
      groupCommandResults({
        query,
        recent,
        destinations,
        actions,
        packages,
      }),
    [query, recent, destinations, actions, packages],
  );
  const search = useMemo<PaletteSearchRow | null>(
    () =>
      searchPageHref && trimmed !== ""
        ? {
            label: m.searchPackagesFor(trimmed),
            href: searchPageHref(trimmed),
            context: m.searchContext,
          }
        : null,
    [searchPageHref, trimmed, m],
  );
  const entries = useMemo(() => buildEntries(groups, search), [groups, search]);
  const orderKey = entries.order.join("\n");

  // The active option: first on open and on every new query, kept while it still exists.
  const [value, setValue] = useState("");
  const lastQuery = useRef(query);
  useEffect(() => {
    const changed = lastQuery.current !== query;
    lastQuery.current = query;
    if (changed || !entries.order.includes(value))
      setValue(entries.order[0] ?? "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [orderKey, query, open]);

  // Polite count, once per settled query (G-65).
  const announced = useRef<string | null>(null);
  useEffect(() => {
    if (!open) {
      announced.current = null;
      return;
    }
    if (settling || pending) return;
    const key = `${trimmed}|${entries.order.length}`;
    if (announced.current === key) return;
    announced.current = key;
    announce(m.resultCount(entries.order.length), {
      key: "command-palette:count",
    });
  }, [open, settling, pending, trimmed, entries.order.length, announce, m]);

  const run = useCallback(
    (entry: PaletteEntry, newTab: boolean) => {
      if (entry.unavailable) {
        announce(entry.unavailable.reason, {
          key: "command-palette:unavailable",
        });
        return;
      }
      let prevented = false;
      const event: CommandSelectEvent = {
        kind: entry.kind,
        id: entry.id,
        href: entry.href,
        newTab,
        preventDefault: () => {
          prevented = true;
        },
        get defaultPrevented() {
          return prevented;
        },
      };
      onSelect(event);
      if (prevented) return;
      entry.action?.onRun?.();
      setOpen(false);
    },
    [announce, onSelect, setOpen],
  );

  const inputRef = useRef<HTMLInputElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref);

  return (
    <ModalLayer kind="palette" open={open} onOpenChange={setOpen}>
      <ModalLayerContent
        aria-describedby={undefined}
        {...panelProps}
        ref={merged}
        data-slot="command-palette"
        data-loading={showSkeleton ? "" : undefined}
        onEscapeKeyDown={onEscapeKeyDown}
        onInteractOutside={onInteractOutside}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          inputRef.current?.focus({ preventScroll: true });
        }}
        onCloseAutoFocus={(event) => {
          if (!event.defaultPrevented) suppressTooltipFocus(250);
        }}
        className={cn(panelSkin, panelPlacement, panelMotion, className)}
      >
        <ModalLayerTitle className="sr-only">{m.dialogLabel}</ModalLayerTitle>
        <PaletteBody
          entries={entries}
          query={query}
          onQueryChange={setQuery}
          status={status}
          pending={pending}
          showSkeleton={showSkeleton}
          tenant={tenant}
          messages={m}
          value={value}
          onValueChange={setValue}
          onRun={run}
          inputRef={inputRef}
        />
      </ModalLayerContent>
    </ModalLayer>
  );
}
