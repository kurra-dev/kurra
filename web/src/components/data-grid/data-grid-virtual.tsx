import { useLayoutEffect, type ReactNode, type RefObject } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";

export type VirtualHandle = { scrollToIndex: (index: number) => void };

export type VirtualRowsProps = {
  count: number;
  scrollEl: HTMLElement | null;
  estimate: number;
  overscan: number;
  /** Height of the sticky header row inside the scroller. */
  margin: number;
  handleRef: RefObject<VirtualHandle | null>;
  renderAt: (index: number, measure: (el: Element | null) => void) => ReactNode;
};

/** Windowed rows for a selection grid past 100 rows. Loaded lazily, only when `virtualize` is set. */
export default function VirtualRows({
  count,
  scrollEl,
  estimate,
  overscan,
  margin,
  handleRef,
  renderAt,
}: VirtualRowsProps) {
  const virtualizer = useVirtualizer({
    count,
    estimateSize: () => estimate,
    overscan,
    scrollMargin: margin,
    getScrollElement: () => scrollEl,
    measureElement: (el) => el.getBoundingClientRect().height || estimate,
  });
  useLayoutEffect(() => {
    handleRef.current = {
      scrollToIndex: (index) => virtualizer.scrollToIndex(index),
    };
    return () => {
      handleRef.current = null;
    };
  }, [virtualizer, handleRef]);
  const items = virtualizer.getVirtualItems();
  const total = virtualizer.getTotalSize();
  const first = items[0];
  const last = items[items.length - 1];
  const before = first ? Math.max(0, first.start - margin) : 0;
  const after = last ? Math.max(0, total - (last.end - margin)) : 0;
  return (
    <>
      <div
        role="presentation"
        aria-hidden="true"
        data-slot="data-grid-spacer"
        style={{ height: before }}
      />
      {items.map((item) =>
        renderAt(item.index, (el) => virtualizer.measureElement(el)),
      )}
      <div
        role="presentation"
        aria-hidden="true"
        data-slot="data-grid-spacer"
        style={{ height: after }}
      />
    </>
  );
}
