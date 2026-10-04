import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  isValidElement,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
} from "react";

import { Breadcrumbs } from "@/components/breadcrumbs";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton } from "@/components/skeleton";
import {
  stickyRegionVariants,
  useStickyRegion,
} from "@/components/sticky-regions";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  useContainerWidth,
  useIsTruncated,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { ActionButton, PageHeaderActions } from "./page-header-actions";
import { PageHeaderContext, usePageHeader } from "./page-header.context";
import {
  usePageHeaderMessages,
  type PageHeaderMessages,
} from "./page-header.messages";
import type {
  PageHeaderAction,
  PageHeaderActionsProps,
  PageHeaderBadgesProps,
  PageHeaderBreadcrumbsProps,
  PageHeaderDescriptionProps,
  PageHeaderLeadingProps,
  PageHeaderProps,
  PageHeaderTabsProps,
  PageHeaderTitleProps,
} from "./page-header.types";
import {
  condensedClass,
  crumbsClass,
  condensedTitleClass,
  descriptionClampClass,
  descriptionClass,
  descriptionSkeletonClass,
  idClass,
  leadingClass,
  rootClass,
  rowClass,
  tabsClass,
  textClass,
  titleLineClass,
  titleLoadingClass,
  titleSkeletonClass,
  titleVariants,
} from "./page-header.variants";

const MAX_CHIPS = 3;
const NARROW = 480;

export function PageHeaderBreadcrumbs({
  items,
  className,
  ...rest
}: PageHeaderBreadcrumbsProps) {
  return (
    <Breadcrumbs
      maxItems={4}
      {...rest}
      items={items}
      data-slot="page-header-breadcrumbs"
      className={cn(crumbsClass, className)}
    />
  );
}

export function PageHeaderLeading({
  className,
  ...rest
}: PageHeaderLeadingProps) {
  return (
    <div
      data-slot="page-header-leading"
      {...rest}
      className={cn(leadingClass, className)}
    />
  );
}

export function PageHeaderTitle({
  mono = false,
  asChild = false,
  level: _level,
  className,
  ref,
  children,
  ...rest
}: PageHeaderTitleProps) {
  void _level;
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const { status, titleRef } = usePageHeader("PageHeaderTitle");
  const merged = useMergedRef<HTMLHeadingElement>(titleRef, ref);

  useEffect(() => {
    if (document.querySelectorAll("h1").length > 1) {
      warnOnce(
        "page-header-h1",
        "A page has exactly one h1, the page header title (PGH-01).",
      );
    }
    if (typeof children === "string" && !document.title.includes(children)) {
      warnOnce(
        `page-header-document-title:${children}`,
        "The document title should carry the page title; the consumer sets it (PGH-05).",
      );
    }
  });

  const props = {
    "data-slot": "page-header-title",
    "data-mono": mono ? "" : undefined,
    tabIndex: -1,
    ...rest,
    ref: merged,
    className: cn(titleVariants({ mono }), className),
  };

  if (status === "loading") {
    return (
      <h1 {...props} className={cn(props.className, titleLoadingClass)}>
        <Skeleton className={titleSkeletonClass} />
        <span className="sr-only">{children}</span>
      </h1>
    );
  }
  const Comp = asChild ? Slot : "h1";
  const title = <Comp {...props}>{children}</Comp>;
  if (asChild || typeof children !== "string") return title;
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>{title}</TooltipTrigger>
      <TooltipContent mono={mono}>{children}</TooltipContent>
    </Tooltip>
  );
}

export function PageHeaderBadges({
  verdict,
  chips = [],
  className,
  ...rest
}: PageHeaderBadgesProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const { messages } = usePageHeader("PageHeaderBadges");
  const shown = chips.slice(0, MAX_CHIPS);
  const more = chips.length - shown.length;
  return (
    <div
      data-slot="page-header-badges"
      {...rest}
      className={cn("contents", className)}
    >
      {verdict}
      {shown}
      {more > 0 ? (
        <Chip>
          <span aria-hidden="true">{`+${String(more)}`}</span>
          <span className="sr-only">{messages.overflowChipLabel(more)}</span>
        </Chip>
      ) : null}
    </div>
  );
}

