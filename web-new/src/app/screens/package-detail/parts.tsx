import type { ReactNode } from "react";

import { CopyControl } from "@/components/copy-control";
import { DescriptionListItem } from "@/components/description-list";
import {
  Panel,
  PanelActions,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";
import { EMPTY_VALUE, truncateMiddle } from "@/hooks";

import { RelativeTime } from "../package-browser/relative-time";
import { packageDetailMessages as t } from "./package-detail.messages";

/** A dated fact: a coarse relative time, the exact UTC instant in the tooltip. */
export function Time({ iso }: { iso?: string }) {
  if (!iso) return <span>{EMPTY_VALUE}</span>;
  return <RelativeTime iso={iso} />;
}

/** A calendar date in UTC (key created and expiry: relative time would misread a future date). */
export function DateOnly({ iso }: { iso: string }) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return <span>{EMPTY_VALUE}</span>;
  return (
    <time dateTime={iso}>
      {d.toLocaleDateString(undefined, {
        dateStyle: "medium",
        timeZone: "UTC",
      })}
    </time>
  );
}

const factsClass =
  "[&_[data-slot=description-list]]:rounded-none [&_[data-slot=description-list]]:border-0 [&_[data-slot=description-list]]:bg-transparent [&_[data-slot=description-list]]:p-0";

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

/** "Not yet available" reasons the API reports honestly (never a fabricated clean result). Plain text, so a page of
 * them does not trip the three-alerts-per-view rule. */
export function Unavailable({ children }: { children: ReactNode }) {
  return (
    <p data-slot="unavailable" className="m-0 text-body text-fg-muted">
      <strong className="text-body-strong text-fg-default">
        {t.notAvailable}
      </strong>{" "}
      {children}
    </p>
  );
}

/** A checksum row of a description list: mono, middle-truncated, with its own copy control. */
export function HashItem({
  term,
  value,
  noun,
}: {
  term: string;
  value?: string;
  noun: string;
}) {
  if (!value) return <DescriptionListItem term={term} />;
  return (
    <DescriptionListItem
      term={term}
      mono
      truncate="middle"
      copy={{ value, label: `Copy ${noun}` }}
    >
      {value}
    </DescriptionListItem>
  );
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
