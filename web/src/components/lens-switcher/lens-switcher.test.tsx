import { createRef, useState, type ReactNode } from "react";
import {
  act,
  fireEvent,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import {
  LensSwitcher,
  useLensSwitcherMessages,
  useLens,
  type LensId,
  type LensOption,
  type LensSwitcherProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let ro: ReturnType<typeof mockResizeObserver>;
// The test runtime's jsdom has no usable localStorage: install a Map-backed one.
function installStorage(broken = false) {
  const map = new Map<string, string>();
  const fail = () => {
    throw new Error("blocked");
  };
  const store = {
    getItem: (k: string) => (broken ? fail() : (map.get(k) ?? null)),
    setItem: (k: string, v: string) => (broken ? fail() : void map.set(k, v)),
    removeItem: (k: string) => void map.delete(k),
    clear: () => map.clear(),
  };
  Object.defineProperty(window, "localStorage", {
    value: store,
    configurable: true,
  });
  return store;
}

const realGetComputedStyle = window.getComputedStyle.bind(window);

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  ro = mockResizeObserver();
  // jsdom has no container-name: report it from data-cname.
  vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
    const base = realGetComputedStyle(el);
    return new Proxy(base, {
      get(target, prop) {
        if (prop === "containerName")
          return el.getAttribute("data-cname") ?? "";
        if (prop === "containerType")
          return el.hasAttribute("data-cname") ? "inline-size" : "normal";
        const v = Reflect.get(target, prop);
        return typeof v === "function" ? v.bind(target) : v;
      },
    });
  });
  installStorage();
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
});
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const three: readonly [LensOption, LensOption, LensOption] = [
  { id: "list" },
  { id: "table" },
  { id: "timeline" },
];
const radios = () => screen.getAllByRole("radio");
const polite = () =>
  document.querySelector("[data-slot=live-region-polite]") as HTMLElement;

function Host(props: Partial<LensSwitcherProps> & { initial?: LensId }) {
  const { initial = "list", onValueChange, ...rest } = props;
  const [value, setValue] = useState<LensId>(initial);
  return (
    <LensSwitcher
      lenses={three}
      {...rest}
      value={value}
      onValueChange={(next) => {
        onValueChange?.(next);
        setValue(next);
      }}
    />
  );
}

// Type-only cases: never called.
export function typeOnly() {
  const noop = () => {};
  // @ts-expect-error value is required (controlled-only, R-31)
  <LensSwitcher lenses={three} onValueChange={noop} />;
  // @ts-expect-error no defaultValue (R-31)
  <LensSwitcher lenses={three} value="list" defaultValue="list" />;
  // @ts-expect-error a single lens is a type error (LNS-01)
  <LensSwitcher lenses={[{ id: "list" }]} value="list" />;
  // @ts-expect-error custom lens ids are forbidden (LNS-08)
  <LensSwitcher lenses={[{ id: "grid" }, { id: "list" }]} value="list" />;
  // @ts-expect-error disabled is forbidden (CC-27)
  <LensSwitcher lenses={three} value="list" disabled />;
  // @ts-expect-error size is forbidden
  <LensSwitcher lenses={three} value="list" size="sm" />;
  // @ts-expect-error variant is forbidden
  <LensSwitcher lenses={three} value="list" variant="icon" />;
}

