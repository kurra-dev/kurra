import type { ReactNode } from "react";

import { CopyControl } from "@/components/copy-control";
import { DescriptionListItem } from "@/components/description-list";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import {
  Panel,
  PanelActions,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { EMPTY_VALUE, truncateMiddle } from "@/hooks";
import { useFormat } from "@/lib/i18n";

import { timeAgo } from "../package-browser/time-ago";
import { usePackageDetailMessages } from "./package-detail.messages";

const DATE_TIME: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "short",
};

/**
 * A dated fact: a coarse relative time on its own ("1 hour ago"), so it reads after any label or inside a
 * sentence; the exact UTC instant is the tooltip. With `maxRelativeDays`, an older instant reads as a calendar date.
 */
export function Time({
  iso,
  maxRelativeDays,
}: {
  iso?: string;
  maxRelativeDays?: number;
}) {
  const format = useFormat();
  const t = usePackageDetailMessages();
  if (!iso) return <span>{EMPTY_VALUE}</span>;
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return <span>{EMPTY_VALUE}</span>;
  const ago = timeAgo(iso);
  return (
    <time
      dateTime={iso}
      title={t.timeExact(
        format.dateTime(date, { ...DATE_TIME, timeZone: "UTC" }),
      )}
    >
      {ago.unit === "now"
        ? t.timeJustNow
        : ago.unit === "day" &&
            maxRelativeDays !== undefined &&
            ago.value > maxRelativeDays
          ? format.dateTime(date, { dateStyle: "medium", timeZone: "UTC" })
          : format.relativeTime(-ago.value, ago.unit)}
    </time>
  );
}

/** A calendar date in UTC (key created and expiry: relative time would misread a future date). */
export function DateOnly({ iso }: { iso: string }) {
  const format = useFormat();
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return <span>{EMPTY_VALUE}</span>;
  return (
    <time dateTime={iso}>
      {format.dateTime(d, { dateStyle: "medium", timeZone: "UTC" })}
    </time>
  );
}

// The panel already frames the list, so it drops its own box. Side by side with the main column the sidebar is only
// about 30% of the pane: label over value there, so the value gets the whole width instead of what is left of a
// 128 to 192px term column.
const factsClass =
  "[&_[data-slot=description-list]]:rounded-none [&_[data-slot=description-list]]:border-0 [&_[data-slot=description-list]]:bg-transparent [&_[data-slot=description-list]]:p-0 @cq-lg/vp:[&_[data-slot=description-list-item]]:grid-cols-1 @cq-lg/vp:[&_[data-slot=description-list-item]]:gap-y-[calc(var(--space-1)/2)] @cq-lg/vp:[&_[data-slot=description-list-item]]:py-[calc(var(--space-1)*1.5)]";

/**
 * A titled section of the detail: a Panel with an h3 (the pane's own header is the h2, so sections sit one level
 * down). `status` covers loading and error with retry; `locked` shows the Enterprise notice.
 */
export function Section({
  title,
  description,
  count,
  actions,
  id,
  status = "ready",
  error,
  locked,
  flush,
  facts,
  children,
}: {
  title: string;
  description?: ReactNode;
  count?: number;
  actions?: ReactNode;
  id?: string;
  status?: "ready" | "loading";
  error?: { message: ReactNode; onRetry?: () => void };
  locked?: { feature: ReactNode; action: ReactNode };
  flush?: boolean;
  /** Facts as a description list: the panel already frames it, so the list drops its own box. */
  facts?: boolean;
  children?: ReactNode;
}) {
  const state = error
    ? ({ status: "error", error } as const)
    : ({ status } as const);
  const variant = locked
    ? ({ variant: "locked", locked } as const)
    : ({ variant: flush ? "flush" : "padded" } as const);
  return (
    <Panel id={id} {...state} {...variant}>
      <PanelHeader>
        <PanelTitle level={3} count={count}>
          {title}
        </PanelTitle>
        {actions ? <PanelActions>{actions}</PanelActions> : null}
      </PanelHeader>
      <PanelBody>
        {description ? (
          <PanelDescription className="mb-3">{description}</PanelDescription>
        ) : null}
        {facts ? <div className={factsClass}>{children}</div> : children}
      </PanelBody>
    </Panel>
  );
}

