import {
  useCallback,
  useLayoutEffect,
  useState,
  type RefCallback,
} from "react";

/**
 * Whether the element's content is currently cut (text-overflow or line clamp).
 * Drives tooltip-on-truncate (G-41): the tooltip opens only while `truncated`.
 * Re-measures every render and on resize.
 *
 *   const { ref, truncated } = useIsTruncated<HTMLSpanElement>();
 */
export function useIsTruncated<T extends HTMLElement = HTMLElement>(): {
  ref: RefCallback<T>;
  truncated: boolean;
} {
  const [el, setEl] = useState<T | null>(null);
  const [truncated, setTruncated] = useState(false);
  const ref = useCallback<RefCallback<T>>((node) => setEl(node), []);

  const measure = useCallback(() => {
    if (!el) return setTruncated(false);
    setTruncated(
      el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight,
    );
  }, [el]);

  useLayoutEffect(() => {
    measure();
  });

  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [el, measure]);

  return { ref, truncated };
}
