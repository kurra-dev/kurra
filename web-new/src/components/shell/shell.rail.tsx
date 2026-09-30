import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react";

import {
  AnchoredOverlay,
  AnchoredOverlayAnchor,
  AnchoredOverlayContent,
  AnchoredOverlayTrigger,
  useAnchoredOverlay,
} from "@/components/anchored-overlay";
import { CountBadge } from "@/components/count-badge";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import { useShellInternal } from "./shell.context";
import { moveFocus } from "./shell.roving";
import {
  FLYOUT_CLOSE_MS,
  FLYOUT_OPEN_MS,
  type VisibleSection,
} from "./shell.model";
import { ShellNavLink } from "./shell.nav";
import type { ShellSectionId } from "./shell.types";
import {
  flyoutClass,
  flyoutHeadingClass,
  flyoutIconClass,
  listClass,
  railClass,
  railDotClass,
  railExpandClass,
  railItemClass,
  railRuleClass,
} from "./shell.variants";

/** Hover intent (SHL-11): open after 100 ms over the item, close 200 ms after the pointer left item and flyout. */
function useFlyoutIntent(setOpenId: (id: ShellSectionId | null) => void) {
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const clear = useCallback(() => clearTimeout(timer.current), []);
  useEffect(() => clear, [clear]);
  return {
    enter: (id: ShellSectionId) => {
      clear();
      timer.current = setTimeout(() => setOpenId(id), FLYOUT_OPEN_MS);
    },
    hold: clear,
    leave: () => {
      clear();
      timer.current = setTimeout(() => setOpenId(null), FLYOUT_CLOSE_MS);
    },
  };
}

function RailItem({
  section,
  open,
  onOpenChange,
  intent,
}: {
  section: VisibleSection;
  open: boolean;
  onOpenChange: (id: ShellSectionId | null, keyboard?: boolean) => void;
  intent: ReturnType<typeof useFlyoutIntent>;
}) {
  const ctx = useShellInternal("RailItem");
  const flyoutId = useId();
  const itemRef = useRef<HTMLButtonElement | null>(null);
  const pointer = useRef<string>("mouse");
  const keyboardOpen = useRef(false);
  const isCurrent = ctx.current?.sectionId === section.id;
  const attention = section.items.find((i) => i.attention)?.attention ?? null;
  const name = attention
    ? ctx.messages.attentionName(section.label, attention.count)
    : section.label;

  return (
    <AnchoredOverlay
      owner="flyout"
      open={open}
      onOpenChange={(next) => onOpenChange(next ? section.id : null)}
    >
      <AnchoredOverlayAnchor className="flex w-full shrink-0 justify-center">
        <Tooltip kind="name" open={open ? false : undefined}>
          <TooltipTrigger>
            <AnchoredOverlayTrigger asChild>
              <button
                ref={itemRef}
                type="button"
                data-slot="shell-rail-item"
                data-current={isCurrent ? "" : undefined}
                data-highlighted={open ? "" : undefined}
                aria-label={name}
                aria-expanded={open}
                aria-controls={flyoutId}
                className={cn(railItemClass, open && "bg-bg-subtle")}
                onPointerDown={(e: PointerEvent) => {
                  pointer.current = e.pointerType;
                }}
                onPointerEnter={(e: PointerEvent) => {
                  if (e.pointerType !== "touch") intent.enter(section.id);
                }}
                onPointerLeave={(e: PointerEvent) => {
                  if (e.pointerType !== "touch") intent.leave();
                }}
                onClick={(e) => {
                  e.preventDefault();
                  intent.hold();
                  if (e.detail === 0) {
                    keyboardOpen.current = true;
                    onOpenChange(section.id, true);
                  } else if (pointer.current === "touch") {
                    onOpenChange(open ? null : section.id);
                  } else {
                    onOpenChange(section.id);
                  }
                }}
                onKeyDown={(e: KeyboardEvent) => {
                  if (e.key === "ArrowRight" && !open) {
                    e.preventDefault();
                    keyboardOpen.current = true;
                    onOpenChange(section.id, true);
                  }
                }}
              >
                <Icon name={section.icon} size={20} />
                {attention ? (
                  <CountBadge
                    variant="attention"
                    dot
                    count={attention.count}
                    className={railDotClass}
                  />
                ) : null}
              </button>
            </AnchoredOverlayTrigger>
          </TooltipTrigger>
          <TooltipContent side="right">{section.label}</TooltipContent>
        </Tooltip>
      </AnchoredOverlayAnchor>
      <FlyoutContent
        id={flyoutId}
        section={section}
        itemRef={itemRef}
        intent={intent}
        keyboardOpen={keyboardOpen}
      />
    </AnchoredOverlay>
  );
}

