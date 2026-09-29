import { useState, type ComponentProps, type ReactNode } from "react";

import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import {
  anchorLabel,
  anchorLink,
  anchorList,
  anchorScroll,
  anchorScrollPlain,
} from "./anchor-nav.variants";

export type AnchorNavLinkRenderProps = Omit<ComponentProps<"a">, "href"> & {
  href: string;
};
export type AnchorNavRenderLink = (
  props: AnchorNavLinkRenderProps,
) => ReactNode;

type AnchorNavLinkProps = Omit<ComponentProps<"a">, "href" | "children"> & {
  href: string;
  label: string;
  current?: boolean;
  renderLink?: AnchorNavRenderLink | undefined;
};

/** One in-page link; `data-selected` and `aria-current` follow the section in view. */
export function AnchorNavLink({
  label,
  current = false,
  renderLink,
  className,
  onPointerEnter,
  onPointerLeave,
  ...rest
}: AnchorNavLinkProps) {
  const [hot, setHot] = useState(false);
  const own = {
    "data-slot": "anchor-nav-link",
    ...(current ? { "aria-current": "location" as const } : {}),
    ...(current ? { "data-selected": "" } : {}),
    ...(hot ? { "data-highlighted": "" } : {}),
    ...rest,
    onPointerEnter: (e: React.PointerEvent<HTMLAnchorElement>) => {
      setHot(true);
      onPointerEnter?.(e);
    },
    onPointerLeave: (e: React.PointerEvent<HTMLAnchorElement>) => {
      setHot(false);
      onPointerLeave?.(e);
    },
  };
  const classes = cn(anchorLink, className);
  if (renderLink)
    return renderLink({ ...own, className: classes, children: label });
  // Link fixes its own data-slot, so it renders the child anchor (the child's props win).
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>
        <Link variant="muted" asChild className={classes}>
          <a {...own}>{label}</a>
        </Link>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

type AnchorNavListProps = Omit<ComponentProps<"ul">, "className"> & {
  /** The disclosure form has no track and its own inset. */
  plain?: boolean;
};

/** The track and the scroll box that keeps rings unclipped (G-95). */
export function AnchorNavList({
  plain = false,
  children,
  ...rest
}: AnchorNavListProps) {
  return (
    <div
      data-slot="anchor-nav-scroll"
      className={plain ? anchorScrollPlain : anchorScroll}
    >
      <ul
        data-slot="anchor-nav-list"
        {...rest}
        className={cn(anchorList, plain && "border-l-0")}
      >
        {children}
      </ul>
    </div>
  );
}

/** The item caps the link at 20ch of regular weight, so a 600 current link keeps the same box (G-83). */
export function AnchorNavItem({ children }: { children: ReactNode }) {
  return <li className="max-w-[20ch] text-crumb">{children}</li>;
}

export function AnchorNavLabel({ children }: { children: ReactNode }) {
  return (
    <p data-slot="anchor-nav-label" className={cn("m-0", anchorLabel)}>
      {children}
    </p>
  );
}

const SKELETON_WIDTHS = [60, 70, 50, 65, 55, 75, 45, 60];

export function AnchorNavSkeletonLink({ index }: { index: number }) {
  return (
    <AnchorNavItem>
      <div
        data-slot="anchor-nav-skeleton"
        className="[margin-block-end:2px] flex h-menu-link items-center border-l-2 border-l-transparent px-3 ms-[-1px] pointer-coarse:[margin-block-end:8px]"
      >
        <Skeleton
          style={{
            width: `${SKELETON_WIDTHS[index % SKELETON_WIDTHS.length]}%`,
          }}
        />
      </div>
    </AnchorNavItem>
  );
}
