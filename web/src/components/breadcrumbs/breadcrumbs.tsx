import {
  useEffect,
  useRef,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Link, linkVariants } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { ELLIPSIS, useContainerWidth, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useBreadcrumbsMessages,
  type BreadcrumbsMessages,
} from "./breadcrumbs.messages";
import { collapseBreadcrumbs, splitMiddle } from "./breadcrumbs.model";
import {
  collapseClass,
  currentClass,
  itemClass,
  linkClass,
  listClass,
  menuClass,
  menuLinkClass,
  midClass,
  midHeadClass,
  midTailClass,
  monoClass,
  parentClass,
  parentTextClass,
  rootClass,
  skeletonClass,
} from "./breadcrumbs.variants";

/** `identifier`: package names and token prefixes (mono). `version`: versions and digests (mono, middle-truncated). */
export type BreadcrumbFormat = "text" | "identifier" | "version";

export type BreadcrumbItemData = {
  id: string;
  label: ReactNode;
  href?: string;
  format?: BreadcrumbFormat;
  /** Last item only: skeleton while its name loads. */
  status?: "ready" | "loading";
};

export type BreadcrumbsLinkRenderProps = Omit<ComponentProps<"a">, "href"> & {
  href: string;
};
export type BreadcrumbsRenderLink = (
  props: BreadcrumbsLinkRenderProps,
) => ReactElement;

export type BreadcrumbsProps = Omit<ComponentProps<"nav">, "children"> & {
  items: readonly BreadcrumbItemData[];
  maxItems?: number;
  renderLink?: BreadcrumbsRenderLink;
  messages?: Partial<BreadcrumbsMessages>;
};

const NARROW = 480;
const SLOT = { "data-slot": "breadcrumbs-link" };

function Label({
  item,
  full,
}: {
  item: BreadcrumbItemData;
  full: string | null;
}) {
  if (item.format === "version" && full !== null) {
    const { head, tail } = splitMiddle(full);
    return (
      <span data-slot="breadcrumbs-middle" className={cn(midClass, monoClass)}>
        <Tooltip kind="truncated" route="detail">
          <TooltipTrigger>
            <span className={midHeadClass}>{head}</span>
          </TooltipTrigger>
          <TooltipContent mono>{full}</TooltipContent>
        </Tooltip>
        {tail ? <span className={midTailClass}>{tail}</span> : null}
      </span>
    );
  }
  return item.label;
}

function withTip(
  full: string | null,
  format: BreadcrumbFormat | undefined,
  element: ReactElement,
): ReactElement {
  if (full === null || format === "version") return element;
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>{element}</TooltipTrigger>
      <TooltipContent mono={format === "identifier"}>{full}</TooltipContent>
    </Tooltip>
  );
}

function Crumb({
  item,
  last,
  renderLink,
  tabIndex,
}: {
  item: BreadcrumbItemData;
  last: boolean;
  renderLink: BreadcrumbsRenderLink | undefined;
  tabIndex: number | undefined;
}) {
  const format = item.format ?? "text";
  const full = typeof item.label === "string" ? item.label : null;
  const mono = format !== "text";
  const label = <Label item={item} full={full} />;
  if (last) {
    const loading = item.status === "loading";
    const current = (
      <span
        data-slot="breadcrumbs-current"
        aria-current="page"
        data-selected=""
        className={cn(
          currentClass,
          mono && !loading && monoClass,
          // Centre the bar on the row (no 20px line box around it); the specimen's line box collapses the same way.
          loading && "flex items-center",
        )}
      >
        {loading ? <Skeleton className={skeletonClass} /> : label}
      </span>
    );
    return loading ? current : withTip(full, format, current);
  }
  if (item.href === undefined)
    return <span className={currentClass}>{label}</span>;
  const className = cn(linkClass, mono && monoClass);
  const anchor = renderLink ? (
    renderLink({
      href: item.href,
      ...SLOT,
      className: cn(linkVariants({ variant: "muted" }), className),
      tabIndex,
      children: label,
    })
  ) : (
    <Link
      variant="muted"
      href={item.href}
      data-slot="breadcrumbs-link"
      className={className}
      tabIndex={tabIndex}
    >
      {label}
    </Link>
  );
  return withTip(full, format, anchor);
}

function plainText(label: ReactNode): string | undefined {
  return typeof label === "string" ? label : undefined;
}

