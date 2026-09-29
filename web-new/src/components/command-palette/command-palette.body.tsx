import { Command } from "cmdk";
import {
  useEffect,
  useLayoutEffect,
  useRef,
  type KeyboardEvent,
  type MouseEvent,
  type Ref,
  type ReactNode,
} from "react";

import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Chip } from "@/components/chip-scoped-label";
import {
  Kbd,
  KbdProvider,
  useKbdPlatform,
  type KbdMessages,
} from "@/components/kbd";
import { Skeleton } from "@/components/skeleton";
import { VerdictPill, type Verdict } from "@/components/verdict-pill";
import { truncateMiddle, useIsTruncated, useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import { splitMatch } from "./command-palette.group";
import type { PaletteEntries, PaletteEntry } from "./command-palette.entries";
import { chainId, KEY, paletteKbdRegistry } from "./command-palette.registry";
import type {
  CommandPackage,
  CommandPaletteMessages,
} from "./command-palette.types";
import {
  emptyClass,
  footerClass,
  groupClass,
  hintClass,
  inputClass,
  inputRow,
  itemClass,
  keyHints,
  labelClass,
  listScroller,
  markClass,
} from "./command-palette.variants";

export type PackagesStatus = "idle" | "loading" | "ready" | "error";

export type PaletteBodyProps = {
  entries: PaletteEntries;
  query: string;
  onQueryChange: (query: string) => void;
  status: PackagesStatus;
  /** A request is debouncing or in flight: no empty state yet. */
  pending: boolean;
  showSkeleton: boolean;
  tenant: string;
  messages: CommandPaletteMessages;
  value: string;
  onValueChange: (value: string) => void;
  onRun: (entry: PaletteEntry, newTab: boolean) => void;
  inputRef?: Ref<HTMLInputElement>;
  /** Scaffolding only: the states cap the list at the specimen's 320px. */
  scrollerClassName?: string;
};

function Highlight({ text, query }: { text: string; query: string }) {
  const parts = splitMatch(text, query);
  if (!parts) return <>{text}</>;
  return (
    <>
      {parts.before}
      <mark data-slot="command-palette-match" className={markClass}>
        {parts.match}
      </mark>
      {parts.after}
    </>
  );
}

const VERSION_MAX = 24;

// A result row has no room for a reason; the pill's own dev hint about one does not apply (HANDOFFS).
function PackageVerdict({ verdict }: { verdict: Verdict }) {
  return verdict === "allowed" || verdict === "scanning" ? (
    <VerdictPill verdict={verdict} />
  ) : (
    <VerdictPill verdict={verdict} reason={undefined} />
  );
}

// An end-truncated label carries its full text as a title, only while it is cut (G-41). The overlay matrix refuses a tooltip
// over the palette (OVS section 8), so the native title is the route; the row's accessible name always has the full text.
function Truncated({
  full,
  className,
  children,
  ...rest
}: {
  full: string;
  className: string;
  children: ReactNode;
  "data-slot"?: string;
}) {
  const { ref, truncated } = useIsTruncated<HTMLSpanElement>();
  return (
    <span
      {...rest}
      ref={ref}
      title={truncated ? full : undefined}
      className={className}
    >
      {children}
    </span>
  );
}

function PackageLabel({ pkg, query }: { pkg: CommandPackage; query: string }) {
  return (
    <Truncated
      full={`${pkg.name} ${pkg.version}`}
      className={cn(labelClass, "text-mono")}
      data-slot="command-palette-package"
    >
      <Highlight text={pkg.name} query={query} />{" "}
      <span className="text-fg-muted">
        {truncateMiddle(pkg.version, VERSION_MAX)}
      </span>
    </Truncated>
  );
}

function Option({
  entry,
  query,
  onRun,
}: {
  entry: PaletteEntry;
  query: string;
  onRun: (entry: PaletteEntry) => void;
}) {
  const unavailable = entry.unavailable !== undefined;
  // cmdk always writes aria-disabled from its own `disabled` prop, which the palette never passes (R-04);
  // the DOM attribute is set here so the row is unavailable but still an ordinary, reachable option.
  const sync = (el: HTMLDivElement | null) => {
    if (!el) return;
    if (unavailable) {
      el.setAttribute("aria-disabled", "true");
      el.setAttribute("data-disabled", "");
    }
  };
  return (
    <Command.Item
      ref={sync}
      value={entry.value}
      onSelect={() => onRun(entry)}
      data-slot="command-palette-item"
      data-unavailable={unavailable ? "" : undefined}
      data-verdict={entry.pkg?.verdict}
      className={itemClass}
    >
      <Icon name={entry.icon} size={16} />
      {entry.pkg ? (
        <PackageLabel pkg={entry.pkg} query={query} />
      ) : (
        <Truncated full={entry.label} className={labelClass}>
          <Highlight
            text={entry.label}
            query={entry.kind === "search" ? "" : query}
          />
        </Truncated>
      )}
      {entry.pkg ? (
        <span className="flex items-center gap-2">
          <EcosystemTile
            ecosystem={entry.pkg.ecosystem}
            variant="glyph"
            size="sm"
          />
          <PackageVerdict verdict={entry.pkg.verdict} />
        </span>
      ) : entry.unavailable ? (
        <span className={hintClass}>{entry.unavailable.reason}</span>
      ) : entry.context ? (
        <span className={hintClass}>{entry.context}</span>
      ) : null}
      {unavailable ? null : entry.chain ? (
        <ChainHint chain={entry.chain} />
      ) : null}
    </Command.Item>
  );
}

function ChainHint({ chain }: { chain: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("flex items-center gap-1", "pointer-coarse:hidden")}
    >
      <Kbd shortcut={chainId(chain)} usage="reference" />
    </span>
  );
}

