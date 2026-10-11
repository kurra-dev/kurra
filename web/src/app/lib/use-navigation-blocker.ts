import { useBlocker } from "@tanstack/react-router";
import { useEffect, useMemo, useRef } from "react";

import type { NavigationBlocker } from "@/components/create-edit-form";

type Subscriber = {
  shouldBlock: () => boolean;
  onBlocked: (proceed: () => void, stay: () => void) => void;
};

/**
 * Hands a create or edit form the router's navigation blocker, so leaving the page with unsaved changes asks first.
 * The blocker always blocks: the form's guard lets a clean navigation straight through and asks only when there are
 * unsaved changes. `closing` runs a navigation the form itself started (its own Cancel, already confirmed) without
 * asking again.
 */
export function useNavigationBlocker() {
  const subscriber = useRef<Subscriber | null>(null);
  const isClosing = useRef(false);
  const blocker = useBlocker({
    shouldBlockFn: () =>
      !isClosing.current && (subscriber.current?.shouldBlock() ?? false),
    withResolver: true,
    enableBeforeUnload: () => subscriber.current?.shouldBlock() ?? false,
  });
  useEffect(() => {
    if (blocker.status === "blocked")
      subscriber.current?.onBlocked(blocker.proceed, blocker.reset);
  }, [blocker]);
  const navigationBlocker = useMemo<NavigationBlocker>(
    () => ({
      subscribe: (shouldBlock, onBlocked) => {
        const mine = { shouldBlock, onBlocked };
        subscriber.current = mine;
        return () => {
          if (subscriber.current === mine) subscriber.current = null;
        };
      },
    }),
    [],
  );
  const closing = async (go: () => unknown) => {
    isClosing.current = true;
    try {
      await go();
    } finally {
      isClosing.current = false;
    }
  };
  return { navigationBlocker, closing };
}
