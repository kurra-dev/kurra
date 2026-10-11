import {
  Children,
  isValidElement,
  useEffect,
  useRef,
  type ComponentProps,
  type ReactNode,
} from "react";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Panel, PanelFooter, PanelTitle } from "@/components/panel";
import { warnOnce } from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  detailLayoutBodyClass,
  detailLayoutClass,
  detailLayoutHeaderClass,
  detailLayoutMainClass,
  detailLayoutPanelBodyClass,
  detailLayoutPanelClass,
  detailLayoutPanelTitleClass,
  detailLayoutPanelTitleRowClass,
  detailLayoutSidebarClass,
  detailLayoutSkeletonListClass,
} from "./detail-layout.variants";

export const PACKAGE_DETAIL_PANEL_ORDER = [
  "cached-since",
  "upstream",
  "size",
  "dependents",
  "license-summary",
  "policy-applied",
] as const;
export type PackageDetailPanelId = (typeof PACKAGE_DETAIL_PANEL_ORDER)[number];

const MAX_PANELS = 6;
const MAX_ROWS = 8;

export type DetailLayoutProps = ComponentProps<"div">;
export type DetailLayoutHeaderProps = ComponentProps<"div">;
export type DetailLayoutBodyProps = ComponentProps<"div">;
export type DetailLayoutMainProps = ComponentProps<"div">;
export type DetailLayoutSidebarProps = ComponentProps<"aside"> & AccessibleName;
export type DetailLayoutPanelProps = Omit<
  ComponentProps<"section">,
  "title" | "role" | "color"
> & {
  title: string;
  level?: 2 | 3;
  kind?: PackageDetailPanelId;
  status?: "ready" | "loading";
  skeletonRows?: number;
  footer?: ReactNode;
};

// One detail layout per page (dev warning on a second mount).
let mounted = 0;

/** The layout of one object's page: header, then a main column and a metadata sidebar. */
export function DetailLayout({ className, ref, ...rest }: DetailLayoutProps) {
  useEffect(() => {
    mounted += 1;
    if (mounted > 1) {
      warnOnce(
        "detail-layout-second",
        "A page holds one DetailLayout (DTL); a second one was mounted.",
      );
    }
    return () => {
      mounted -= 1;
    };
  }, []);
  return (
    <div
      data-slot="detail-layout"
      {...rest}
      ref={ref}
      className={cn(detailLayoutClass, className)}
    />
  );
}

/** Page header and tab bar, full width above both columns (DTL-04). */
export function DetailLayoutHeader({
  className,
  ref,
  ...rest
}: DetailLayoutHeaderProps) {
  return (
    <div
      data-slot="detail-layout-header"
      {...rest}
      ref={ref}
      className={cn(detailLayoutHeaderClass, className)}
    />
  );
}

/** The grid: about 70/30 from 960 of `vp`, one column below (DTL-01, DTL-11). */
export function DetailLayoutBody({
  className,
  ref,
  ...rest
}: DetailLayoutBodyProps) {
  return (
    <div
      data-slot="detail-layout-body"
      {...rest}
      ref={ref}
      className={cn(detailLayoutBodyClass, className)}
    />
  );
}

export function DetailLayoutMain({
  className,
  ref,
  ...rest
}: DetailLayoutMainProps) {
  return (
    <div
      data-slot="detail-layout-main"
      {...rest}
      ref={ref}
      className={cn(detailLayoutMainClass, className)}
    />
  );
}

/** Metadata column: never sticky, never scrolling on its own (DTL-05). */
export function DetailLayoutSidebar({
  className,
  ref,
  children,
  ...rest
}: DetailLayoutSidebarProps) {
  useEffect(() => {
    const panels = Children.toArray(children).filter(isValidElement);
    if (panels.length > MAX_PANELS) {
      warnOnce(
        "detail-layout-panels",
        `A detail sidebar holds at most ${MAX_PANELS} panels (DTL-07).`,
      );
    }
    const kinds = panels
      .map((p) => (p.props as { kind?: PackageDetailPanelId }).kind)
      .filter((k): k is PackageDetailPanelId => k !== undefined)
      .map((k) => PACKAGE_DETAIL_PANEL_ORDER.indexOf(k));
    if (kinds.some((k, i) => i > 0 && k < (kinds[i - 1] ?? -1))) {
      warnOnce(
        "detail-layout-order",
        "Package detail panels go in this order: cached-since, upstream, size, dependents, license-summary, policy-applied (DTL-03).",
      );
    }
  });
  return (
    <aside
      data-slot="detail-layout-sidebar"
      {...rest}
      ref={ref}
      className={cn(detailLayoutSidebarClass, className)}
    >
      {children}
    </aside>
  );
}

/** One outlined section of facts: an overline title and one description list (DTL-07). */
export function DetailLayoutPanel({
  title,
  level = 2,
  kind,
  status = "ready",
  skeletonRows = 3,
  footer,
  className,
  ref,
  children,
  ...rest
}: DetailLayoutPanelProps) {
  const body = useRef<HTMLDivElement>(null);
  const loading = status === "loading";
  useEffect(() => {
    const rows = body.current?.querySelectorAll(
      '[data-slot="description-list-item"]',
    ).length;
    if (rows !== undefined && rows > MAX_ROWS) {
      warnOnce(
        "detail-layout-rows",
        `A detail panel holds at most ${MAX_ROWS} rows; put the rest behind "Show all" or a tab (DTL-07).`,
      );
    }
  });
  return (
    <Panel
      variant="flush"
      status={status}
      data-kind={kind}
      {...rest}
      data-slot="detail-layout-panel"
      ref={ref}
      className={cn(detailLayoutPanelClass, className)}
    >
      <div className={detailLayoutPanelTitleRowClass}>
        <PanelTitle level={level} className={detailLayoutPanelTitleClass}>
          {title}
        </PanelTitle>
      </div>
      <div ref={body} className={detailLayoutPanelBodyClass}>
        {loading ? (
          <DescriptionList
            status="loading"
            className={detailLayoutSkeletonListClass}
          >
            {Array.from({ length: skeletonRows }, (_, i) => (
              <DescriptionListItem key={i} term="" />
            ))}
          </DescriptionList>
        ) : (
          children
        )}
      </div>
      {footer ? <PanelFooter>{footer}</PanelFooter> : null}
    </Panel>
  );
}
