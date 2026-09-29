import { createRef, useRef } from "react";
import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { axe } from "@/test/render";

import {
  STICKY_KINDS,
  StickyRegion,
  StickyScope,
  isShortViewport,
  planStickyStack,
  useMeasureSticky,
  useStickyBudget,
  useStickyRegion,
  type StickyKind,
  type StickyMeasure,
} from "./index";

// Fixed measured heights (the specimen size table); jsdom has no layout.
const H: Record<StickyKind, number> = {
  "top-bar": 48,
  "condensed-header": 48,
  toolbar: 48,
  "column-header": 36,
  "bottom-bar": 56,
};
const all = (safeInset = 0): StickyMeasure[] =>
  (Object.keys(H) as StickyKind[]).map((kind) => ({
    kind,
    height: H[kind],
    safeInset: kind === "bottom-bar" ? safeInset : undefined,
  }));
const plan = (
  layoutHeight: number,
  o: Partial<{
    visualHeight: number;
    regions: StickyMeasure[];
    editableFocused: boolean;
  }> = {},
) =>
  planStickyStack({
    layoutHeight,
    visualHeight: o.visualHeight ?? layoutHeight,
    regions: o.regions ?? all(),
    editableFocused: o.editableFocused ?? false,
  });

const typeOnly = (fn: () => unknown): void => void fn;

type RoCallback = ResizeObserverCallback;
const roCallbacks = new Map<Element, RoCallback>();
const ioCallbacks = new Map<Element, IntersectionObserverCallback>();

function setViewport(layout: number, visual = layout) {
  Object.defineProperty(window, "innerHeight", {
    value: layout,
    configurable: true,
  });
  Object.defineProperty(window, "visualViewport", {
    value: {
      height: visual,
      addEventListener: () => {},
      removeEventListener: () => {},
    },
    configurable: true,
  });
}

function resize(el: Element, height: number) {
  el.setAttribute("data-h", String(height));
  const cb = roCallbacks.get(el);
  act(() => {
    cb?.(
      [
        {
          borderBoxSize: [{ blockSize: height }],
        } as unknown as ResizeObserverEntry,
      ],
      {} as ResizeObserver,
    );
  });
}

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let scrollIntoView: ReturnType<typeof vi.fn>;
let restoreMedia: () => void;

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  roCallbacks.clear();
  ioCallbacks.clear();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private cb: RoCallback) {}
      observe(el: Element) {
        roCallbacks.set(el, this.cb);
      }
      disconnect() {}
      unobserve() {}
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(private cb: IntersectionObserverCallback) {}
      observe(el: Element) {
        ioCallbacks.set(el, this.cb);
      }
      disconnect() {}
      unobserve() {}
    },
  );
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
    function (this: HTMLElement) {
      const h = Number(this.getAttribute("data-h") ?? 0);
      return {
        height: h,
        width: 0,
        top: 0,
        left: 0,
        bottom: h,
        right: 0,
        x: 0,
        y: 0,
      } as DOMRect;
    },
  );
  scrollIntoView = vi.fn();
  HTMLElement.prototype.scrollIntoView = scrollIntoView as never;
  restoreMedia = mockMatchMedia().restore;
  setViewport(900);
});

