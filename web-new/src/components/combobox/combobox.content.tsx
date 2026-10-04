import { Command } from "cmdk";
import { cloneElement, useLayoutEffect, useRef, type ReactNode } from "react";

import {
  AnchoredOverlayContent,
  AnchoredOverlayHeader,
  AnchoredOverlayTitle,
  useAnchoredOverlay,
} from "@/components/anchored-overlay";
import { Icon } from "@/components/icon";
import { SkeletonListRows } from "@/components/skeleton";
import { cn } from "@/lib/utils";

import { findPart, pruneChildren, withoutParts } from "./combobox.collect";
import { RecentContext, useCombobox } from "./combobox.context";
import { ComboboxGroup } from "./combobox.item";
import { SheetSearch } from "./combobox.input";
import { tag } from "./combobox.kind";
import type {
  ComboboxContentProps,
  ComboboxEmptyProps,
  ComboboxErrorProps,
  ComboboxLoadingProps,
  ComboboxStatusRowProps,
} from "./combobox.types";
import {
  contentClass,
  errorRowClass,
  listClass,
  retryClass,
  statusRowClass,
} from "./combobox.variants";

export function ComboboxEmpty({ className, ...props }: ComboboxEmptyProps) {
  return (
    <div
      data-slot="combobox-empty"
      {...props}
      className={cn(statusRowClass, className)}
    />
  );
}
tag(ComboboxEmpty, "empty");

export function ComboboxLoading({
  className,
  children,
  ...props
}: ComboboxLoadingProps) {
  return (
    <div
      data-slot="combobox-loading"
      {...props}
      className={cn(statusRowClass, className)}
    >
      <Icon
        name="spinner"
        size={16}
        className="animate-spin duration-spin motion-reduce:animate-none"
      />
      {children}
    </div>
  );
}
tag(ComboboxLoading, "loading");

export function ComboboxError({
  className,
  children,
  ...props
}: ComboboxErrorProps) {
  return (
    <div
      data-slot="combobox-error"
      {...props}
      className={cn(errorRowClass, className)}
    >
      <Icon name="warning" size={16} />
      {children}
    </div>
  );
}
tag(ComboboxError, "error");

export function ComboboxStatus({
  className,
  ...props
}: ComboboxStatusRowProps) {
  return (
    <div
      data-slot="combobox-status"
      {...props}
      className={cn(statusRowClass, className)}
    />
  );
}
tag(ComboboxStatus, "status");

function Rows({ children }: { children: ReactNode }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxContent");
  const { messages } = ctx;
  const sheet = useAnchoredOverlay().presentation === "sheet";
  const errored = ctx.status === "error" && ctx.error;
  const emptyRow = ctx.status === "ready" && ctx.shownCount === 0;
  const footer = !errored && ctx.matchCount > ctx.shownCount;
  const empty = findPart(children, "empty");
  const loading = findPart(children, "loading");
  const error = findPart(children, "error");
  const status = findPart(children, "status");
  const shownItems = pruneChildren(
    withoutParts(ctx.acceptedChildren),
    ctx.shownValues,
  );
  const showRecents = ctx.filterQuery === "" && ctx.recentItems.length > 0;
  const list = useRef<HTMLDivElement>(null);
  // The committed option is highlighted when the list opens. cmdk only tracks a highlight (and the input's
  // aria-activedescendant) that it set itself, so ask it the way a pointer does.
  useLayoutEffect(() => {
    const row = list.current?.querySelector<HTMLElement>("[data-selected]");
    if (!row || ctx.filterQuery !== "") return;
    row.dispatchEvent(new MouseEvent("pointermove", { bubbles: true }));
    row.scrollIntoView({ block: "nearest" });
    // On open only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <>
      <Command.List
        ref={list}
        label={ctx.fieldName}
        aria-busy={ctx.loadingShown ? true : undefined}
        data-slot="combobox-list"
        className={cn(
          listClass,
          // Under 480 the list shows 6 rows (contract 11).
          sheet && "max-h-[calc(var(--control-h)*6)]",
        )}
        onMouseDown={(event) => event.preventDefault()}
      >
        {errored ? null : (
          <>
            {showRecents ? (
              <RecentContext value={true}>
                <ComboboxGroup label={messages.recentLabel}>
                  {ctx.recentItems.map((item) =>
                    cloneElement(item.element, { key: `recent-${item.value}` }),
                  )}
                </ComboboxGroup>
              </RecentContext>
            ) : null}
            {shownItems}
            {ctx.loadingShown && ctx.shownCount === 0 ? (
              <SkeletonListRows rows={3} lines={1} leading="none" />
            ) : null}
          </>
        )}
      </Command.List>
      {errored ? (
        <ComboboxError {...error?.props}>
          {error?.props.children ?? (
            <>
              <span>{ctx.error?.message}</span>
              {ctx.error?.onRetry ? (
                <button
                  type="button"
                  className={retryClass}
                  onClick={ctx.error.onRetry}
                >
                  {messages.errorRetryLabel}
                </button>
              ) : null}
            </>
          )}
        </ComboboxError>
      ) : null}
      {emptyRow ? (
        <ComboboxEmpty {...empty?.props}>
          {empty?.props.children ??
            (ctx.filterQuery.trim() === ""
              ? messages.noResultsAnnouncement
              : messages.noResults(ctx.filterQuery.trim()))}
        </ComboboxEmpty>
      ) : null}
      {ctx.loadingShown ? (
        <ComboboxLoading {...loading?.props}>
          {loading?.props.children ?? messages.searchingRow}
        </ComboboxLoading>
      ) : null}
      {footer ? (
        <ComboboxStatus {...status?.props}>
          {status?.props.children ??
            messages.showingCount(ctx.shownCount, ctx.matchCount)}
        </ComboboxStatus>
      ) : null}
    </>
  );
}

export function ComboboxContent({
  children,
  className,
  ref,
  onOpenAutoFocus,
  ...props
}: ComboboxContentProps & {
  onOpenAutoFocus?: (event: Event) => void;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxContent");
  const overlay = useAnchoredOverlay();
  const sheet = overlay.presentation === "sheet";
  if (ctx.blocked || !ctx.expanded) return null;
  return (
    <AnchoredOverlayContent
      data-slot="combobox-content"
      role="presentation"
      {...props}
      ref={ref}
      className={cn(!sheet && contentClass, className)}
      onOpenAutoFocus={(event) => {
        onOpenAutoFocus?.(event);
        event.preventDefault();
      }}
    >
      {sheet ? (
        <>
          <AnchoredOverlayHeader>
            <AnchoredOverlayTitle>{ctx.fieldName}</AnchoredOverlayTitle>
          </AnchoredOverlayHeader>
          <SheetSearch />
        </>
      ) : null}
      <Rows>{children}</Rows>
    </AnchoredOverlayContent>
  );
}
tag(ComboboxContent, "content");