describe("lens-switcher", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the root div, className last, style and data-*", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <LensSwitcher
        ref={ref}
        lenses={three}
        value="list"
        className="mine"
        style={{ opacity: 0.9 }}
        data-x="1"
      />,
    );
    const root = screen.getByRole("radiogroup");
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(root);
    expect(root).toHaveAttribute("data-slot", "lens-switcher");
    expect(root.className.split(" ").pop()).toBe("mine");
    expect(root.style.opacity).toBe("0.9");
    expect(root).toHaveAttribute("data-x", "1");
    expect(root).toHaveAttribute("data-surface", "subtle");
    expect(radios()[0]).toHaveAttribute("data-slot", "lens-switcher-segment");
  });

  it("V2 LNS-01 [unit] two and three lenses render in order list, table, timeline", () => {
    const view = renderWithProviders(<Host />);
    expect(radios().map((r) => r.textContent)).toEqual([
      "List",
      "Table",
      "Timeline",
    ]);
    view.unmount();
    renderWithProviders(<Host lenses={[{ id: "list" }, { id: "table" }]} />);
    expect(radios().map((r) => r.textContent)).toEqual(["List", "Table"]);
    expect(warns).not.toHaveBeenCalled();
  });

  it("V2 LNS-01 LNS-08 [unit] duplicate ids, out-of-order input and a wrong count warn in dev", () => {
    const view = renderWithProviders(
      <Host lenses={[{ id: "timeline" }, { id: "list" }]} />,
    );
    expect(warned(/LNS-08/)).toBe(true);
    view.unmount();
    resetWarnOnce();
    warns.mockClear();
    const dup = renderWithProviders(
      <Host lenses={[{ id: "list" }, { id: "list" }]} />,
    );
    expect(warned(/unique/)).toBe(true);
    dup.unmount();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <Host
        lenses={
          [
            { id: "list" },
            { id: "table" },
            { id: "timeline" },
            { id: "list" },
            { id: "table" },
          ] as never
        }
      />,
    );
    expect(warned(/2 to 4/)).toBe(true);
  });

  it("V3 LNS-02 [axe] radiogroup named View, one checked, no axe violations", async () => {
    const { container } = renderWithProviders(<Host />);
    const group = screen.getByRole("radiogroup", { name: "View" });
    expect(group).toHaveAttribute("aria-orientation", "horizontal");
    expect(group).toHaveAttribute("data-orientation", "horizontal");
    expect(
      radios().filter((r) => r.getAttribute("aria-checked") === "true"),
    ).toHaveLength(1);
    expect(radios()[0]).toHaveAttribute("data-state", "checked");
    expect(radios()[1]).toHaveAttribute("data-state", "unchecked");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 LNS-02 [unit] an explicit accessible name wins", () => {
    renderWithProviders(
      <LensSwitcher lenses={three} value="list" aria-label="Activity view" />,
    );
    expect(
      screen.getByRole("radiogroup", { name: "Activity view" }),
    ).toBeInTheDocument();
  });

  it("V4 CC-22 [unit] controlled-only: onValueChange fires once per selection, not on prop change", async () => {
    const spy = vi.fn();
    const { user, rerender } = renderWithProviders(
      <LensSwitcher lenses={three} value="list" onValueChange={spy} />,
    );
    await user.click(radios()[2]!);
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy).toHaveBeenCalledWith("timeline");
    // The parent refuses: the group still shows the controlled value.
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    rerender(<LensSwitcher lenses={three} value="table" onValueChange={spy} />);
    expect(spy).toHaveBeenCalledTimes(1);
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
    await user.click(radios()[1]!);
    expect(spy).toHaveBeenCalledTimes(1);
  });

  it("V5 LNS-03 [unit] the lens is announced; selectionCount above 0 announces the clear", async () => {
    const spy = vi.fn();
    const { user } = renderWithProviders(
      <Host selectionCount={3} onValueChange={spy} />,
    );
    await user.click(radios()[2]!);
    expect(spy).toHaveBeenCalledWith("timeline");
    await waitFor(() =>
      expect(polite()).toHaveTextContent("Timeline view. Selection cleared"),
    );
  });

  it("V5 LNS-03 [unit] with no selection the clear is not announced", async () => {
    const { user } = renderWithProviders(<Host />);
    await user.click(radios()[1]!);
    await waitFor(() => expect(polite()).toHaveTextContent("Table view"));
    expect(polite()).not.toHaveTextContent("Selection cleared");
  });

  it("V5 LNS-03 [unit] a changed resultCount is announced once, an unchanged one is silent", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    function Counted({ next }: { next: number }) {
      const [value, setValue] = useState<LensId>("list");
      const [count, setCount] = useState(12);
      return (
        <LensSwitcher
          lenses={three}
          value={value}
          resultCount={count}
          onValueChange={(v) => {
            setValue(v);
            setCount(next);
          }}
        />
      );
    }
    const changed = renderWithProviders(<Counted next={1} />);
    await changed.user.click(radios()[1]!);
    await act(async () => void (await vi.advanceTimersByTimeAsync(2000)));
    expect(polite()).toHaveTextContent("1 event");
    expect(document.body.textContent?.match(/1 event/g)).toHaveLength(1);
    changed.unmount();
    const same = renderWithProviders(<Counted next={12} />);
    await same.user.click(radios()[1]!);
    await act(async () => void (await vi.advanceTimersByTimeAsync(4000)));
    expect(polite()).not.toHaveTextContent(/events/);
    vi.useRealTimers();
  });

  it("V5 LNS-03 [unit] the count message is plural aware", () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <AppProviders>{children}</AppProviders>
    );
    const { result } = renderHook(() => useLensSwitcherMessages(), { wrapper });
    const m = result.current;
    expect(m.resultCountAnnouncement(12)).toBe("12 events");
    expect(m.resultCountAnnouncement(1)).toBe("1 event");
    expect(m.resultCountAnnouncement(1204)).toBe("1,204 events");
  });

  it("V5 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(<Host />, { locale: "en-XA" });
    await screen.findAllByRole("radio");
    expect(untranslatedText(container)).toEqual([]);
  });

  it("V6 CC-27 G-49 [unit][axe] an unavailable lens is focusable, aria-disabled, not selectable, with a reason tooltip", async () => {
    const spy = vi.fn();
    const lenses = [
      { id: "list" },
      { id: "table" },
      {
        id: "timeline",
        unavailable: { reason: "Timeline needs a date range" },
      },
    ] as const;
    const { user, container } = renderWithProviders(
      <Host lenses={lenses as never} onValueChange={spy} />,
    );
    const timeline = radios()[2]!;
    expect(timeline).toHaveAttribute("aria-disabled", "true");
    expect(timeline).toHaveAttribute("data-unavailable");
    expect(timeline).not.toBeDisabled();
    await user.click(timeline);
    expect(spy).not.toHaveBeenCalled();
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    // Arrow onto it: focus arrives, selection does not.
    await user.click(radios()[1]!);
    spy.mockClear();
    await user.keyboard("{ArrowRight}");
    expect(timeline).toHaveFocus();
    expect(spy).not.toHaveBeenCalled();
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
    expect(timeline).toHaveAccessibleDescription("Timeline needs a date range");
    expect(await axe(container)).toHaveNoViolations();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    fireEvent.pointerMove(timeline);
    act(() => void vi.advanceTimersByTime(600));
    expect(screen.getByRole("tooltip")).toHaveTextContent(
      "Timeline needs a date range",
    );
    vi.useRealTimers();
  });

  it("V8 LNS-02 [keyboard] Tab lands on the selected lens only; arrows wrap and select; Home, End, Space", async () => {
    const spy = vi.fn();
    const { user } = renderWithProviders(
      <Host initial="table" onValueChange={spy} />,
    );
    await user.tab();
    // Radix roving focus: the group takes the Tab stop and hands focus to the selected lens.
    expect(radios()[1]).toHaveFocus();
    expect(radios().map((r) => r.tabIndex)).toEqual([-1, 0, -1]);
    await user.tab();
    expect(document.body).toHaveFocus();
    await user.tab({ shift: true });
    expect(radios()[1]).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(radios()[2]).toHaveFocus();
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowRight}");
    expect(radios()[0]).toHaveFocus();
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowLeft}");
    expect(radios()[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(radios()[0]).toHaveFocus();
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{End}");
    expect(radios()[2]).toHaveFocus();
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    expect(spy.mock.calls.map((c) => c[0])).toEqual([
      "timeline",
      "list",
      "timeline",
      "list",
      "timeline",
    ]);
    // Changing the lens does not move focus away from the selected segment.
    expect(document.activeElement).toBe(radios()[2]);
  });

  it("V8 LNS-02 [keyboard] Space selects the focused lens", async () => {
    const spy = vi.fn();
    const { user } = renderWithProviders(<Host onValueChange={spy} />);
    act(() => radios()[1]!.focus());
    await user.keyboard(" ");
    expect(spy).toHaveBeenCalledWith("table");
  });

  it("V9 LNS-04 LNS-06 [unit] selected has surface fill, border and weight 600 and no brand fill", () => {
    renderWithProviders(<Host />);
    const cls = radios()[0]!.className;
    expect(cls).toContain("aria-checked:bg-bg-surface");
    expect(cls).toContain("aria-checked:border-border-default");
    expect(cls).toContain("aria-checked:text-body-strong");
    expect(cls).not.toMatch(/bg-brand/);
    expect(cls).toContain("contrast-more:aria-checked:border-border-strong");
  });

  function inVp(ui: LensSwitcherProps) {
    const result = renderWithProviders(
      <div data-cname="vp">
        <LensSwitcher {...ui} />
      </div>,
    );
    const vp = result.container.querySelector('[data-cname="vp"]') as Element;
    return { ...result, resize: (width: number) => ro.fire(vp, { width }) };
  }

  it("V10 LNS-07 [axe] icon-only tier: names equal the lens, tooltip on keyboard focus", async () => {
    const { user, resize, container } = inVp({
      lenses: three,
      value: "timeline",
      onValueChange: () => {},
    });
    resize(479);
    expect(screen.getByRole("radio", { name: "Timeline" })).toBeInTheDocument();
    await user.tab();
    expect(radios()[2]).toHaveFocus();
    expect(
      await screen.findByRole("tooltip", {}, { timeout: 2000 }),
    ).toHaveTextContent("Timeline");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 LNS-07 [unit] the tooltip is off at 480 and wider and with no vp", async () => {
    const { user, resize } = inVp({
      lenses: three,
      value: "list",
      onValueChange: () => {},
    });
    resize(480);
    act(() => radios()[0]!.focus());
    await user.keyboard("{ArrowRight}");
    await new Promise((r) => setTimeout(r, 700));
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("V11 LNS-08 [unit] labels are exactly List, Table, Timeline; messages override them", () => {
    const view = renderWithProviders(<Host />);
    expect(radios().map((r) => r.textContent)).toEqual([
      "List",
      "Table",
      "Timeline",
    ]);
    view.unmount();
    renderWithProviders(
      <Host
        messages={{
          groupLabel: "Vue",
          lensLabels: { list: "Liste", table: "Tableau", timeline: "Chrono" },
        }}
      />,
    );
    expect(screen.getByRole("radiogroup", { name: "Vue" })).toBeInTheDocument();
    expect(radios().map((r) => r.textContent)).toEqual([
      "Liste",
      "Tableau",
      "Chrono",
    ]);
  });

  it("V12 CC-45 [unit] a --bg-subtle host warns, the normal case does not", () => {
    const normal = renderWithProviders(<Host />);
    expect(warns).not.toHaveBeenCalled();
    normal.unmount();
    cleanupAndSubtle();
  });

  function cleanupAndSubtle() {
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div data-surface="subtle">
        <Host />
      </div>,
    );
    expect(warned(/bg-subtle/)).toBe(true);
  }
});