afterEach(() => {
  restoreMedia();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function scopeEl() {
  return document.querySelector('[data-slot="sticky-scope"]') as HTMLElement;
}
function region(kind: string) {
  return document.querySelector(`[data-kind="${kind}"]`) as HTMLElement;
}
function R({ kind, ...rest }: { kind: StickyKind } & Record<string, unknown>) {
  return (
    <StickyRegion kind={kind} data-h={H[kind]} data-kind={kind} {...rest}>
      {kind}
    </StickyRegion>
  );
}

describe("planStickyStack", () => {
  it("V1 STK-01 [unit]: budgets for 900, 600 and 390 tall, and visualHeight when smaller", () => {
    expect(plan(900).budget).toBe(360);
    expect(plan(600).budget).toBe(240);
    expect(plan(390).budget).toBe(156);
    expect(plan(900, { visualHeight: 500 }).budget).toBe(200);
  });

  it("V2 STK-02 [unit]: 499 releases condensed header, toolbar and column header; 500 does not for that reason", () => {
    const short = plan(499, { visualHeight: 900 });
    expect(short.short).toBe(true);
    expect(short.released).toEqual([
      "condensed-header",
      "toolbar",
      "column-header",
    ]);
    expect(short.stuck).toEqual(["top-bar", "bottom-bar"]);
    const ok = plan(500, { visualHeight: 900 });
    expect(ok.short).toBe(false);
    expect(ok.released).toEqual(["condensed-header"]); // 500 < 640 (PGH-10), not because short
    expect(plan(500, { visualHeight: 900 }).released).not.toContain("toolbar");
    expect(isShortViewport(499)).toBe(true);
    expect(isShortViewport(500)).toBe(false);
  });

  it("V3 STK-02 STK-01 [unit]: drop order 5, 4, 3 when over budget", () => {
    const p = plan(640, { regions: all(34) });
    expect(p.budget).toBe(256);
    expect(p.released).toEqual(["condensed-header"]);
    expect(p.used).toBeLessThanOrEqual(p.budget);
    const tight = plan(640, { visualHeight: 500, regions: all(34) });
    expect(tight.budget).toBe(200);
    expect(tight.released).toEqual(["condensed-header", "toolbar"]);
    const tighter = plan(640, { visualHeight: 400, regions: all(34) });
    expect(tighter.released).toEqual([
      "condensed-header",
      "toolbar",
      "bottom-bar",
    ]);
  });

  it("V4 STK-01 [unit]: keyboard open hides the bottom bar and re-plans on the visual height", () => {
    const p = plan(800, { visualHeight: 300, editableFocused: true });
    expect(p.keyboardOpen).toBe(true);
    expect(p.hidden).toEqual(["bottom-bar"]);
    expect(p.budget).toBe(120);
    expect(p.released).toEqual(["condensed-header", "toolbar"]);
    expect(p.used).toBeLessThanOrEqual(p.budget);
  });

  it("V5 STK-08 [unit]: keyboardOpen needs editable focus and strictly under 75 percent", () => {
    expect(plan(800, { visualHeight: 300 }).keyboardOpen).toBe(false);
    expect(plan(800, { visualHeight: 300 }).hidden).toEqual([]);
    expect(
      plan(800, { visualHeight: 600, editableFocused: true }).keyboardOpen,
    ).toBe(false);
    expect(
      plan(800, { visualHeight: 599, editableFocused: true }).keyboardOpen,
    ).toBe(true);
  });

  it("V6 STK-01 [unit]: a top bar that alone exceeds the budget is unresolved and never released", () => {
    const p = plan(900, { visualHeight: 100 });
    expect(p.unresolved).toBe(true);
    expect(p.stuck).toContain("top-bar");
    expect(p.released).not.toContain("top-bar");
    expect(p.released).not.toContain("column-header");
  });

  it("STICKY_KINDS holds the size table data (STK-02)", () => {
    const byKind = Object.fromEntries(STICKY_KINDS.map((k) => [k.kind, k]));
    expect(byKind["top-bar"]?.dropRank).toBeNull();
    expect(byKind["condensed-header"]).toMatchObject({
      dropRank: 5,
      minLayoutHeight: 640,
      stackIndex: 2,
    });
    expect(byKind.toolbar?.dropRank).toBe(4);
    expect(byKind["column-header"]?.dropRank).toBeNull();
    expect(byKind["bottom-bar"]).toMatchObject({
      edge: "bottom",
      dropRank: 3,
      releasedWhenShort: false,
    });
  });
});

describe("StickyScope and StickyRegion", () => {
  it("V7 STK-05 [unit]: a second bottom bar is released and a dev error is logged", () => {
    render(
      <StickyScope>
        <R kind="bottom-bar" data-kind="one" />
        <StickyRegion kind="bottom-bar" data-h={56} data-kind="two">
          two
        </StickyRegion>
      </StickyScope>,
    );
    expect(region("one").style.position).toBe("sticky");
    expect(region("two").style.position).toBe("static");
    expect(errors).toHaveBeenCalledTimes(1);
    expect(String(errors.mock.calls[0]?.[0])).toContain("STK-05");
    errors.mockClear();
  });

  it("V8 STK-03 [unit][lint]: a kind outside the closed list does not compile", () => {
    typeOnly(() => (
      // @ts-expect-error "sidebar" is not a StickyKind
      <StickyRegion kind="sidebar" />
    ));
    typeOnly(() => (
      // @ts-expect-error kind is required
      <StickyRegion />
    ));
    expect(true).toBe(true);
  });

  it("V9 STK-06 [unit]: --x-sticky-stack-h sums stuck top-stack heights and excludes a top bar outside the scroller", () => {
    function Bar() {
      const ref = useRef<HTMLDivElement>(null);
      useMeasureSticky("top-bar", ref, { overlapsScroller: false });
      return <div ref={ref} data-h={48} />;
    }
    render(
      <StickyScope>
        <Bar />
        <R kind="toolbar" />
        <R kind="column-header" />
      </StickyScope>,
    );
    expect(scopeEl().style.getPropertyValue("--x-sticky-stack-h")).toBe("84px");
    expect(scopeEl().style.scrollPaddingTop).toBe("var(--x-sticky-stack-h)");
    expect(region("toolbar").style.top).toBe("0px");
    expect(region("column-header").style.top).toBe("48px");
    resize(region("toolbar"), 44);
    expect(scopeEl().style.getPropertyValue("--x-sticky-stack-h")).toBe("80px");
    expect(region("column-header").style.top).toBe("44px");
  });

  it("V10 STK-07 [unit]: opaque fill class, data-stuck follows the observer, data-surface only for subtle", () => {
    render(
      <StickyScope>
        <R kind="toolbar" />
        <R kind="column-header" surface="subtle" />
      </StickyScope>,
    );
    const toolbar = region("toolbar");
    expect(toolbar).toHaveClass("bg-bg-surface");
    expect(toolbar.className).not.toMatch(
      /bg-transparent|bg-\S+\/|backdrop|opacity/,
    );
    expect(toolbar).not.toHaveAttribute("data-surface");
    expect(region("column-header")).toHaveAttribute("data-surface", "subtle");
    expect(region("column-header")).toHaveClass("bg-bg-subtle");
    expect(toolbar).not.toHaveAttribute("data-stuck");
    Object.defineProperty(scopeEl(), "scrollTop", {
      value: 20,
      configurable: true,
    });
    const fire = (ratio: number) =>
      act(() =>
        ioCallbacks.get(toolbar)?.(
          [{ intersectionRatio: ratio } as IntersectionObserverEntry],
          {} as IntersectionObserver,
        ),
      );
    fire(0.5);
    expect(toolbar).toHaveAttribute("data-stuck", "");
    fire(1);
    expect(toolbar).not.toHaveAttribute("data-stuck");
  });

  it("V11 STK-08 [keyboard][unit]: focusing an input under a stubbed visualViewport hides the bottom bar and scrolls it into view", async () => {
    setViewport(800, 300);
    const { user } = await import("@/test/render").then((m) =>
      m.renderWithProviders(
        <StickyScope>
          <R kind="toolbar" />
          <input aria-label="Note" />
          <R kind="bottom-bar" />
        </StickyScope>,
      ),
    );
    expect(region("bottom-bar").style.display).toBe("");
    await user.click(screen.getByRole("textbox", { name: "Note" }));
    expect(region("bottom-bar").style.display).toBe("none");
    expect(scrollIntoView).toHaveBeenCalledWith({
      block: "center",
      behavior: "smooth",
    });
    await user.tab();
    expect(region("bottom-bar").style.display).toBe("");
  });

  it("V11 STK-08 CC-33 [unit]: reduced motion scrolls with behavior auto", async () => {
    restoreMedia();
    restoreMedia = mockMatchMedia({
      "(prefers-reduced-motion: reduce)": true,
    }).restore;
    setViewport(800, 300);
    const { renderWithProviders } = await import("@/test/render");
    const { user } = renderWithProviders(
      <StickyScope>
        <input aria-label="Note" />
      </StickyScope>,
    );
    await user.click(screen.getByRole("textbox", { name: "Note" }));
    expect(scrollIntoView).toHaveBeenCalledWith({
      block: "center",
      behavior: "auto",
    });
  });

  it("V14 STK-10 [unit]: --x-sticky-bottom-h mirrors the measured bar and is 0 with none, released or keyboard open", async () => {
    const bottom = () =>
      scopeEl().style.getPropertyValue("--x-sticky-bottom-h");
    const first = render(
      <StickyScope>
        <R kind="toolbar" />
      </StickyScope>,
    );
    expect(bottom()).toBe("0px");
    expect(scopeEl().style.scrollPaddingBottom).toBe(
      "var(--x-sticky-bottom-h)",
    );
    first.unmount();

    const withBar = render(
      <StickyScope>
        <R kind="bottom-bar" />
      </StickyScope>,
    );
    expect(bottom()).toBe("56px");
    resize(region("bottom-bar"), 90);
    expect(bottom()).toBe("90px");
    withBar.unmount();

    setViewport(200); // budget 80: top bar 48 + bar 56 is over, the bar is dropped (rank 3)
    const released = render(
      <StickyScope>
        <R kind="top-bar" />
        <R kind="bottom-bar" />
      </StickyScope>,
    );
    expect(bottom()).toBe("0px");
    expect(region("bottom-bar").style.position).toBe("static");
    released.unmount();

    setViewport(800, 300);
    const { renderWithProviders } = await import("@/test/render");
    const { user } = renderWithProviders(
      <StickyScope>
        <input aria-label="Note" />
        <R kind="bottom-bar" />
      </StickyScope>,
    );
    expect(bottom()).toBe("56px");
    await user.click(screen.getByRole("textbox", { name: "Note" }));
    expect(bottom()).toBe("0px");
  });

  it("V12 CC-12 CC-13 CC-14 CC-15: ref, className last, style merge and asChild on scope and region", () => {
    const scopeRef = createRef<HTMLDivElement>();
    const regionRef = createRef<HTMLDivElement>();
    render(
      <StickyScope ref={scopeRef} className="mine" style={{ color: "red" }}>
        <StickyRegion
          ref={regionRef}
          kind="toolbar"
          className="mine-r"
          style={{ position: "absolute", top: 9, color: "blue" }}
          data-h={48}
        >
          x
        </StickyRegion>
      </StickyScope>,
    );
    expect(scopeRef.current).toBe(scopeEl());
    expect(scopeEl()).toHaveClass("mine");
    expect(scopeEl().style.color).toBe("red");
    const r = regionRef.current as HTMLElement;
    expect(r.className.split(" ").pop()).toBe("mine-r");
    expect(r.style.color).toBe("blue");
    // position and top are owned by the module, never the caller
    expect(r.style.position).toBe("sticky");
    expect(r.style.top).toBe("0px");
    expect(r).toHaveAttribute("data-slot", "sticky-region");
  });

  it("V12 CC-15: asChild renders the caller's element for scope and region", () => {
    render(
      <StickyScope asChild>
        <main aria-label="Content">
          <StickyRegion kind="toolbar" asChild>
            <header aria-label="Bar" data-h={48}>
              x
            </header>
          </StickyRegion>
        </main>
      </StickyScope>,
    );
    const main = screen.getByRole("main", { name: "Content" });
    expect(main).toHaveAttribute("data-slot", "sticky-scope");
    const header = screen.getByRole("banner", { name: "Bar" });
    expect(header).toHaveAttribute("data-slot", "sticky-region");
    expect(header.style.position).toBe("sticky");
  });

  it("V13 CC-45: no console.error in normal use; a region outside a scope warns once and stays static", () => {
    const { rerender } = render(
      <StickyScope>
        <R kind="toolbar" />
      </StickyScope>,
    );
    expect(errors).not.toHaveBeenCalled();
    rerender(<div />);
    render(<R kind="toolbar" />);
    render(<R kind="column-header" />);
    expect(region("toolbar").style.position).toBe("static");
    expect(warns).toHaveBeenCalledTimes(1);
    expect(errors).not.toHaveBeenCalled();
  });

  it("enabled=false keeps the region static and registers nothing", () => {
    render(
      <StickyScope>
        <R kind="toolbar" enabled={false} />
        <R kind="column-header" />
      </StickyScope>,
    );
    expect(region("toolbar").style.position).toBe("static");
    expect(region("column-header").style.top).toBe("0px");
  });

  it("STK-04 [unit]: a region inside a card warns", () => {
    render(
      <StickyScope>
        <div data-slot="card">
          <R kind="toolbar" />
        </div>
      </StickyScope>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("STK-04"));
  });

  it("useStickyBudget and useStickyRegion expose the plan and the region result", () => {
    let budget: ReturnType<typeof useStickyBudget> | undefined;
    let result: ReturnType<typeof useStickyRegion> | undefined;
    function Probe() {
      budget = useStickyBudget();
      result = useStickyRegion("toolbar");
      return <div ref={result.ref} data-h={48} />;
    }
    render(
      <StickyScope>
        <Probe />
      </StickyScope>,
    );
    expect(budget).toMatchObject({
      budget: 360,
      used: 48,
      short: false,
      keyboardOpen: false,
    });
    expect(result?.style).toEqual({ position: "sticky", top: "0px" });
    expect(result?.props["data-slot"]).toBe("sticky-region");
    expect(result?.released).toBe(false);
  });

  it("reads data-short from an ancestor for the budget and releases header, toolbar and column header (R-23)", () => {
    render(
      <div data-short="">
        <StickyScope>
          <R kind="toolbar" />
          <R kind="top-bar" />
        </StickyScope>
      </div>,
    );
    expect(region("toolbar").style.position).toBe("static");
    expect(region("top-bar").style.position).toBe("sticky");
    expect(scopeEl()).not.toHaveAttribute("data-short");
  });

  it("axe: no violations", async () => {
    const { container } = render(
      <StickyScope>
        <R kind="top-bar" />
        <R kind="toolbar" />
        <button type="button">Save</button>
        <R kind="bottom-bar" />
      </StickyScope>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