function Group({
  heading,
  children,
}: {
  heading: string;
  children: ReactNode;
}) {
  return (
    <Command.Group
      heading={heading}
      data-slot="command-palette-group"
      className={groupClass}
    >
      {children}
    </Command.Group>
  );
}

function SkeletonRows() {
  return (
    <>
      <div className="flex min-h-9 items-center border-l-2 border-transparent px-2">
        <Skeleton className="flex-1" />
      </div>
      <div className="flex min-h-9 items-center border-l-2 border-transparent px-2">
        <Skeleton className="max-w-[60%] flex-1" />
      </div>
    </>
  );
}

function NoResults({
  query,
  messages,
}: {
  query: string;
  messages: CommandPaletteMessages;
}) {
  const text = messages.noResults(query);
  const at = text.indexOf(query);
  // One text node after the query: two adjacent nodes drift by 1/64 px against one.
  const tail = `${at < 0 ? "" : text.slice(at + query.length)}${SENTENCE}${messages.noResultsHint}`;
  return (
    <div
      role="presentation"
      data-slot="command-palette-empty"
      className={emptyClass}
    >
      {at < 0 ? (
        `${text}${tail}`
      ) : (
        <>
          {text.slice(0, at)}
          <span className="[font-family:var(--font-mono)] tabular-nums">
            {query}
          </span>
          {tail}
        </>
      )}
    </div>
  );
}
const SENTENCE = ". ";

function Footer({
  tenant,
  messages,
}: {
  tenant: string;
  messages: CommandPaletteMessages;
}) {
  const hint = (id: string, key?: Partial<KbdMessages>) => (
    <Kbd shortcut={id} usage="reference" messages={key} />
  );
  return (
    <div data-slot="command-palette-footer" className={footerClass}>
      <span aria-hidden="true" className={keyHints}>
        {hint(KEY.up)}
        {hint(KEY.down)}
        {messages.navigateHint}
        {hint(KEY.enter)}
        {messages.openHint}
        {hint(KEY.esc, { keyEsc: messages.escapeLabel })}
        {messages.closeHint}
      </span>
      <span className="flex-1" />
      <Chip mono>{tenant}</Chip>
    </div>
  );
}

