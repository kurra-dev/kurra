import {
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
import { useFlyoutIntent } from "./shell.intent";
import { moveFocus } from "./shell.roving";
import type { VisibleSection } from "./shell.model";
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

export function RailItem({
  section,
  open,
  onOpenChange,
  intent,
  wide = false,
}: {
  section: VisibleSection;
  wide?: boolean;
  open: boolean;
  onOpenChange: (id: ShellSectionId | null, keyboard?: boolean) => void;
  intent: ReturnType<typeof useFlyoutIntent>;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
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
      <AnchoredOverlayAnchor
        className={wide ? "flex w-rail shrink-0 justify-center" : "contents"}
      >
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
                    messages={{ needsReviewLabel: ctx.messages.attentionLabel }}
                    count={attention.count}
                    className={railDotClass}
                  />
                ) : null}
              </button>
            </AnchoredOverlayTrigger>
          </TooltipTrigger>
          <TooltipContent side="right">{name}</TooltipContent>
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

/** The Search entry of the rail: a link (SHL-03), 40 by 36 with the section name as its name. */
export function RailSearchItem() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("RailSearch");
  const { messages } = ctx;
  const item = ctx.renderLink({
    href: ctx.searchHref,
    "aria-label": messages.searchLabel,
    "aria-current": ctx.searchCurrent ? "page" : undefined,
    "data-slot": "shell-rail-item",
    "data-current": ctx.searchCurrent ? "" : undefined,
    className: railItemClass,
    onClick: ctx.onLinkActivate,
    children: <Icon name="search" size={20} />,
  });
  return (
    <Tooltip kind="name">
      <TooltipTrigger>{item}</TooltipTrigger>
      <TooltipContent side="right">{messages.searchLabel}</TooltipContent>
    </Tooltip>
  );
}

/** The rail: Search, a hairline, one item per section (SHL-10), and the flyout on hover, focus and tap (SHL-11). */
export function ShellRail() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("Rail");
  const { messages } = ctx;
  const [openId, setOpenId] = useState<ShellSectionId | null>(null);
  const intent = useFlyoutIntent(setOpenId);
  useEffect(() => {
    if (ctx.mode === "drawer" || (ctx.mode === "full" && !ctx.collapsed)) {
      setOpenId(null);
    }
  }, [ctx.mode, ctx.collapsed]);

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
      <RailSearchItem />
      <div aria-hidden="true" className={railRuleClass} />
      {ctx.sections.map((section) => (
        <RailItem
          key={section.id}
          section={section}
          wide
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