export function PageHeaderDescription({
  asChild = false,
  className,
  ref,
  children,
  ...rest
}: PageHeaderDescriptionProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const { status, messages } = usePageHeader("PageHeaderDescription");
  const [expanded, setExpanded] = useState(false);
  const { ref: cutRef, truncated } = useIsTruncated<HTMLParagraphElement>();
  const { ref: vpRef, width } = useContainerWidth("vp");
  const merged = useMergedRef<HTMLParagraphElement>(cutRef, vpRef, ref);
  const narrow = width !== null && width < NARROW;
  if (status === "loading") {
    return (
      <Skeleton
        data-slot="page-header-description"
        className={descriptionSkeletonClass}
      />
    );
  }
  const Comp = asChild ? Slot : "p";
  return (
    <>
      <Comp
        data-slot="page-header-description"
        {...rest}
        ref={merged}
        onClick={(event) => {
          rest.onClick?.(event);
          if (narrow && (truncated || expanded)) setExpanded((value) => !value);
        }}
        className={cn(
          descriptionClass,
          !expanded && descriptionClampClass,
          className,
        )}
      >
        {children}
      </Comp>
      {narrow && (truncated || expanded) ? (
        <span className="sr-only focus-within:not-sr-only">
          <Button
            variant="ghost"
            data-slot="page-header-description-toggle"
            aria-expanded={expanded}
            onClick={() => {
              setExpanded((value) => !value);
            }}
          >
            {expanded ? messages.showLessLabel : messages.showMoreLabel}
          </Button>
        </span>
      ) : null}
    </>
  );
}

export function PageHeaderTabs({ className, ...rest }: PageHeaderTabsProps) {
  return (
    <div
      data-slot="page-header-tabs"
      {...rest}
      className={cn(tabsClass, className)}
    />
  );
}

type BarProps = Omit<ComponentProps<"div">, "title"> & {
  title: ReactNode;
  primary?: PageHeaderAction;
  label: string;
};

// In a page panel the bar spans the panel edge to edge (it bleeds over the panel padding, keeps the title where the
// header's is, and has no rounded corners that would let content show through). Its layer is the sticky layer; a table
// keeps its own sticky header inside its own stacking context (see the account page's `isolate`).
const stuckBarClass =
  "-mx-[var(--x-panel-pad,0px)] rounded-none pl-[calc(var(--x-panel-pad,0px)+max(var(--space-6),env(safe-area-inset-left)))] pr-[calc(var(--x-panel-pad,0px)+max(var(--space-6),env(safe-area-inset-right)))] @max-cq-sm/vp:pl-[calc(var(--x-panel-pad,0px)+max(var(--space-4),env(safe-area-inset-left)))] @max-cq-sm/vp:pr-[calc(var(--x-panel-pad,0px)+max(var(--space-4),env(safe-area-inset-right)))]";

/** The 48px condensed bar; the sticky wiring lives in `Condensed`. */
export function CondensedBar({
  title,
  primary,
  label,
  className,
  ...rest
}: BarProps) {
  return (
    <div
      {...rest}
      data-slot="page-header-condensed"
      role="region"
      aria-label={label}
      className={cn(
        stickyRegionVariants({ surface: "surface", edge: "top" }),
        condensedClass,
        className,
      )}
    >
      <div className={condensedTitleClass}>{title}</div>
      {primary ? <ActionButton action={primary} variant="primary" /> : null}
    </div>
  );
}

function Condensed({
  title,
  primary,
  label,
}: {
  title: ReactNode;
  primary?: PageHeaderAction;
  label: string;
}) {
  const region = useStickyRegion("condensed-header");
  return (
    <CondensedBar
      {...region.props}
      ref={region.ref}
      style={
        region.released ? { ...region.style, display: "none" } : region.style
      }
      title={title}
      primary={primary}
      label={label}
      className={stuckBarClass}
    />
  );
}