function CollapseMenu({
  hidden,
  renderLink,
  name,
}: {
  hidden: readonly BreadcrumbItemData[];
  renderLink: BreadcrumbsRenderLink | undefined;
  name: string;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-slot="breadcrumbs-collapse"
          aria-label={name}
          className={collapseClass}
        >
          {ELLIPSIS}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className={menuClass}>
        {hidden.map((item) => {
          const mono = item.format && item.format !== "text";
          const className = cn(mono && monoClass);
          return (
            <DropdownMenuItem
              key={item.id}
              asChild
              textValue={plainText(item.label)}
              className={menuLinkClass}
            >
              {renderLink && item.href !== undefined ? (
                renderLink({
                  href: item.href,
                  className,
                  children: item.label,
                })
              ) : (
                <a href={item.href} className={className}>
                  {item.label}
                </a>
              )}
            </DropdownMenuItem>
          );
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function Breadcrumbs({
  items,
  maxItems = 4,
  renderLink,
  messages,
  className,
  ref,
  "aria-label": ariaLabel,
  ...rest
}: BreadcrumbsProps) {
  const text = { ...useBreadcrumbsMessages(), ...messages };
  const own = useRef<HTMLElement | null>(null);
  const { ref: vpRef, width } = useContainerWidth("vp");
  const merged = useMergedRef<HTMLElement>(own, vpRef, ref);
  const narrow = width !== null && width < NARROW;
  const shown = items.length >= 2;

  useEffect(() => {
    if (!shown) {
      warnOnce(
        "breadcrumbs-depth",
        "Breadcrumbs need at least 2 items; a page one level deep has no trail (BRC-03).",
      );
      return;
    }
    if (items.slice(0, -1).some((item) => item.href === undefined)) {
      warnOnce(
        "breadcrumbs-href",
        "Every breadcrumb except the last needs an href (BRC-01).",
      );
    }
    if (own.current?.closest('[role="dialog"]')) {
      warnOnce(
        "breadcrumbs-dialog",
        "Breadcrumbs do not belong in a dialog or drawer; the title carries context (BRC-03).",
      );
    }
  });

  if (!shown) return null;

  const { head, hidden, tail } = collapseBreadcrumbs(items, maxItems);
  const sequence = hidden.length > 0 ? [...head, ...tail] : items;
  const last = items[items.length - 1] as BreadcrumbItemData;
  const parent = items[items.length - 2] as BreadcrumbItemData;
  const loading = last.status === "loading";
  const listTab = narrow ? -1 : undefined;

  const crumb = (item: BreadcrumbItemData) => (
    <li
      key={item.id}
      data-slot="breadcrumbs-item"
      data-selected={item === last ? "" : undefined}
      className={itemClass}
    >
      <Crumb
        item={item}
        last={item === last}
        renderLink={renderLink}
        tabIndex={listTab}
      />
    </li>
  );

  const parentLabel = typeof parent.label === "string" ? parent.label : null;
  const parentProps = {
    "data-slot": "breadcrumbs-parent",
    className: cn(linkVariants({ variant: "muted" }), parentClass),
    tabIndex: narrow ? undefined : -1,
    "aria-hidden": narrow ? undefined : true,
    children: (
      <>
        <Icon name="chevron-left" size={12} />
        <span className={parentTextClass}>{parent.label}</span>
      </>
    ),
  } as const;

  return (
    <nav
      data-slot="breadcrumbs"
      {...rest}
      ref={merged}
      aria-label={ariaLabel ?? text.navLabel}
      aria-busy={loading ? true : undefined}
      data-loading={loading ? "" : undefined}
      className={cn(rootClass, className)}
    >
      <ol data-slot="breadcrumbs-list" className={listClass}>
        {hidden.length > 0 ? (
          <>
            {crumb(head[0] as BreadcrumbItemData)}
            <li data-slot="breadcrumbs-item" className={itemClass}>
              <CollapseMenu
                hidden={hidden}
                renderLink={renderLink}
                name={text.showMoreLabel(hidden.length)}
              />
            </li>
            {tail.map(crumb)}
          </>
        ) : (
          sequence.map(crumb)
        )}
      </ol>
      {parent.href !== undefined
        ? withParentTip(
            parentLabel,
            renderLink ? (
              renderLink({ ...parentProps, href: parent.href })
            ) : (
              <a {...parentProps} href={parent.href} />
            ),
          )
        : null}
    </nav>
  );
}

function withParentTip(
  full: string | null,
  element: ReactElement,
): ReactElement {
  if (full === null) return element;
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>{element}</TooltipTrigger>
      <TooltipContent>{full}</TooltipContent>
    </Tooltip>
  );
}
