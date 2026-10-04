import { createRef, useState, type ReactElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";

import { AnnounceContext, type Announce } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { axe } from "@/test/render";

import {
  Skeleton,
  SkeletonAvatar,
  SkeletonBlock,
  SkeletonChart,
  SkeletonEcosystemTile,
  SkeletonListRows,
  SkeletonPanel,
  SkeletonRegion,
  SkeletonTableRows,
  SkeletonText,
  useSkeletonMessages,
  useSkeleton,
} from "./index";

// The region reads its copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  vi.useFakeTimers();
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V2 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const cols = [
  { priority: 1, width: 60 },
  { priority: 2, width: 30 },
  { priority: 3, width: 40 },
] as const;
const region = (c: HTMLElement) =>
  c.querySelector('[data-slot="skeleton-region"]') as HTMLElement;
const advance = (ms: number) => act(() => void vi.advanceTimersByTime(ms));

function withAnnounce(spy: Announce, ui: ReactNode) {
  return <AnnounceContext.Provider value={spy}>{ui}</AnnounceContext.Provider>;
}

function Region(props: {
  status: "ready" | "loading" | "error";
  extra?: object;
}) {
  return (
    <SkeletonRegion
      status={props.status}
      shape={<SkeletonListRows rows={5} />}
      errorContent={<p>Could not load upstreams</p>}
      label="Upstreams"
      rowCount={5}
      {...props.extra}
    >
      <p>content</p>
    </SkeletonRegion>
  );
}

describe("SkeletonRegion", () => {
  it("V1 CC-12 CC-13 CC-14: ref on region, className last, style merged, data-* passed", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = render(
      <SkeletonRegion
        ref={ref}
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
        shape={<SkeletonText />}
      >
        <p>content</p>
      </SkeletonRegion>,
    );
    expect(ref.current).toBe(region(container));
    expect(ref.current).toHaveClass("ms-2");
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(ref.current).toHaveAttribute("data-x", "1");
    const skel = render(<Skeleton className="ms-2" />).container.firstChild;
    expect(skel).toHaveClass("ms-2");
  });

  it("V2 CC-36: messages override the announcement; default copy is plural aware", () => {
    const { result } = renderHook(() => useSkeletonMessages(), {
      wrapper: i18n,
    });
    const say = result.current.loadedAnnouncement;
    expect(say("Upstreams")).toBe("Upstreams loaded");
    expect(say("Upstreams", 5)).toBe("Upstreams loaded, 5 rows");
    expect(say("Members", 1)).toBe("Members loaded, 1 row");
    const spy = vi.fn();
    const { rerender } = render(
      withAnnounce(
        spy,
        <Region
          status="loading"
          extra={{ messages: { loadedAnnouncement: () => "Klaar" } }}
        />,
      ),
    );
    rerender(
      withAnnounce(
        spy,
        <Region
          status="ready"
          extra={{ messages: { loadedAnnouncement: () => "Klaar" } }}
        />,
      ),
    );
    expect(spy).toHaveBeenCalledWith("Klaar", { politeness: "polite" });
  });

  it("V2 CC-36: the loaded announcement comes from the catalog", async () => {
    vi.useRealTimers();
    const spy = vi.fn();
    const wrapper = ({ children }: { children?: ReactNode }) => (
      <I18nProvider locale="en-XA" syncDocument={false}>
        {withAnnounce(spy, children)}
      </I18nProvider>
    );
    const { container, rerender } = renderPlain(<Region status="loading" />, {
      wrapper,
    });
    await waitFor(() => expect(region(container)).not.toBeNull());
    rerender(<Region status="ready" />);
    await screen.findByText("content");
    expect(spy).toHaveBeenCalledTimes(1);
    // The pseudo-locale puts accents on every translated word, so plain ASCII would be hardcoded English.
    // eslint-disable-next-line no-control-regex -- checks for any non-ASCII character
    expect(spy.mock.calls[0]![0]).toMatch(/[^\u0000-\u007f]/);
  });

  it("V3 SKL-01 [unit]: data at 100ms never renders blocks", () => {
    const { container, rerender } = render(<Region status="loading" />);
    advance(100);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    rerender(<Region status="ready" />);
    advance(1000);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(screen.getByText("content")).toBeInTheDocument();
  });

  it("V3 SKL-01 [unit]: data at 400ms shows blocks from 300ms and holds them until 800ms", () => {
    const { container, rerender } = render(<Region status="loading" />);
    advance(299);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    advance(1);
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    advance(100);
    rerender(<Region status="ready" />);
    advance(399);
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(screen.queryByText("content")).toBeNull();
    advance(1);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(screen.getByText("content")).toBeInTheDocument();
    expect(region(container)).not.toHaveAttribute("aria-busy");
  });

  it("V3 SKL-01 [unit]: at 10s the region times out and calls onTimeout", () => {
    const onTimeout = vi.fn();
    const { container } = render(
      <Region status="loading" extra={{ onTimeout }} />,
    );
    advance(9999);
    expect(onTimeout).not.toHaveBeenCalled();
    advance(1);
    expect(onTimeout).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Could not load upstreams")).toBeInTheDocument();
    expect(region(container)).not.toHaveAttribute("aria-busy");
  });

  it("V3 SKL-01: timeout is configurable", () => {
    const onTimeout = vi.fn();
    render(<Region status="loading" extra={{ onTimeout, timeout: 2000 }} />);
    advance(2000);
    expect(onTimeout).toHaveBeenCalledTimes(1);
  });

  it("V4 SKL-05 [axe]: aria-busy from the start, blocks aria-hidden with no role, text or focusable child", async () => {
    vi.useRealTimers();
    const { container } = render(<Region status="loading" />);
    expect(region(container)).toHaveAttribute("aria-busy", "true");
    expect(region(container)).toHaveAttribute("data-loading");
    await act(async () => {
      await new Promise((r) => setTimeout(r, 350));
    });
    const blocks = container.querySelectorAll('[data-slot="skeleton"]');
    expect(blocks.length).toBeGreaterThan(0);
    for (const b of blocks) {
      expect(b).toHaveAttribute("aria-hidden", "true");
      expect(b).not.toHaveAttribute("role");
      expect(b.textContent).toBe("");
      expect(b.children).toHaveLength(0);
      expect(b).not.toHaveAttribute("tabindex");
    }
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 SKL-06 [unit]: one polite completion message, none on showing", () => {
    const spy = vi.fn();
    const { rerender } = render(withAnnounce(spy, <Region status="loading" />));
    advance(400);
    expect(spy).not.toHaveBeenCalled();
    rerender(withAnnounce(spy, <Region status="ready" />));
    advance(1000);
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy).toHaveBeenCalledWith("Upstreams loaded, 5 rows", {
      politeness: "polite",
    });
    rerender(withAnnounce(spy, <Region status="ready" />));
    expect(spy).toHaveBeenCalledTimes(1);
  });

  it("V5 SKL-06 [unit]: none when userInitiated", () => {
    const spy = vi.fn();
    const extra = { userInitiated: true };
    const { rerender } = render(
      withAnnounce(spy, <Region status="loading" extra={extra} />),
    );
    rerender(withAnnounce(spy, <Region status="ready" extra={extra} />));
    advance(1000);
    expect(spy).not.toHaveBeenCalled();
  });

  it("V5 SKL-06: without a live region provider the announcement is skipped with a warning", () => {
    const { rerender } = render(<Region status="loading" />);
    rerender(<Region status="ready" />);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("live region"));
  });

  it("V8 SKL-10 [unit][axe]: status error shows errorContent, aria-busy absent", async () => {
    vi.useRealTimers();
    const { container } = render(<Region status="error" />);
    expect(screen.getByText("Could not load upstreams")).toBeInTheDocument();
    expect(region(container)).not.toHaveAttribute("aria-busy");
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 SKL-07 [unit]: a nested region warns", () => {
    render(
      <SkeletonRegion shape={<SkeletonText />}>
        <SkeletonRegion shape={<SkeletonText />}>
          <p>inner</p>
        </SkeletonRegion>
      </SkeletonRegion>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("nested"));
  });

  it("V11 SKL-13 [keyboard]: focus on an outside control stays through show and swap", () => {
    function Host() {
      const [status, setStatus] = useState<"loading" | "ready">("loading");
      return (
        <>
          <button onClick={() => setStatus("ready")}>Outside</button>
          <Region status={status} />
        </>
      );
    }
    const { container } = render(<Host />);
    const btn = screen.getByRole("button", { name: "Outside" });
    btn.focus();
    advance(400);
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(btn).toHaveFocus();
    act(() => btn.click());
    advance(1000);
    expect(screen.getByText("content")).toBeInTheDocument();
    expect(btn).toHaveFocus();
  });

  it("SKL-02: reserved height is a custom property, applied only while busy", () => {
    const style = { "--x-skeleton-region-h": "calc(var(--space-10) * 5)" };
    const { container, rerender } = render(
      <SkeletonRegion status="loading" shape={<SkeletonText />} style={style}>
        <p>content</p>
      </SkeletonRegion>,
    );
    expect(
      region(container).style.getPropertyValue("--x-skeleton-region-h"),
    ).toBe("calc(var(--space-10) * 5)");
    expect(region(container).className).toContain("--x-skeleton-region-h");
    rerender(
      <SkeletonRegion status="ready" shape={<SkeletonText />} style={style}>
        <p>content</p>
      </SkeletonRegion>,
    );
    advance(1000);
    expect(region(container).className).not.toContain("--x-skeleton-region-h");
  });
});