function FlyoutContent({
  id,
  section,
  itemRef,
  intent,
  keyboardOpen,
}: {
  id: string;
  section: VisibleSection;
  itemRef: React.RefObject<HTMLButtonElement | null>;
  intent: ReturnType<typeof useFlyoutIntent>;
  keyboardOpen: React.RefObject<boolean>;
}) {
  const overlay = useAnchoredOverlay();
  return (
    <AnchoredOverlayContent
      id={id}
      role="navigation"
      aria-label={section.label}
      side="right"
      data-slot="shell-rail-flyout"
      data-density="comfortable"
      className={flyoutClass}
      onPointerEnter={intent.hold}
      onPointerLeave={intent.leave}
      onOpenAutoFocus={(event) => {
        // Pointer open leaves focus where it is; keyboard open lands on the first link (SHL-11).
        event.preventDefault();
        if (!keyboardOpen.current) return;
        keyboardOpen.current = false;
        (event.currentTarget as HTMLElement | null)
          ?.querySelector?.<HTMLElement>("a[href]")
          ?.focus();
      }}
      onCloseAutoFocus={(event) => {
        if (overlay.closeReasonRef.current === "escape") {
          event.preventDefault();
          itemRef.current?.focus({ preventScroll: true });
        }
      }}
    >
      <div className={flyoutHeadingClass}>
        <span className={flyoutIconClass}>
          <Icon name={section.icon} size={18} />
        </span>
        <span>{section.label}</span>
      </div>
      <ul className={listClass}>
        {section.items.map((item) => (
          <li key={item.id}>
            <ShellNavLink item={item} flyout />
          </li>
        ))}
      </ul>
    </AnchoredOverlayContent>
  );
}

/** The rail: Search, a hairline, one item per section (SHL-10), and the flyout on hover, focus and tap (SHL-11). */
export function ShellRail() {
  const ctx = useShellInternal("Rail");
  const { messages } = ctx;
  const [openId, setOpenId] = useState<ShellSectionId | null>(null);
  const intent = useFlyoutIntent(setOpenId);
  useEffect(() => {
    if (ctx.mode === "drawer" || (ctx.mode === "full" && !ctx.collapsed)) {
      setOpenId(null);
    }
  }, [ctx.mode, ctx.collapsed]);

  const searchItem = ctx.renderLink({
    href: ctx.searchHref,
    "aria-label": messages.searchLabel,
    "aria-keyshortcuts": "/",
    "aria-current": ctx.searchCurrent ? "page" : undefined,
    "data-slot": "shell-rail-item",
    "data-current": ctx.searchCurrent ? "" : undefined,
    className: railItemClass,
    onClick: ctx.onLinkActivate,
    children: <Icon name="search" size={20} />,
  });

  return (
    <nav
      aria-label={messages.primaryNavLabel}
      data-slot="shell-rail"
      data-density="comfortable"
      className={railClass}
      onKeyDown={(e) =>
        moveFocus(e, e.currentTarget, "a[href],button:not([disabled])")
      }
    >
      <Tooltip kind="name">
        <TooltipTrigger>{searchItem}</TooltipTrigger>
        <TooltipContent side="right">{messages.searchLabel}</TooltipContent>
      </Tooltip>
      <div aria-hidden="true" className={railRuleClass} />
      {ctx.sections.map((section) => (
        <RailItem
          key={section.id}
          section={section}
          open={openId === section.id}
          intent={intent}
          onOpenChange={(id) => {
            setOpenId(id);
          }}
        />
      ))}
      <IconButton
        aria-label={messages.expandMenuLabel}
        aria-expanded={false}
        className={railExpandClass}
        onClick={() => ctx.setCollapsed(false)}
      >
        <Icon name="chevron-right" size={16} />
      </IconButton>
    </nav>
  );
}
