import { useCallback, useState } from "react";

import { useCoarsePointer } from "@/hooks";

import type { PageSize } from "./pagination.messages";

export const PAGE_SIZES: readonly PageSize[] = [25, 50, 100];

/** URL parameter names, the same in every table (PGN-03). */
export const PAGINATION_PARAMS = {
  cursor: "after",
  pageSize: "limit",
} as const;

const STORE_PREFIX = "kurra:page-size:";

export function parsePageSize(
  raw: string | null | undefined,
  coarse: boolean,
): PageSize {
  const n =
    typeof raw === "string" && /^\d+$/.test(raw.trim()) ? Number(raw) : NaN;
  const found = PAGE_SIZES.find((size) => size === n);
  return found ?? (coarse ? 25 : 50);
}

const key = (tableId: string, personId?: string) =>
  `${STORE_PREFIX}${personId ?? "anonymous"}:${tableId}`;

function readStored(tableId: string, personId?: string): string | null {
  try {
    return window.localStorage.getItem(key(tableId, personId));
  } catch {
    return null;
  }
}

function writeStored(
  tableId: string,
  personId: string | undefined,
  size: PageSize,
) {
  try {
    window.localStorage.setItem(key(tableId, personId), String(size));
  } catch {
    // device memory is a convenience
  }
}

/** URL value, else per person per table memory, else the default; the consumer resets the cursor. */
export function usePageSize({
  tableId,
  personId,
  urlValue,
}: {
  tableId: string;
  personId?: string;
  urlValue: string | null | undefined;
}): { pageSize: PageSize; onPageSizeChange: (size: PageSize) => void } {
  const coarse = useCoarsePointer();
  const [stored, setStored] = useState<string | null>(() =>
    readStored(tableId, personId),
  );
  const fromUrl = parsePageSize(urlValue, coarse);
  const valid = PAGE_SIZES.some((s) => String(s) === (urlValue ?? "").trim());
  const pageSize = valid ? fromUrl : parsePageSize(stored, coarse);
  const onPageSizeChange = useCallback(
    (size: PageSize) => {
      writeStored(tableId, personId, size);
      setStored(String(size));
    },
    [tableId, personId],
  );
  return { pageSize, onPageSizeChange };
}
