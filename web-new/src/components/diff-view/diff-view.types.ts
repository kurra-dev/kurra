import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName } from "@/lib/types";

import type { DiffViewMessages } from "./diff-view.messages";

export type { AccessibleName, DiffViewMessages };

export type DiffLineKind = "context" | "add" | "remove";
/** UTF-16 offsets into `text`, end exclusive. */
export type DiffWordRange = { start: number; end: number };
export type DiffLine = {
  id: string;
  kind: DiffLineKind;
  /** null for an added line. */
  oldNumber: number | null;
  /** null for a removed line. */
  newNumber: number | null;
  text: string;
  /** Changed words, drawn with the word tokens. */
  words?: readonly DiffWordRange[];
  /** Nearest heading (for example a JSON path), shown in the hunk header. */
  section?: string;
  /** Replaces the computed hunk header text when this line starts a hunk. */
  header?: string;
};
export type DiffChange = {
  id: string;
  name: string;
  from: string | null;
  to: string | null;
  added: number;
  removed: number;
};
export type DiffViewMode = "split" | "unified";

type DiffBase = Omit<ComponentProps<"div">, "children"> &
  AccessibleName & {
    density?: "comfortable" | "compact";
    messages?: Partial<DiffViewMessages>;
    value?: DiffViewMode;
    defaultValue?: DiffViewMode;
    onValueChange?: (value: DiffViewMode) => void;
    selected?: readonly string[];
    stat?: "auto" | "always" | "never";
    oldLabel?: ReactNode;
    newLabel?: ReactNode;
    comparison?: "version" | "inherited";
    /** Unchanged lines kept around each change. */
    context?: number;
  };

export type DiffViewProps = DiffBase &
  (
    | { status?: "ready" | "loading"; error?: never }
    | {
        status: "error";
        error: { message: ReactNode; onRetry?: () => void };
      }
  ) &
  (
    | { variant?: "text"; lines: readonly DiffLine[]; changes?: never }
    | {
        variant: "structured";
        changes: readonly DiffChange[];
        lines?: never;
      }
  );