/** The full header is out of view above the scroller (PGH-10). */
function useScrolledAway(node: HTMLElement | null, enabled: boolean): boolean {
  const [away, setAway] = useState(false);
  useEffect(() => {
    if (!node || !enabled || typeof IntersectionObserver === "undefined") {
      setAway(false);
      return;
    }
    const io = new IntersectionObserver((entries) => {
      const entry = entries[entries.length - 1];
      if (entry) {
        setAway(!entry.isIntersecting && entry.boundingClientRect.bottom <= 0);
      }
    });
    io.observe(node);
    return () => {
      io.disconnect();
    };
  }, [node, enabled]);
  return away;
}

type Slots = {
  breadcrumbs: ReactNode[];
  leading: ReactNode[];
  title: ReactElement<PageHeaderTitleProps> | null;
  badges: ReactNode[];
  description: ReactNode[];
  actions: ReactElement<PageHeaderActionsProps> | null;
  tabs: ReactNode[];
  other: ReactNode[];
};

function slot(children: ReactNode): Slots {
  const s: Slots = {
    breadcrumbs: [],
    leading: [],
    title: null,
    badges: [],
    description: [],
    actions: null,
    tabs: [],
    other: [],
  };
  Children.forEach(children, (child) => {
    if (!isValidElement(child)) {
      if (child !== null && child !== undefined && child !== false) {
        s.other.push(child);
      }
      return;
    }
    switch (child.type) {
      case PageHeaderBreadcrumbs:
        s.breadcrumbs.push(child);
        break;
      case PageHeaderLeading:
        s.leading.push(child);
        break;
      case PageHeaderTitle:
        s.title = child as ReactElement<PageHeaderTitleProps>;
        break;
      case PageHeaderBadges:
        s.badges.push(child);
        break;
      case PageHeaderDescription:
        s.description.push(child);
        break;
      case PageHeaderActions:
        s.actions = child as ReactElement<PageHeaderActionsProps>;
        break;
      case PageHeaderTabs:
        s.tabs.push(child);
        break;
      default:
        s.other.push(child);
    }
  });
  return s;
}

export function PageHeader({
  variant = "list",
  status = "ready",
  error,
  routeKey,
  condensed = true,
  messages,
  className,
  ref,
  children,
  ...rest
}: PageHeaderProps) {
  const text: PageHeaderMessages = {
    ...usePageHeaderMessages(),
    ...messages,
  };
  const titleRef = useRef<HTMLHeadingElement | null>(null);
  const [node, setNode] = useState<HTMLElement | null>(null);
  const merged = useMergedRef<HTMLElement>(setNode, ref);
  const lastKey = useRef(routeKey);
  const s = slot(children);
  const away = useScrolledAway(node, condensed && status === "ready");

  useEffect(() => {
    if (lastKey.current === routeKey) return;
    lastKey.current = routeKey;
    titleRef.current?.focus();
  }, [routeKey]);

  const loading = status === "loading";
  const failed = status === "error" && error !== undefined;
  const primary = s.actions?.props.primary;

  return (
    <PageHeaderContext value={{ status, variant, messages: text, titleRef }}>
      {away && s.title ? (
        <Condensed
          title={s.title.props.children}
          primary={primary}
          label={text.condensedLandmarkLabel}
        />
      ) : null}
      <header
        data-slot="page-header"
        {...rest}
        ref={merged}
        data-variant={variant}
        data-loading={loading ? "" : undefined}
        aria-busy={loading ? true : undefined}
        className={cn(rootClass, className)}
      >
        {s.breadcrumbs}
        <div className={rowClass}>
          <div className={idClass}>
            {s.leading}
            <div className={textClass({ loading })}>
              <div className={titleLineClass}>
                {s.title}
                {failed ? null : s.badges}
              </div>
              {failed ? (
                <InlineAlert
                  tone="error"
                  insertion="after-action"
                  {...(error.onRetry
                    ? {
                        action: {
                          label: text.retryLabel,
                          onClick: error.onRetry,
                        },
                      }
                    : {})}
                >
                  {error.message}
                </InlineAlert>
              ) : (
                s.description
              )}
            </div>
          </div>
          {s.actions}
        </div>
        {s.other}
        {s.tabs}
      </header>
    </PageHeaderContext>
  );
}
