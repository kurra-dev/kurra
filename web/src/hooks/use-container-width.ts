import { useCallback, useEffect, useState, type RefCallback } from "react";

/** Nearest ancestor (or self) that declares `container-name: <name>` with inline-size containment. */
export function findNamedContainer(
  start: Element | null,
  name: string,
  outermost = false,
): Element | null {
  let found: Element | null = null;
  for (let node: Element | null = start; node; node = node.parentElement) {
    const cs = getComputedStyle(node);
    const names = (cs.containerName ?? "").split(/\s+/);
    if (
      names.includes(name) &&
      /inline-size|size/.test(cs.containerType ?? "")
    ) {
      if (!outermost) return node;
      found = node;
    }
  }
  return found;
}

/** Content-box inline size: the border box less padding and border, the same box the observer reports. */
function contentBoxWidth(element: Element): number {
  const cs = getComputedStyle(element);
  const inset = (
    [
      "paddingLeft",
      "paddingRight",
      "borderLeftWidth",
      "borderRightWidth",
    ] as const
  ).reduce((sum, key) => sum + (parseFloat(cs[key]) || 0), 0);
  return Math.max(0, element.getBoundingClientRect().width - inset);
}

/**
 * Content-box width (CC-58) of the nearest container named `name`, for behavior CSS
 * cannot express (CC-33). Attach `ref` to any element inside that container.
 * `width` is null until measured, and stays null when there is no such container
 * (then the widest tier applies, CC-63 item 4).
 *
 *   const { ref, width } = useContainerWidth("vp");
 */
export function useContainerWidth(name: string): {
  ref: RefCallback<Element>;
  width: number | null;
} {
  const [anchor, setAnchor] = useState<Element | null>(null);
  const ref = useCallback<RefCallback<Element>>((node) => setAnchor(node), []);
  return { ref, width: useElementContainerWidth(anchor, name) };
}

/** Same as `useContainerWidth` but starting from an element you already hold (an anchor, a trigger). */
export function useElementContainerWidth(
  anchor: Element | null,
  name: string,
  outermost = false,
): number | null {
  const [width, setWidth] = useState<number | null>(null);

  useEffect(() => {
    const container = anchor
      ? findNamedContainer(anchor, name, outermost)
      : null;
    if (!container) {
      setWidth(null);
      return;
    }
    const read = (entry?: ResizeObserverEntry) =>
      entry?.contentBoxSize?.[0]?.inlineSize ??
      entry?.contentRect?.width ??
      contentBoxWidth(container);
    setWidth(read());
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((entries) =>
      setWidth(read(entries[entries.length - 1])),
    );
    ro.observe(container);
    return () => ro.disconnect();
  }, [anchor, name, outermost]);

  return width;
}