describe("useSkeleton", () => {
  it("V3 SKL-01: busy from the start, showSkeleton after 300ms, timedOut at the timeout", () => {
    function Probe({ loading }: { loading: boolean }) {
      const s = useSkeleton({ loading, timeout: 1000 });
      return (
        <p data-busy={s.busy} data-show={s.showSkeleton} data-out={s.timedOut}>
          state
        </p>
      );
    }
    const { rerender } = render(<Probe loading />);
    const el = () => screen.getByText("state");
    expect(el()).toHaveAttribute("data-busy", "true");
    expect(el()).toHaveAttribute("data-show", "false");
    advance(300);
    expect(el()).toHaveAttribute("data-show", "true");
    advance(700);
    expect(el()).toHaveAttribute("data-out", "true");
    rerender(<Probe loading={false} />);
    advance(1000);
    expect(el()).toHaveAttribute("data-busy", "false");
    expect(el()).toHaveAttribute("data-out", "false");
  });
});

describe("shapes", () => {
  it("V6 SKL-09 [unit]: 5 rows by default, rows=12 clamps to 10", () => {
    const rows = (c: HTMLElement) =>
      c.querySelectorAll('[data-slot="skeleton-row"]').length;
    expect(rows(render(<SkeletonTableRows columns={cols} />).container)).toBe(
      5,
    );
    expect(
      rows(render(<SkeletonTableRows columns={cols} rows={12} />).container),
    ).toBe(10);
    expect(rows(render(<SkeletonListRows />).container)).toBe(5);
    expect(rows(render(<SkeletonListRows rows={12} />).container)).toBe(10);
  });

  it("V7 SKL-04 [lint]: no animate-* or transition-* in the source", () => {
    for (const f of [
      "skeleton.tsx",
      "skeleton.variants.ts",
      "use-skeleton.ts",
    ]) {
      const src = readFileSync(new URL(f, import.meta.url), "utf8");
      expect(src).not.toMatch(/\b(animate|transition|duration)-/);
      expect(src).not.toMatch(/animation|@keyframes/);
    }
  });

  it("V9 SKL-12 [unit]: a block in a button or dialog footer warns", () => {
    render(
      <button type="button">
        <Skeleton />
      </button>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("spinner"));
    warns.mockClear();
    resetWarnOnce();
    render(
      <div data-slot="dialog-footer">
        <Skeleton />
      </div>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("spinner"));
  });

  it("V10 SKL-11 [unit]: ecosystem tile and avatar contain no text", () => {
    const { container } = render(
      <>
        <SkeletonEcosystemTile />
        <SkeletonEcosystemTile size={32} />
        <SkeletonAvatar />
      </>,
    );
    for (const el of container.children) {
      expect(el.textContent).toBe("");
      expect(el.children).toHaveLength(0);
      expect(el).toHaveAttribute("aria-hidden", "true");
    }
    expect(container.children[1]).toHaveClass("size-8");
  });

  it("V12 SKL-03 [unit]: priority 3 renders and hides below cq-lg; two-line below cq-md", () => {
    const { container } = render(
      <SkeletonTableRows
        columns={cols}
        rows={1}
        leading="tile"
        trailing="pill"
      />,
    );
    const p3 = container.querySelector('[data-priority="3"]');
    expect(p3).not.toBeNull();
    expect(p3).toHaveClass("@max-cq-lg/vp:hidden");
    expect(container.querySelector('[data-slot="skeleton-row"]')).toHaveClass(
      "@max-cq-md/vp:min-h-row2",
    );
  });

  it("SKL-03: text lines take widths 90, 70, 40 in turn", () => {
    const { container } = render(<SkeletonText lines={4} />);
    const w = [
      ...container.querySelectorAll<HTMLElement>('[data-slot="skeleton"]'),
    ].map((e) => e.style.width);
    expect(w).toEqual(["90%", "70%", "40%", "90%"]);
  });

  it("emphasis is automatic on the panel and chart heading bars; block reads --x-skeleton-h", () => {
    const panel = render(<SkeletonPanel />).container;
    expect(panel.querySelector('[data-slot="skeleton"]')).toHaveClass(
      "bg-skeleton-shine",
    );
    expect(panel.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(5);
    const chart = render(<SkeletonChart />).container;
    expect(chart.querySelector('[data-slot="skeleton"]')).toHaveClass(
      "bg-skeleton-shine",
    );
    expect(render(<SkeletonBlock />).container.firstChild).toHaveClass(
      "h-[var(--x-skeleton-h,var(--control-h))]",
    );
  });

  it("V4 SKL-05 [axe]: every shape is hidden from assistive tech and passes axe", async () => {
    vi.useRealTimers();
    const { container } = render(
      <>
        <SkeletonText />
        <SkeletonBlock />
        <SkeletonPanel />
        <SkeletonChart />
        <SkeletonListRows />
        <SkeletonTableRows columns={cols} />
      </>,
    );
    for (const el of container.children) {
      expect(el).toHaveAttribute("aria-hidden", "true");
    }
    expect(await axe(container)).toHaveNoViolations();
  });
});
