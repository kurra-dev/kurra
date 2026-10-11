import {
  Fragment,
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";

import {
  AnchoredOverlayContent,
  AnchoredOverlayFooter,
  AnchoredOverlayHeader,
  AnchoredOverlayTitle,
  useAnchoredOverlay,
} from "@/components/anchored-overlay";
import { Button } from "@/components/button";
import { CheckboxBox } from "@/components/checkbox";
import { Icon } from "@/components/icon";
import { SkeletonListRows } from "@/components/skeleton";
import { suppressTooltipFocus, UnavailableTooltip } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import { useMultiSelect } from "./multi-select.context";
import {
  contentClass,
  errorRowClass,
  footerClass,
  groupLabelClass,
  listClass,
  monoClass,
  optionClass,
  optionTextClass,
  searchClass,
  searchWrapClass,
  sheetListClass,
  statusRowClass,
} from "./multi-select.variants";
import type { MultiSelectOption } from "./multi-select.types";

function Option({
  option,
  id,
  highlighted,
  onHighlight,
}: {
  option: MultiSelectOption;
  id: string;
  highlighted: boolean;
  onHighlight: () => void;
}) {
  const ctx = useMultiSelect();
  const selected = ctx.selected.has(option.value);
  const blocked = option.unavailable !== undefined;
  const row = (
    <div
      id={id}
      role="option"
      data-slot="multi-select-option"
      aria-selected={selected}
      aria-disabled={blocked ? true : undefined}
      data-selected={selected ? "" : undefined}
      data-highlighted={highlighted ? "" : undefined}
      data-disabled={blocked ? "" : undefined}
      data-unavailable={blocked ? "" : undefined}
      className={optionClass}
      onPointerMove={onHighlight}
      onClick={() => {
        if (!blocked) ctx.toggle(option.value);
      }}
    >
      <CheckboxBox checked={selected} disabled={blocked} />
      {ctx.renderOption ? (
        ctx.renderOption(option, { selected, highlighted })
      ) : (
        <span className={cn(optionTextClass, option.mono && monoClass)}>
          {option.label}
        </span>
      )}
    </div>
  );
  return blocked && typeof option.unavailable?.reason === "string" ? (
    <UnavailableTooltip reason={option.unavailable.reason}>
      {row}
    </UnavailableTooltip>
  ) : (
    row
  );
}

export function MultiSelectPopup() {
  const ctx = useMultiSelect();
  const overlay = useAnchoredOverlay();
  const sheet = overlay.presentation === "sheet";
  return (
    <AnchoredOverlayContent
      data-slot="multi-select-content"
      role="presentation"
      className={cn(!sheet && contentClass)}
      onOpenAutoFocus={(event) => event.preventDefault()}
      onCloseAutoFocus={(event) => {
        if (ctx.skipRestore.current) event.preventDefault();
        ctx.skipRestore.current = false;
        suppressTooltipFocus();
      }}
    >
      <PopupBody sheet={sheet} />
    </AnchoredOverlayContent>
  );
}

// A child of the content: it mounts only once the surface exists, so the search can take focus.
function PopupBody({ sheet }: { sheet: boolean }) {
  const ctx = useMultiSelect();
  const base = useId();
  const search = useRef<HTMLInputElement>(null);
  const rows = ctx.filtered;
  const [hi, setHi] = useState(() =>
    Math.max(
      0,
      rows.findIndex((o) => ctx.selected.has(o.value)),
    ),
  );
  const index = Math.min(hi, rows.length - 1);
  const listed = ctx.status !== "error" && !ctx.loadingShown;
  const activeId = index >= 0 && listed ? `${base}-opt-${index}` : undefined;

  // The surface is hidden until placed and cannot take focus; retry for a few frames.
  useEffect(() => {
    let tries = 0;
    let frame = 0;
    const tick = () => {
      const el = search.current;
      if (!el) return;
      el.focus({ preventScroll: true });
      if (document.activeElement !== el && tries++ < 30) {
        frame = requestAnimationFrame(tick);
      }
    };
    tick();
    return () => cancelAnimationFrame(frame);
  }, []);

  useEffect(() => {
    if (!activeId) return;
    document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
  }, [activeId]);

  const move = (delta: number) => {
    if (rows.length === 0) return;
    setHi(Math.max(0, Math.min(rows.length - 1, index + delta)));
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        move(1);
        break;
      case "ArrowUp":
        event.preventDefault();
        move(-1);
        break;
      case "Enter": {
        event.preventDefault();
        const option = rows[index];
        if (option && !option.unavailable) ctx.toggle(option.value);
        break;
      }
      case "Tab":
        event.preventDefault();
        ctx.closeToTrigger();
        break;
      case "Backspace":
        if (event.currentTarget.value === "" && ctx.focusLastChip()) {
          event.preventDefault();
        }
        break;
      default:
    }
  };

  const errored = ctx.status === "error" && ctx.error;
  const loading = ctx.loadingShown && !errored;
  const empty = ctx.status === "ready" && rows.length === 0;

  let previous: string | undefined;
  return (
    <>
      {sheet ? (
        <AnchoredOverlayHeader>
          <AnchoredOverlayTitle>{ctx.title}</AnchoredOverlayTitle>
        </AnchoredOverlayHeader>
      ) : null}
      <div className={searchWrapClass}>
        <input
          ref={search}
          data-slot="multi-select-search"
          role="searchbox"
          type="text"
          aria-label={ctx.messages.searchLabel}
          aria-controls={ctx.listId}
          aria-activedescendant={activeId}
          placeholder={ctx.messages.searchLabel}
          autoComplete="off"
          spellCheck={false}
          value={ctx.query}
          className={searchClass}
          onChange={(event) => {
            ctx.setQuery(event.target.value);
            setHi(0);
          }}
          onKeyDown={onKeyDown}
        />
      </div>
      <div
        id={ctx.listId}
        role="listbox"
        aria-label={ctx.title}
        aria-multiselectable="true"
        aria-busy={loading ? true : undefined}
        data-slot="multi-select-list"
        className={cn(listClass, sheet && sheetListClass)}
        onMouseDown={(event) => event.preventDefault()}
      >
        {errored || loading
          ? null
          : rows.map((option, i) => {
              const header =
                option.group !== undefined && option.group !== previous
                  ? option.group
                  : undefined;
              previous = option.group;
              return (
                <Fragment key={option.value}>
                  {header !== undefined ? (
                    <div
                      role="presentation"
                      aria-hidden="true"
                      data-slot="multi-select-group-label"
                      className={groupLabelClass}
                    >
                      {header}
                    </div>
                  ) : null}
                  <Option
                    option={option}
                    id={`${base}-opt-${i}`}
                    highlighted={i === index}
                    onHighlight={() => setHi(i)}
                  />
                </Fragment>
              );
            })}
        {loading ? (
          <SkeletonListRows rows={3} lines={1} leading="none" />
        ) : null}
      </div>
      {errored ? (
        <div data-slot="multi-select-error" className={errorRowClass}>
          <Icon name="warning" size={16} />
          <span>{ctx.error?.message}</span>
          {ctx.error?.onRetry ? (
            <Button variant="ghost" className="h-6" onClick={ctx.error.onRetry}>
              {ctx.messages.errorRetryLabel}
            </Button>
          ) : null}
        </div>
      ) : null}
      {empty ? (
        <div data-slot="multi-select-empty" className={statusRowClass}>
          {ctx.messages.noResults(ctx.query)}
        </div>
      ) : null}
      <AnchoredOverlayFooter
        data-slot="multi-select-footer"
        className={cn(footerClass, !sheet && "flex")}
      >
        <span>{ctx.messages.selectedCount(ctx.count)}</span>
        <span className="flex items-center gap-1">
          {ctx.canSelectAll ? (
            <Button
              variant="ghost"
              className="h-6"
              tabIndex={sheet ? undefined : -1}
              onClick={ctx.selectAll}
            >
              {ctx.messages.selectAll}
            </Button>
          ) : null}
          <Button
            variant="ghost"
            className="h-6"
            tabIndex={sheet ? undefined : -1}
            onClick={ctx.clearAll}
          >
            {ctx.messages.clearAll}
          </Button>
        </span>
      </AnchoredOverlayFooter>
    </>
  );
}
