import { useState, type ComponentProps, type ReactNode } from "react";

import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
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
  const props = {
    "data-slot": "anchor-nav-link",
    ...(current ? { "aria-current": "location" as const } : {}),
    ...(current ? { "data-selected": "" } : {}),
    ...(hot ? { "data-highlighted": "" } : {}),
    ...rest,
    className: cn(anchorLink, className),
    onPointerEnter: (e: React.PointerEvent<HTMLAnchorElement>) => {
      setHot(true);
      onPointerEnter?.(e);
    },
    onPointerLeave: (e: React.PointerEvent<HTMLAnchorElement>) => {
      setHot(false);
      onPointerLeave?.(e);
    },
  };
  if (renderLink) return renderLink({ ...props, children: label });
  return (
    <Link variant="muted" truncate {...props}>
      {label}
    </Link>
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
    <li>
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
    </li>
  );
}