/** The palette content (input, list, footer). Static: the states draw it, CommandPalette runs it. */
export function PaletteBody({
  entries,
  query,
  onQueryChange,
  status,
  pending,
  showSkeleton,
  tenant,
  messages,
  value,
  onValueChange,
  onRun,
  inputRef,
  scrollerClassName,
}: PaletteBodyProps) {
  const platform = useKbdPlatform();
  const newTab = useRef(false);
  const listRef = useRef<HTMLDivElement | null>(null);
  const { order } = entries;

  const inputNode = useRef<HTMLInputElement | null>(null);
  const mergedInput = useMergedRef<HTMLInputElement>(inputRef, inputNode);

  // cmdk only updates aria-activedescendant when it changes the value itself; the palette controls the value
  // (arrow keys reach unavailable rows), so the id of the selected option is written here.
  useLayoutEffect(() => {
    const selected = [
      ...(listRef.current?.querySelectorAll<HTMLElement>("[cmdk-item]") ?? []),
    ].find((el) => el.getAttribute("data-value") === value);
    for (const el of [
      inputNode.current,
      listRef.current?.querySelector("[cmdk-list]"),
    ]) {
      if (!el) continue;
      if (selected) el.setAttribute("aria-activedescendant", selected.id);
      else el.removeAttribute("aria-activedescendant");
    }
    // With no options the popup is collapsed and the list is no listbox (an empty listbox fails aria-required-children).
    const empty = order.length === 0 && !pending;
    inputNode.current?.setAttribute("aria-expanded", String(!empty));
    listRef.current
      ?.querySelector("[cmdk-list]")
      ?.setAttribute("role", empty ? "presentation" : "listbox");
  });

  // A list that scrolls is a tab stop so keyboard users can scroll it without the active option (WCAG 2.1.1).
  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const sync = () => {
      if (el.scrollHeight > el.clientHeight) el.tabIndex = 0;
      else el.removeAttribute("tabindex");
    };
    sync();
    const observer = new ResizeObserver(sync);
    observer.observe(el);
    const content = el.querySelector("[cmdk-list]");
    if (content) observer.observe(content);
    return () => observer.disconnect();
  });

  useEffect(() => {
    [...(listRef.current?.querySelectorAll<HTMLElement>("[cmdk-item]") ?? [])]
      .find((el) => el.getAttribute("data-value") === value)
      ?.scrollIntoView?.({ block: "nearest" });
  }, [value, order]);

  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const last = order.length - 1;
    if (last < 0) return;
    const at = order.indexOf(value);
    let next: number | null = null;
    if (event.key === "ArrowDown") next = at < 0 || at === last ? 0 : at + 1;
    else if (event.key === "ArrowUp") next = at <= 0 ? last : at - 1;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = last;
    if (next === null) return;
    event.preventDefault();
    const target = order[next];
    if (target !== undefined) onValueChange(target);
  };

  const run = (entry: PaletteEntry) => {
    const tab = newTab.current;
    newTab.current = false;
    onRun(entry, tab);
  };
  const noteModifier = (event: MouseEvent | KeyboardEvent) => {
    newTab.current = event.ctrlKey || event.metaKey;
  };

  const total =
    entries.recent.length +
    entries.goTo.length +
    entries.actions.filter((a) => a.kind !== "search").length +
    entries.packages.length;
  const showEmpty = query.trim() !== "" && total === 0 && !pending;
  const showPackages = entries.packages.length > 0 || showSkeleton;

  return (
    <KbdProvider registry={paletteKbdRegistry} platform={platform}>
      <Command
        label={messages.dialogLabel}
        shouldFilter={false}
        loop
        disablePointerSelection
        vimBindings={false}
        value={value}
        onValueChange={onValueChange}
        onKeyDown={(event) => {
          if (event.key === "Enter") noteModifier(event);
          else move(event);
        }}
        onClickCapture={noteModifier}
        className="flex min-h-0 flex-1 flex-col"
      >
        <div data-slot="command-palette-input" className={inputRow}>
          <Icon name="search" size={16} />
          <Command.Input
            ref={mergedInput}
            value={query}
            onValueChange={onQueryChange}
            placeholder={messages.placeholder}
            className={inputClass}
          />
          <span aria-hidden="true">
            <Kbd
              shortcut={KEY.esc}
              usage="reference"
              messages={{ keyEsc: messages.escapeLabel }}
            />
          </span>
        </div>
        <div
          ref={listRef}
          // Mouse presses keep focus in the input; a scrolling list is also reachable by Tab (see the effect).
          onMouseDown={(event) => event.preventDefault()}
          className={cn(listScroller, scrollerClassName)}
        >
          <Command.List
            label={messages.dialogLabel}
            data-slot="command-palette-list"
            aria-busy={pending ? true : undefined}
          >
            {entries.recent.length > 0 ? (
              <Group heading={messages.recentLabel}>
                {entries.recent.map((e) => (
                  <Option key={e.value} entry={e} query="" onRun={run} />
                ))}
              </Group>
            ) : null}
            {entries.goTo.length > 0 ? (
              <Group heading={messages.goToLabel}>
                {entries.goTo.map((e) => (
                  <Option key={e.value} entry={e} query={query} onRun={run} />
                ))}
              </Group>
            ) : null}
            {showEmpty ? (
              <NoResults query={query.trim()} messages={messages} />
            ) : null}
            {entries.actions.length > 0 ? (
              <Group heading={messages.actionsLabel}>
                {entries.actions.map((e) => (
                  <Option key={e.value} entry={e} query={query} onRun={run} />
                ))}
              </Group>
            ) : null}
            {showPackages ? (
              <Group heading={messages.packagesLabel}>
                {entries.packages.length > 0 ? (
                  entries.packages.map((e) => (
                    <Option key={e.value} entry={e} query={query} onRun={run} />
                  ))
                ) : (
                  <SkeletonRows />
                )}
              </Group>
            ) : null}
          </Command.List>
          {status === "error" ? (
            <InlineAlert tone="error" data-slot="command-palette-error">
              {messages.packageSearchUnavailable}
            </InlineAlert>
          ) : null}
        </div>
        <Footer tenant={tenant} messages={messages} />
      </Command>
    </KbdProvider>
  );
}
