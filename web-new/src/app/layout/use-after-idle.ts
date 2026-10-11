import { useEffect, useState } from "react";

/**
 * False until the page has settled (the browser is idle, or two seconds have passed), then true. For parts of the page
 * that nobody needs in the first moments, so their code loads after the page appears and not before it.
 */
export function useAfterIdle(): boolean {
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    const ready = () => setIdle(true);
    if (typeof window.requestIdleCallback === "function") {
      const id = window.requestIdleCallback(ready, { timeout: 2000 });
      return () => window.cancelIdleCallback(id);
    }
    const id = window.setTimeout(ready, 300);
    return () => window.clearTimeout(id);
  }, []);
  return idle;
}
