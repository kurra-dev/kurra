import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName } from "@/lib/types";

export type { AccessibleName };

export type LogTone = "neutral" | "info" | "success" | "warning" | "error";

export type LogLine = {
  id: string;
  /** ISO 8601 UTC with Z and millisecond precision, for example "2026-09-29T10:14:07.412Z". */
  time: string;
  /** `neutral` is DBG, `info` INF, `success` OK, `warning` WRN, `error` ERR. */
  tone: LogTone;
  /** Verbatim text; never rewritten or truncated. */
  message: string;
};

export type LogViewerMessages = {
  levelLabel: Record<LogTone, string>;
  searchLabel: string;
  matchCount: (current: number, total: number) => string;
  followLabel: string;
  wrapLabel: string;
  timestampsLabel: string;
  downloadLabel: string;
  copyLabel: string;
  moreActionsLabel: string;
  newLines: (count: number) => string;
  lineCount: (count: number) => string;
  followingStatus: string;
  pausedStatus: string;
  emptyLabel: string;
  summaryAnnouncement: (count: number) => string;
  redacted: string;
  retryLabel: string;
  loadingLabel: string;
};

type LogViewerBase = Omit<
  ComponentProps<"div">,
  "children" | "role" | "aria-live"
> &
  AccessibleName & {
    lines: readonly LogLine[];
    density?: "comfortable" | "compact";
    messages?: Partial<LogViewerMessages>;
    redact?: RegExp | readonly RegExp[];
    onDownload?: () => void | Promise<void>;
    toolbar?: boolean;
    query?: string;
    defaultQuery?: string;
    onQueryChange?: (query: string) => void;
    wrap?: boolean;
    defaultWrap?: boolean;
    onWrapChange?: (wrap: boolean) => void;
    selected?: readonly string[];
    defaultSelected?: readonly string[];
    onSelectedChange?: (ids: readonly string[]) => void;
  };

export type LogViewerProps = LogViewerBase &
  (
    | { status?: "ready" | "loading"; error?: never }
    | {
        status: "error";
        error: { message: ReactNode; onRetry?: () => void };
      }
  ) &
  (
    | {
        variant?: "static";
        follow?: never;
        defaultFollow?: never;
        onFollowChange?: never;
      }
    | {
        variant: "live";
        follow?: boolean;
        defaultFollow?: boolean;
        onFollowChange?: (follow: boolean) => void;
      }
  );
