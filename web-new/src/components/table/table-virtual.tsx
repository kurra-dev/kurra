import {
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import {
  useVirtualizer,
  useWindowVirtualizer,
  type Virtualizer,
} from "@tanstack/react-virtual";

export type VirtualHandle = { scrollToIndex: (index: number) => void };

export type VirtualBodyProps = {
  count: number;
  mode: "page" | "self";
  scrollEl: HTMLElement | null;
  estimate: number;
  handleRef: RefObject<VirtualHandle | null>;
  renderAt: (index: number, measure: (el: Element | null) => void) => ReactNode;
};

const OVERSCAN = 8;

type AnyVirtualizer =
  Virtualizer<globalThis.Window, Element> | Virtualizer<HTMLElement, Element>;

function PageRows({
  count,
  estimate,
  handleRef,
  renderAt,
  margin,
}: VirtualBodyProps & { margin: number }) {
  const virtualizer = useWindowVirtualizer({
    count,
    estimateSize: () => estimate,
    overscan: OVERSCAN,
    scrollMargin: margin,
    measureElement: (el) => el.getBoundingClientRect().height || estimate,
  });
  return (
    <Rows
      virtualizer={virtualizer}
      margin={margin}
      handleRef={handleRef}
      renderAt={renderAt}
    />
  );
}

function SelfScroll({
  count,
  estimate,
  scrollEl,
  handleRef,
  renderAt,
  margin,
}: VirtualBodyProps & { margin: number }) {
  const virtualizer = useVirtualizer({
    count,
    estimateSize: () => estimate,
    overscan: OVERSCAN,
    scrollMargin: margin,
    getScrollElement: () => scrollEl,
    measureElement: (el) => el.getBoundingClientRect().height || estimate,
  });
  return (
    <Rows
      virtualizer={virtualizer}
      margin={margin}
      handleRef={handleRef}
      renderAt={renderAt}
    />
  );
}

function Rows({
  virtualizer,
  margin,
  handleRef,
  renderAt,
}: {
  virtualizer: AnyVirtualizer;
  margin: number;
  handleRef: RefObject<VirtualHandle | null>;
  renderAt: VirtualBodyProps["renderAt"];
}) {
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
      <tr
        role="presentation"
        aria-hidden="true"
        data-slot="table-spacer"
        style={{ display: "block", height: before }}
      />
      {items.map((item) =>
        renderAt(item.index, (el) => virtualizer.measureElement(el)),
      )}
      <tr
        role="presentation"
        aria-hidden="true"
        data-slot="table-spacer"
        style={{ display: "block", height: after }}
      />
    </>
  );
}

function findScroller(from: Element | null): HTMLElement | null {
  for (
    let node = from?.parentElement ?? null;
    node;
    node = node.parentElement
  ) {
    const { overflowY } = getComputedStyle(node);
    if (overflowY === "auto" || overflowY === "scroll") return node;
  }
  return null;
}

/** Windowed rows (R-29). Loaded lazily by the Table, only when virtualization is on. */
export default function VirtualBody(props: VirtualBodyProps) {
  const anchor = useRef<HTMLTableRowElement>(null);
  const [state, setState] = useState<{
    margin: number;
    scroller: HTMLElement | null;
    ready: boolean;
  }>({ margin: 0, scroller: null, ready: false });
  useLayoutEffect(() => {
    const el = anchor.current;
    if (!el) return;
    const scroller = props.mode === "self" ? props.scrollEl : findScroller(el);
    const top = el.getBoundingClientRect().top;
    const margin = scroller
      ? top - scroller.getBoundingClientRect().top + scroller.scrollTop
      : top + window.scrollY;
    setState({ margin: Math.round(margin), scroller, ready: true });
  }, [props.mode, props.scrollEl, props.count]);
  return (
    <>
      <tr
        ref={anchor}
        role="presentation"
        aria-hidden="true"
        data-slot="table-spacer"
        style={{ display: "block", height: 0 }}
      />
      {!state.ready ? null : state.scroller ? (
        <SelfScroll
          {...props}
          scrollEl={state.scroller}
          margin={state.margin}
        />
      ) : (
        <PageRows {...props} margin={state.margin} />
      )}
    </>
  );
}
