import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  cloneElement,
  Fragment,
  isValidElement,
  useEffect,
  useRef,
  type ReactElement,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { countBadgeVariants } from "@/components/count-badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { IconButton, iconButtonVariants } from "@/components/icon-button";
import { ButtonBase } from "@/components/button";
import { Skeleton } from "@/components/skeleton";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  suppressTooltipFocus,
} from "@/components/tooltip";
import {
  useContainerWidth,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { numberFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import {
  SectionHeaderContext,
  useSectionHeader,
} from "./section-header.context";
import {
  useSectionHeaderMessages,
  type SectionHeaderMessages,
} from "./section-header.messages";
import type {
  SectionHeaderAction,
  SectionHeaderActionsProps,
  SectionHeaderCountProps,
  SectionHeaderDescriptionProps,
  SectionHeaderHelpProps,
  SectionHeaderProps,
  SectionHeaderTitleProps,
} from "./section-header.types";
import {
  actionsClass,
  countClass,
  countSkeletonClass,
  descriptionClass,
  groupClass,
  rootVariants,
  titleTextClass,
  titleVariants,
  toggleVariants,
} from "./section-header.variants";

const NARROW = 480;
const formatCount = numberFormat();

/** Exact total after the title, never "(s)" (SCH-04). Renders inside the heading when a root holds it. */
export function SectionHeaderCount({
  value,
  className,
  ref,
  ...rest
}: SectionHeaderCountProps) {
  if (value === null) {
    return (
      <span
        data-slot="section-header-count"
        data-loading=""
        {...rest}
        ref={ref}
        className={cn("inline-flex shrink-0", className)}
      >
        <Skeleton className={countSkeletonClass} />
      </span>
    );
  }
  return (
    <span
      data-slot="section-header-count"
      {...rest}
      ref={ref}
      className={cn(countBadgeVariants(), countClass, className)}
    >
      {formatCount.format(value)}
    </span>
  );
}

export function SectionHeaderTitle({
  level = 2,
  asChild = false,
  className,
  ref,
  children,
  ...rest
}: SectionHeaderTitleProps) {
  const { variant, collapsible, open, controls, toggle, count, messages } =
    useSectionHeader();
  const own = useRef<HTMLHeadingElement | null>(null);
  const merged = useMergedRef<HTMLHeadingElement>(own, ref);

  useEffect(() => {
    const el = own.current;
    if (!import.meta.env.DEV || !el) return;
    const tag = el.tagName;
    if (tag !== "H3") return;
    const headings = Array.from(document.querySelectorAll("h2, h3"));
    const before = headings.filter(
      (h) =>
        h !== el &&
        h.tagName === "H2" &&
        el.compareDocumentPosition(h) & Node.DOCUMENT_POSITION_PRECEDING,
    );
    if (before.length === 0) {
      warnOnce(
        "section-header-skipped-level",
        "An h3 section header has no preceding h2: no skipped heading levels (SCH-01).",
      );
    }
  });

  const child = asChild ? Children.only(children) : null;
  const label: ReactNode = asChild
    ? isValidElement<{ children?: ReactNode }>(child)
      ? child.props.children
      : null
    : children;

  const text =
    typeof label === "string" ? (
      <Tooltip kind="truncated" route="detail">
        <TooltipTrigger>
          <span className={titleTextClass}>{label}</span>
        </TooltipTrigger>
        <TooltipContent>{label}</TooltipContent>
      </Tooltip>
    ) : (
      <span className={titleTextClass}>{label}</span>
    );
  const total = count ? (
    <>
      {count.props.value === null ? null : <span className="sr-only">, </span>}
      {count}
    </>
  ) : null;

  const inner = collapsible ? (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={controls}
      data-slot="section-header-toggle"
      onClick={toggle}
      className={toggleVariants({ variant })}
    >
      <Icon name={open ? "chevron-down" : "chevron-right"} size={16} />
      {text}
      {total}
      {typeof label === "string" && label === "" ? (
        <span className="sr-only">
          {open ? messages.collapseLabel : messages.expandLabel}
        </span>
      ) : null}
    </button>
  ) : (
    <>
      {text}
      {total}
    </>
  );

  const props = {
    "data-slot": "section-header-title",
    ...rest,
    ref: merged,
    className: cn(titleVariants({ variant }), className),
  };
  if (asChild && isValidElement<{ children?: ReactNode }>(child)) {
    return <Slot {...props}>{cloneElement(child, undefined, inner)}</Slot>;
  }
  const Comp = level === 3 ? "h3" : "h2";
  return <Comp {...props}>{inner}</Comp>;
}

export function SectionHeaderHelp({
  tooltip,
  className,
  ref,
  ...rest
}: SectionHeaderHelpProps) {
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>
        <ButtonBase
          type="button"
          data-slot="section-header-help"
          {...(rest as object)}
          ref={ref}
          className={cn(iconButtonVariants({ variant: "ghost" }), className)}
        >
          <Icon name="info" size={16} />
        </ButtonBase>
      </TooltipTrigger>
      <TooltipContent>{tooltip}</TooltipContent>
    </Tooltip>
  );
}

const reasonText = (action: SectionHeaderAction): string | undefined =>
  typeof action.unavailable?.reason === "string"
    ? action.unavailable.reason
    : undefined;

/** Ghost buttons only (SCH-03); there is no variant prop. */
function ActionButton({ action }: { action: SectionHeaderAction }) {
  const { unavailable, leading, loading, label } = action;
  if (action.href !== undefined && !unavailable) {
    return (
      <Button asChild variant="ghost" data-action={action.id}>
        <a href={action.href}>
          {leading}
          {label}
        </a>
      </Button>
    );
  }
  return (
    <Button
      variant="ghost"
      leading={leading}
      loading={loading}
      unavailable={unavailable}
      data-action={action.id}
      onClick={action.onSelect}
    >
      {label}
    </Button>
  );
}

function MenuItem({ item }: { item: SectionHeaderAction }) {
  const reason = reasonText(item);
  const common = {
    icon: item.leading,
    textValue: item.label,
    "data-action": item.id,
  };
  if (item.href !== undefined && !item.unavailable) {
    return (
      <DropdownMenuItem asChild {...common}>
        <a href={item.href}>{item.label}</a>
      </DropdownMenuItem>
    );
  }
  return (
    <DropdownMenuItem
      {...common}
      unavailable={
        item.unavailable && reason !== undefined ? { reason } : undefined
      }
      onSelect={() => {
        void item.onSelect?.();
      }}
    >
      {item.label}
    </DropdownMenuItem>
  );
}

/** At most 2 visible actions plus an overflow menu (SCH-02); under 480 the second folds into it. */
export function SectionHeaderActions({
  actions = [],
  overflow = [],
  className,
  ref,
  ...rest
}: SectionHeaderActionsProps) {
  const { messages } = useSectionHeader();
  const { ref: vpRef, width } = useContainerWidth("vp");
  const merged = useMergedRef<HTMLDivElement>(vpRef, ref);
  const narrow = width !== null && width < NARROW;
  const shown = narrow ? actions.slice(0, 1) : actions;
  const menu: readonly SectionHeaderAction[] = narrow
    ? [...actions.slice(1), ...overflow]
    : overflow;
  return (
    <div
      data-slot="section-header-actions"
      {...rest}
      ref={merged}
      className={cn(actionsClass, className)}
    >
      {shown.map((action) => (
        <ActionButton key={action.id} action={action} />
      ))}
      {menu.length > 0 ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <IconButton
              variant="ghost"
              data-slot="section-header-more"
              aria-label={messages.moreActionsLabel}
            >
              <Icon name="more" size={16} />
            </IconButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="end"
            onCloseAutoFocus={() => {
              suppressTooltipFocus();
            }}
          >
            {menu.map((item) => (
              <Fragment key={item.id}>
                <MenuItem item={item} />
              </Fragment>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  );
}

/** Wraps and is never truncated (SCH-05, G-69). */
export function SectionHeaderDescription({
  asChild = false,
  className,
  ...rest
}: SectionHeaderDescriptionProps) {
  const Comp = asChild ? Slot : "p";
  return (
    <Comp
      data-slot="section-header-description"
      {...rest}
      className={cn(descriptionClass, className)}
    />
  );
}

type Slots = {
  title: ReactNode[];
  count: ReactElement<SectionHeaderCountProps> | null;
  help: ReactNode[];
  actions: ReactNode[];
  description: ReactNode[];
  other: ReactNode[];
};

function slot(children: ReactNode): Slots {
  const s: Slots = {
    title: [],
    count: null,
    help: [],
    actions: [],
    description: [],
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
      case SectionHeaderTitle:
        s.title.push(child);
        break;
      case SectionHeaderCount:
        s.count = child as ReactElement<SectionHeaderCountProps>;
        break;
      case SectionHeaderHelp:
        s.help.push(child);
        break;
      case SectionHeaderActions:
        s.actions.push(child);
        break;
      case SectionHeaderDescription:
        s.description.push(child);
        break;
      default:
        s.other.push(child);
    }
  });
  return s;
}

export function SectionHeader({
  variant = "plain",
  collapsible = false,
  open: openProp,
  defaultOpen,
  onOpenChange,
  controls,
  messages,
  className,
  ref,
  children,
  ...rest
}: SectionHeaderProps) {
  const text: SectionHeaderMessages = {
    ...useSectionHeaderMessages(),
    ...messages,
  };
  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const [open, setOpen] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: true,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "SectionHeader open",
  });
  const s = slot(children);

  useEffect(() => {
    const el = own.current;
    if (!import.meta.env.DEV || !el || !collapsible) return;
    if (controls && !document.getElementById(controls)) {
      warnOnce(
        `section-header-region:${controls}`,
        `SectionHeader controls="${controls}" but no element has that id; keep the region mounted with hidden (SCH-07).`,
      );
    }
    for (let n = el.parentElement; n; n = n.parentElement) {
      if (
        n.id &&
        document.querySelector(
          `[data-slot="section-header"] [aria-controls="${CSS.escape(n.id)}"]`,
        )
      ) {
        warnOnce(
          "section-header-nested",
          "Collapsible section headers nest at most 1 level deep (SCH-08).",
        );
        return;
      }
    }
  });

  const surface = variant === "strip" ? "subtle" : undefined;
  return (
    <SectionHeaderContext
      value={{
        variant,
        collapsible,
        open,
        controls,
        toggle: () => {
          setOpen((value) => !value);
        },
        count: s.count,
        messages: text,
      }}
    >
      <div
        data-slot="section-header"
        {...rest}
        ref={merged}
        data-variant={variant}
        data-surface={surface}
        data-state={collapsible ? (open ? "expanded" : "collapsed") : undefined}
        className={cn(rootVariants({ variant }), className)}
      >
        <div className={groupClass}>
          {s.title}
          {s.help}
        </div>
        {s.actions}
        {s.other}
        {s.description}
      </div>
    </SectionHeaderContext>
  );
}