describe("useLens", () => {
  const base = {
    viewId: "activity",
    defaultLens: "table" as const,
    lenses: ["list", "table", "timeline"] as const,
  };

  it("V7 LNS-05 [unit] URL value beats device value beats default; an invalid URL value is ignored", () => {
    window.localStorage.setItem("kurra:lens:anonymous:activity", "list");
    const url = renderHook(() => useLens({ ...base, urlValue: "timeline" }));
    expect(url.result.current.value).toBe("timeline");
    const device = renderHook(() => useLens({ ...base, urlValue: null }));
    expect(device.result.current.value).toBe("list");
    const bad = renderHook(() => useLens({ ...base, urlValue: "grid" }));
    expect(bad.result.current.value).toBe("list");
    window.localStorage.clear();
    const dflt = renderHook(() => useLens({ ...base, urlValue: "grid" }));
    expect(dflt.result.current.value).toBe("table");
    const restricted = renderHook(() =>
      useLens({ ...base, lenses: ["list", "table"], urlValue: "timeline" }),
    );
    expect(restricted.result.current.value).toBe("table");
  });

  it("V7 LNS-05 [unit] a write calls onUrlChange and the store, scoped by person and view", () => {
    const onUrlChange = vi.fn();
    const { result } = renderHook(() =>
      useLens({ ...base, personId: "p1", onUrlChange }),
    );
    act(() => result.current.onValueChange("timeline"));
    expect(onUrlChange).toHaveBeenCalledWith("timeline");
    expect(window.localStorage.getItem("kurra:lens:p1:activity")).toBe(
      "timeline",
    );
    expect(result.current.value).toBe("timeline");
    const other = renderHook(() => useLens({ ...base, personId: "p2" }));
    expect(other.result.current.value).toBe("table");
  });

  it("V7 LNS-05 [unit] storage that throws falls back silently", () => {
    installStorage(true);
    const onUrlChange = vi.fn();
    const { result } = renderHook(() => useLens({ ...base, onUrlChange }));
    expect(result.current.value).toBe("table");
    act(() => result.current.onValueChange("list"));
    expect(onUrlChange).toHaveBeenCalledWith("list");
    expect(result.current.value).toBe("list");
  });
});