/** What kurra doesn't know, stated as such (never a fabricated clean result). Plain text, so a page of them does not
 * trip the three-alerts-per-view rule. */
export function Unavailable({ children }: { children: ReactNode }) {
  return (
    <p data-slot="unavailable" className="m-0 text-body text-fg-muted">
      {children}
    </p>
  );
}

/**
 * A value that is cut in the middle only when the row has no room left: the head takes all the space there is and
 * ends in an ellipsis, the tail (the end of a hash, a file name) always stays. The whole value stays in the DOM (text
 * selection, screen readers) and in a tooltip when cut.
 */
export function FitText({
  value,
  tail = 8,
  route,
}: {
  value: string;
  tail?: number;
  route: "copy" | "detail";
}) {
  const at = Math.max(0, value.length - tail);
  const head = value.slice(0, at);
  const end = value.slice(at);
  if (!head) return <span>{value}</span>;
  return (
    <span
      data-slot="fit-text"
      className="flex min-w-0 max-w-full items-baseline"
    >
      <Tooltip kind="truncated" route={route}>
        <TooltipTrigger asChild>
          <span
            tabIndex={0}
            className="focus-ring min-w-0 truncate rounded-control"
          >
            {head}
          </span>
        </TooltipTrigger>
        <TooltipContent>{value}</TooltipContent>
      </Tooltip>
      <span className="shrink-0">{end}</span>
    </span>
  );
}

/** A mono fact that uses the row's full width, middle-cut only when it must be, with an optional copy control. */
export function FactItem({
  term,
  value,
  noun,
  tail,
  copyValue,
}: {
  term: string;
  value?: string;
  /** Lowercase name of the value, for the copy button's name. No copy button without it. */
  noun?: string;
  tail?: number;
  /** What Copy puts on the clipboard when it is not the displayed text. */
  copyValue?: string;
}) {
  const t = usePackageDetailMessages();
  if (!value) return <DescriptionListItem term={term} />;
  const copy = noun
    ? { value: copyValue ?? value, label: t.copyLabel(noun) }
    : undefined;
  return (
    <DescriptionListItem
      term={term}
      mono
      copy={copy}
      className="[&>dd]:flex-nowrap [&>dd>[data-slot=copy-control]]:shrink-0"
    >
      <FitText value={value} tail={tail} route={copy ? "copy" : "detail"} />
    </DescriptionListItem>
  );
}

/** A checksum row of a description list: mono, cut in the middle only when out of room, with its own copy control. */
export function HashItem({
  term,
  value,
  noun,
}: {
  term: string;
  value?: string;
  noun: string;
}) {
  return <FactItem term={term} value={value} noun={noun} tail={8} />;
}

/** A hash inside a table cell: shortened, with a copy control that copies the whole value. */
export function HashCell({ value, noun }: { value: string; noun: string }) {
  return (
    <span className="inline-flex items-center gap-1">
      <span className="text-mono-small">{truncateMiddle(value, 19)}</span>
      <CopyControl value={value} noun={noun} />
    </span>
  );
}

/** One file's own download: an icon button named for the file, the presigned-URL flow of the pane's Download. */
export function RowDownloadButton({
  file,
  loading,
  onClick,
}: {
  file: string;
  loading?: boolean;
  onClick: () => void;
}) {
  const t = usePackageDetailMessages();
  return (
    <IconButton
      aria-label={t.downloadFileName(file)}
      loading={loading}
      onClick={onClick}
    >
      <Icon name="upload" size={16} className="rotate-180" />
    </IconButton>
  );
}
