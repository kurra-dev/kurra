import * as Collapsible from "@radix-ui/react-collapsible";
import type { ReactNode } from "react";

import { CountBadge } from "@/components/count-badge";
import { Icon } from "@/components/icon";
import { Kbd } from "@/components/kbd";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import { useShellInternal } from "./shell.context";
import { COUNT_MAX, type VisibleSection } from "./shell.model";
import type { ShellNavItemData } from "./shell.types";
import {
  attentionCountClass,
  chevronClass,
  countClass,
  flyoutLinkClass,
  footerClass,
  footerControlClass,
  headingClass,
  headingCountClass,
  headingIconClass,
  listClass,
  navListClass,
  ruleClass,
  searchLinkClass,
  sectionClass,
  subLinkClass,
  unavailableLinkClass,
  collapseControlClass,
} from "./shell.variants";

/** A count that carries information: unknown or zero renders nothing (SHL-20); above 999 reads 999+ (exact in a tooltip). */
function MenuCount({
  count,
  attention,
  heading,
}: {
  count: number | null | undefined;
  attention: boolean;
  heading?: boolean;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { messages } = useShellInternal("MenuCount");
  if (count === null || count === undefined) return null;
  if (count === 0 && !attention) return null;
  const className = attention
    ? heading
      ? headingCountClass
      : attentionCountClass
    : countClass;
  if (count > COUNT_MAX) {
    return (
      <span
        data-slot="count-badge"
        data-variant={attention ? "attention" : "neutral"}
        className={cn(
          "inline-flex shrink-0 items-center whitespace-nowrap",
          className,
        )}
      >
        {attention ? <Icon name="attention" size={12} /> : null}
        <span aria-hidden="true">{messages.countOverflow(count)}</span>
        <span className="sr-only">{messages.countExact(count)}</span>
      </span>
    );
  }
  return attention ? (
    <CountBadge
      variant="attention"
      count={count}
      className={className}
      messages={{ needsReviewLabel: messages.attentionLabel }}
    />
  ) : (
    <CountBadge count={count} hideZero className={className} />
  );
}

export function ShellNavLink({
  item,
  flyout = false,
}: {
  item: ShellNavItemData;
  flyout?: boolean;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("NavLink");
  if (item.unavailable !== undefined) {
    // No page behind it yet: focusable and described, but not a link and never current.
    return (
      <Tooltip kind="explanation">
        <TooltipTrigger asChild>
          <span
            role="link"
            tabIndex={0}
            aria-disabled="true"
            data-slot="shell-nav-link"
            data-unavailable=""
            className={cn(unavailableLinkClass, flyout && flyoutLinkClass)}
          >
            {item.label}
          </span>
        </TooltipTrigger>
        <TooltipContent side="right">{item.unavailable}</TooltipContent>
      </Tooltip>
    );
  }
  const isCurrent = ctx.current?.itemId === item.id;
  const attention = item.attention ?? null;
  const overflow =
    (attention ? attention.count : (item.count ?? 0)) > COUNT_MAX;
  const link = ctx.renderLink({
    href: item.href,
    "data-slot": "shell-nav-link",
    "data-selected": isCurrent ? "" : undefined,
    "aria-current": isCurrent ? "page" : undefined,
    "aria-label": attention
      ? ctx.messages.attentionName(item.label, attention.count)
      : undefined,
    className: cn(subLinkClass, flyout && flyoutLinkClass),
    onClick: ctx.onLinkActivate,
    children: (
      <>
        <span>{item.label}</span>
        {/* Separates the label from the count in the visible text (WCAG 2.5.3). */}
        {attention || item.count ? " " : null}
        <MenuCount
          count={attention ? attention.count : item.count}
          attention={!!attention}
        />
      </>
    ),
  });
  if (!overflow) return link;
  const exact = ctx.messages.countExact(
    attention ? attention.count : (item.count ?? 0),
  );
  return (
    <Tooltip kind="explanation" describedBy="never">
      <TooltipTrigger>{link}</TooltipTrigger>
      <TooltipContent>{exact}</TooltipContent>
    </Tooltip>
  );
}

export function ShellSearchLink() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("SearchLink");
  return ctx.renderLink({
    href: ctx.searchHref,
    "data-slot": "shell-search-link",
    "data-current": ctx.searchCurrent ? "" : undefined,
    "aria-current": ctx.searchCurrent ? "page" : undefined,
    className: searchLinkClass,
    onClick: ctx.onLinkActivate,
    children: (
      <>
        <Icon name="search" size={16} />
        <span>{ctx.messages.searchLabel}</span>
      </>
    ),
  });
}

/** The heading button of a section: icon, label, the amber count when collapsed, and the chevron. */
export function ShellSectionHeading({
  section,
  open,
}: {
  section: VisibleSection;
  open: boolean;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("SectionHeading");
  const isCurrent = ctx.current?.sectionId === section.id;
  const attention = section.items.find((i) => i.attention)?.attention ?? null;
  const showCount = !open && !!attention;
  return (
    <Collapsible.Trigger
      data-slot="shell-section-trigger"
      className={headingClass}
    >
      <span
        className={headingIconClass}
        data-current={isCurrent ? "" : undefined}
      >
        <Icon name={section.icon} size={18} />
      </span>
      <span>{section.label}</span>
      {showCount && attention ? (
        <MenuCount count={attention.count} attention heading />
      ) : null}
      <span
        aria-hidden="true"
        className={cn(chevronClass, showCount ? "ms-2" : "ms-auto")}
      >
        <Icon name="chevron-down" size={12} />
      </span>
    </Collapsible.Trigger>
  );
}

export function ShellSection({ section }: { section: VisibleSection }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("Section");
  const open = ctx.expanded.includes(section.id);
  return (
    <Collapsible.Root
      open={open}
      onOpenChange={(next) => ctx.setSectionOpen(section.id, next)}
      data-slot="shell-section"
      className={sectionClass}
    >
      <ShellSectionHeading section={section} open={open} />
      <Collapsible.Content asChild>
        <ul className={listClass}>
          {section.items.map((item) => (
            <li key={item.id}>
              <ShellNavLink item={item} />
            </li>
          ))}
        </ul>
      </Collapsible.Content>
    </Collapsible.Root>
  );
}

/** Search entry, hairline and the four sections: the body of the menu and of the drawer (SHL-03). */
export function ShellNavBody({ children }: { children?: ReactNode }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("NavBody");
  return (
    <>
      <ShellSearchLink />
      <div aria-hidden="true" className={ruleClass} />
      <div className={navListClass}>
        {ctx.sections.map((section) => (
          <ShellSection key={section.id} section={section} />
        ))}
      </div>
      {children}
    </>
  );
}

/** Docs link and, from 1280 up, the collapse control (`[` does the same). */
export function ShellFooter({ collapsible }: { collapsible: boolean }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("Footer");
  const { messages } = ctx;
  return (
    <div data-slot="shell-menu-footer" className={footerClass}>
      {ctx.renderLink({
        href: ctx.docsHref,
        className: footerControlClass,
        onClick: ctx.onLinkActivate,
        children: messages.docsLabel,
      })}
      {collapsible ? (
        <button
          type="button"
          aria-label={messages.collapseMenuLabel}
          aria-expanded={!ctx.collapsed}
          aria-keyshortcuts="["
          className={cn(footerControlClass, collapseControlClass)}
          onClick={() => ctx.setCollapsed(true)}
        >
          <span>{messages.collapseHint}</span>
          <Kbd shortcut="toggle-menu" />
        </button>
      ) : null}
    </div>
  );
}
