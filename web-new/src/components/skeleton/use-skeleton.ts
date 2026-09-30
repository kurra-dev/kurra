import { useEffect, useState } from "react";

import { useDelayedFlag } from "@/hooks";

export const SKELETON_TIMEOUT_MS = 10_000;

/**
 * Timing for a loading region (SKL-01, SKL-10). `busy` covers the pending window and the
 * hold; `showSkeleton` follows the 300ms delay and 500ms minimum; `timedOut` flips at `timeout`.
 */
export function useSkeleton({
  loading,
  timeout = SKELETON_TIMEOUT_MS,
}: {
  loading: boolean;
  timeout?: number;
}): { busy: boolean; showSkeleton: boolean; timedOut: boolean } {
  const showSkeleton = useDelayedFlag(loading);
  const [timedOut, setTimedOut] = useState(false);

  useEffect(() => {
    if (!loading) {
      setTimedOut(false);
      return;
    }
    const t = setTimeout(() => setTimedOut(true), timeout);
    return () => clearTimeout(t);
  }, [loading, timeout]);

  return { busy: loading || showSkeleton, showSkeleton, timedOut };
}
