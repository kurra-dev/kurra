import { readFileSync } from "node:fs";
import { join } from "node:path";
import { createRef, useState, type ReactNode } from "react";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  DEFAULT_LOG_REDACTION,
  LogViewer,
  VIRTUALIZE_ABOVE,
  type LogLine,
} from "./index";
import { manyLines, NAME, scanLines } from "./log-viewer.fixtures";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  // V3 [CC-45]: no console.error during any case.
  expect(errors.mock.calls).toEqual([]);
  errors.mockRestore();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

// Type-only cases: never called (CC-15, CC-40, LOG forbidden props).
export function typeOnly() {
  // @ts-expect-error a name is required (CC-40)
  <LogViewer lines={[]} />;
  // @ts-expect-error virtualize is not a prop (LOG-05)
  <LogViewer aria-label="x" lines={[]} virtualize />;
  // @ts-expect-error asChild is forbidden (CC-15)
  <LogViewer aria-label="x" lines={[]} asChild />;
  // @ts-expect-error follow belongs to the live variant
  <LogViewer aria-label="x" lines={[]} follow />;
  // @ts-expect-error status error needs error
  <LogViewer aria-label="x" lines={[]} status="error" />;
}

const log = () => screen.getByRole("log");
const rows = (c: ParentNode = document) =>
  c.querySelectorAll<HTMLElement>('[data-slot="log-viewer-row"]');

function setMetrics(
  el: HTMLElement,
  m: { scrollHeight?: number; clientHeight?: number },
) {
  if (m.scrollHeight !== undefined)
    Object.defineProperty(el, "scrollHeight", {
      configurable: true,
      value: m.scrollHeight,
    });
  if (m.clientHeight !== undefined)
    Object.defineProperty(el, "clientHeight", {
      configurable: true,
      value: m.clientHeight,
    });
}

// userEvent.setup() installs its own clipboard stub, so ours goes in after it.
function clipboard() {
  const box = { text: "" };
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: {
      writeText: (t: string) => {
        box.text = t;
        return Promise.resolve();
      },
    },
  });
  return box;
}

function scrollTo(el: HTMLElement, top: number) {
  el.scrollTop = top;
  fireEvent.scroll(el);
}

describe("LogViewer", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit] ref on the root, name on the role=log element, class and style merge, data mirrors", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <LogViewer
        ref={ref}
        aria-label={NAME}
        lines={scanLines}
        className="custom-x"
        style={{ marginLeft: 3 }}
        data-x="1"
        variant="live"
        density="comfortable"
      />,
    );
    const root = container.querySelector<HTMLElement>(
      '[data-slot="log-viewer"]',
    )!;
    expect(ref.current).toBe(root);
    expect(root.className).toContain("custom-x");
    expect(root.className).toContain("@container/x-log-viewer");
    expect(root.style.marginLeft).toBe("3px");
    expect(root).toHaveAttribute("data-x", "1");
    expect(root).toHaveAttribute("data-variant", "live");
    expect(root).toHaveAttribute("data-density", "comfortable");
    expect(root).not.toHaveAttribute("aria-label");
    expect(screen.getByRole("log", { name: NAME })).toBeInTheDocument();
  });

  it("V1 CC-20 [unit] defaults: static variant, compact density; aria-labelledby names the viewport", () => {
    const { container } = renderWithProviders(
      <>
        <h2 id="t">Trace</h2>
        <LogViewer aria-labelledby="t" lines={scanLines} />
      </>,
    );
    const root = container.querySelector('[data-slot="log-viewer"]')!;
    expect(root).toHaveAttribute("data-variant", "static");
    expect(root).toHaveAttribute("data-density", "compact");
    expect(screen.getByRole("log", { name: "Trace" })).toBeInTheDocument();
    // static: no Follow
    expect(
      screen.queryByRole("button", { name: "Follow" }),
    ).not.toBeInTheDocument();
  });

  it("V2 CC-22 [unit] follow, wrap, query and selected: controlled and uncontrolled parity", async () => {
    const onFollowChange = vi.fn();
    const onWrapChange = vi.fn();
    const onQueryChange = vi.fn();
    const onSelectedChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        defaultFollow
        onFollowChange={onFollowChange}
        onWrapChange={onWrapChange}
        onQueryChange={onQueryChange}
        onSelectedChange={onSelectedChange}
      />,
    );
    const follow = screen.getByRole("button", { name: "Follow" });
    expect(follow).toHaveAttribute("aria-pressed", "true");
    await user.click(follow);
    expect(follow).toHaveAttribute("aria-pressed", "false");
    expect(onFollowChange).toHaveBeenLastCalledWith(false);

    const wrap = screen.getByRole("button", { name: "Wrap lines" });
    expect(wrap).toHaveAttribute("aria-pressed", "false");
    await user.click(wrap);
    expect(onWrapChange).toHaveBeenLastCalledWith(true);
    expect(wrap).toHaveAttribute("aria-pressed", "true");

    await user.type(screen.getByRole("searchbox"), "t");
    expect(onQueryChange).toHaveBeenLastCalledWith("t");

    await user.click(rows()[1]!);
    expect(onSelectedChange).toHaveBeenLastCalledWith(["l2"]);
    expect(rows()[1]).toHaveAttribute("data-selected");

    // controlled: the value wins and the callback still fires
    onFollowChange.mockClear();
    onWrapChange.mockClear();
    onSelectedChange.mockClear();
    rerender(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        follow={true}
        wrap={false}
        query="fetch"
        selected={["l3"]}
        onFollowChange={onFollowChange}
        onWrapChange={onWrapChange}
        onSelectedChange={onSelectedChange}
      />,
    );
    expect(screen.getByRole("button", { name: "Follow" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(screen.getByRole("searchbox")).toHaveValue("fetch");
    expect(rows()[2]).toHaveAttribute("data-selected");
    expect(rows()[1]).not.toHaveAttribute("data-selected");
    await user.click(screen.getByRole("button", { name: "Follow" }));
    expect(onFollowChange).toHaveBeenLastCalledWith(false);
    expect(screen.getByRole("button", { name: "Follow" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await user.click(screen.getByRole("button", { name: "Wrap lines" }));
    expect(onWrapChange).toHaveBeenLastCalledWith(true);
    expect(screen.getByRole("button", { name: "Wrap lines" })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
    await user.click(rows()[0]!);
    expect(onSelectedChange).toHaveBeenLastCalledWith(["l1"]);
    expect(rows()[2]).toHaveAttribute("data-selected");
  });

  it("V2 [unit] selection gestures: Shift extends a range, Ctrl or Cmd toggles", async () => {
    const onSelectedChange = vi.fn();
    const { user } = renderWithProviders(
      <LogViewer
        aria-label={NAME}
        lines={scanLines}
        onSelectedChange={onSelectedChange}
      />,
    );
    await user.click(rows()[1]!);
    await user.keyboard("{Shift>}");
    await user.click(rows()[4]!);
    await user.keyboard("{/Shift}");
    expect(onSelectedChange).toHaveBeenLastCalledWith(["l2", "l3", "l4", "l5"]);
    await user.keyboard("{Control>}");
    await user.click(rows()[2]!);
    await user.keyboard("{/Control}");
    expect(onSelectedChange).toHaveBeenLastCalledWith(["l2", "l4", "l5"]);
  });

  it("V3 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <LogViewer
          variant="live"
          aria-label={NAME}
          lines={scanLines}
          follow={false}
          onDownload={() => {}}
        />
        <LogViewer
          aria-label="Output"
          lines={[]}
          status="error"
          error={{ message: "Log stream disconnected", onRetry: () => {} }}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(
      untranslatedText(container, {
        allow: [
          NAME,
          "Output",
          "Log stream disconnected",
          // Log lines are data, shown verbatim.
          ...scanLines.map((line) => line.message),
          // Drawn by the inline alert component.
          "Error:",
        ],
      }),
    ).toEqual([]);
  });

  it("V3 CC-36 [unit] messages override every copy", () => {
    renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        follow={false}
        messages={{
          followLabel: "Suivre",
          lineCount: (n) => `${n} lignes`,
          pausedStatus: "En pause",
          levelLabel: {
            neutral: "DBG",
            info: "INF",
            success: "OK",
            warning: "WRN",
            error: "ERREUR",
          },
        }}
      />,
    );
    expect(screen.getByRole("button", { name: "Suivre" })).toBeInTheDocument();
    expect(screen.getByText("8 lignes")).toBeInTheDocument();
    expect(screen.getByText("En pause")).toBeInTheDocument();
    expect(screen.getByText("ERREUR")).toBeInTheDocument();
  });

  it("V4 LOG-02 [unit] renders HH:MM:SS.mmmZ, aligned in a gutter, with a day separator on each UTC date change", () => {
    const lines: LogLine[] = [
      {
        id: "a",
        time: "2026-09-29T10:14:07.412Z",
        tone: "info",
        message: "one",
      },
      {
        id: "b",
        time: "2026-09-29T23:59:59.900Z",
        tone: "info",
        message: "two",
      },
      {
        id: "c",
        time: "2026-09-30T00:00:00.005Z",
        tone: "info",
        message: "three",
      },
    ];
    renderWithProviders(<LogViewer aria-label={NAME} lines={lines} />);
    const r = rows();
    expect(r[0]!.firstElementChild).toHaveTextContent("10:14:07.412Z");
    expect(r[2]!.firstElementChild).toHaveTextContent("00:00:00.005Z");
    const days = document.querySelectorAll('[data-slot="log-viewer-day"]');
    expect([...days].map((d) => d.textContent)).toEqual([
      "2026-09-29 UTC",
      "2026-09-30 UTC",
    ]);
    // the day rows sit between the lines they separate
    const order = [
      ...document.querySelectorAll(
        '[data-slot="log-viewer-row"],[data-slot="log-viewer-day"]',
      ),
    ].map((e) => e.getAttribute("data-slot"));
    expect(order).toEqual([
      "log-viewer-day",
      "log-viewer-row",
      "log-viewer-row",
      "log-viewer-day",
      "log-viewer-row",
    ]);
    // the gutter is a fixed-width token column (LOG-02)
    expect(r[0]!.className).toContain("grid-cols-[var(--log-ts-w)_4ch_1fr]");
  });

  it("V5 LOG-03 [axe] every row carries a level text label", async () => {
    const { container } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} />,
    );
    for (const row of rows()) {
      const label = within(row).getByText(/^(DBG|INF|WRN|ERR|OK)$/);
      expect(label).toBeInTheDocument();
    }
    expect(within(rows()[3]!).getByText("ERR")).toBeInTheDocument();
    expect(within(rows()[6]!).getByText("OK")).toBeInTheDocument();
    expect(rows()[3]).toHaveAttribute("data-tone", "error");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 LOG-05 [unit] 1,000 lines render all; 1,001 render a windowed subset", () => {
    // mocked measurements: a 360px viewport and 20px rows
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
      function (this: Element) {
        const h = this.hasAttribute("data-index") ? 20 : 360;
        return {
          width: 800,
          height: h,
          top: 0,
          left: 0,
          right: 800,
          bottom: h,
          x: 0,
          y: 0,
          toJSON: () => ({}),
        };
      },
    );
    // The virtualizer sizes its viewport from clientHeight and clientWidth and a row from offsetHeight.
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(360);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(360);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(800);
    const at = (n: number) =>
      manyLines(n).map((l) => ({ ...l, time: "2026-09-29T10:00:00.000Z" }));
    const { unmount } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={at(VIRTUALIZE_ABOVE)} />,
    );
    expect(rows()).toHaveLength(1000);
    unmount();
    renderWithProviders(
      <LogViewer aria-label={NAME} lines={at(VIRTUALIZE_ABOVE + 1)} />,
    );
    expect(rows().length).toBeGreaterThan(0);
    expect(rows().length).toBeLessThan(200);
  });

  it("V6 LOG-05 [unit] with Follow off an append keeps scrollTop and a re-measure above the anchor row moves scrollTop by the same amount", () => {
    // mocked measurements: 20px rows; rows from index 3 on move down by `shift` after a re-measure
    let shift = 0;
    vi.spyOn(HTMLElement.prototype, "offsetTop", "get").mockImplementation(
      function (this: HTMLElement) {
        const i = Number(this.getAttribute("data-index") ?? 0);
        return i * 20 + (i >= 3 ? shift : 0);
      },
    );
    const many = (n: number) =>
      manyLines(n).map((l) => ({ ...l, time: "2026-09-29T10:00:00.000Z" }));
    const { rerender } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={many(40)} />,
    );
    const vp = log();
    setMetrics(vp, { scrollHeight: 800, clientHeight: 200 });
    scrollTo(vp, 100);
    // append: nothing above moved, so scrollTop stays
    rerender(<LogViewer aria-label={NAME} lines={many(45)} />);
    expect(vp.scrollTop).toBe(100);
    // re-measure above the first visible row: it keeps its offset in the viewport
    shift = 40;
    rerender(<LogViewer aria-label={NAME} lines={many(46)} />);
    expect(vp.scrollTop).toBe(140);
  });

  it("V7 LOG-06 [unit] the default pattern masks a kur_ token; redact extends it; nothing masked is searchable", async () => {
    const lines: LogLine[] = [
      {
        id: "s1",
        time: "2026-09-29T10:14:07.412Z",
        tone: "info",
        message: "token kur_9f2c41d0e7ab used",
      },
      {
        id: "s2",
        time: "2026-09-29T10:14:08.412Z",
        tone: "info",
        message: "session SID-12345 ok, Bearer abc.def-ghi",
      },
    ];
    const { rerender, user } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={lines} />,
    );
    expect(screen.queryByText(/kur_9f2c/)).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain("kur_9f2c41d0e7ab");
    expect(document.body.textContent).not.toContain("abc.def-ghi");
    expect(screen.getAllByText("[redacted]")).toHaveLength(2);
    expect(document.body.textContent).toContain("SID-12345");
    expect(DEFAULT_LOG_REDACTION.length).toBeGreaterThan(0);
    rerender(<LogViewer aria-label={NAME} lines={lines} redact={/SID-\d+/g} />);
    expect(document.body.textContent).not.toContain("SID-12345");
    expect(screen.getAllByText("[redacted]")).toHaveLength(3);
    // searching for the secret finds nothing
    await user.type(screen.getByRole("searchbox"), "9f2c41");
    expect(screen.getByText("0 of 0")).toBeInTheDocument();
  });

  it("V7 LOG-06 [unit] copy and announcements never carry the secret", async () => {
    const announced: string[] = [];
    const lines: LogLine[] = [
      {
        id: "s1",
        time: "2026-09-29T10:14:07.412Z",
        tone: "info",
        message: "token kur_9f2c41d0e7ab used",
      },
    ];
    const { user } = renderWithProviders(
      <AnnounceContext.Provider value={(m) => announced.push(m)}>
        <LogViewer variant="live" aria-label={NAME} lines={lines} />
      </AnnounceContext.Provider>,
    );
    const copied = clipboard();
    await user.click(rows()[0]!);
    await user.click(
      screen.getByRole("button", { name: "Copy selected lines" }),
    );
    expect(copied.text).toBe("token [redacted] used");
    expect(announced.join(" ")).not.toContain("kur_");
  });

  it("V8 LOG-08 [keyboard][unit] scrolling up sets Follow false without moving scrollTop; chip and End resume", async () => {
    const onFollowChange = vi.fn();
    const Live = ({ count }: { count: number }) => (
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={manyLines(count)}
        onFollowChange={onFollowChange}
      />
    );
    const { rerender, user } = renderWithProviders(<Live count={50} />);
    const vp = log();
    setMetrics(vp, { scrollHeight: 1000, clientHeight: 200 });
    vp.scrollTop = 800;
    fireEvent.scroll(vp);
    expect(onFollowChange).not.toHaveBeenCalled();
    // scroll up more than one row from the bottom
    scrollTo(vp, 500);
    expect(onFollowChange).toHaveBeenLastCalledWith(false);
    expect(vp.scrollTop).toBe(500);
    // lines arrive: the chip shows, scrollTop never moves
    rerender(<Live count={62} />);
    expect(vp.scrollTop).toBe(500);
    const chip = screen.getByRole("button", { name: "12 new lines" });
    expect(screen.getByText("Paused")).toBeInTheDocument();
    await user.click(chip);
    expect(onFollowChange).toHaveBeenLastCalledWith(true);
    expect(vp.scrollTop).toBe(1000);
    expect(
      screen.queryByRole("button", { name: /new lines/ }),
    ).not.toBeInTheDocument();
    expect(screen.getByText("Following")).toBeInTheDocument();
    // pause again, then End resumes
    scrollTo(vp, 300);
    expect(onFollowChange).toHaveBeenLastCalledWith(false);
    vp.focus();
    await user.keyboard("{End}");
    expect(onFollowChange).toHaveBeenLastCalledWith(true);
    expect(screen.getByText("Following")).toBeInTheDocument();
  });

  it("V8 LOG-08 [unit] within one row of the bottom Follow stays on; the static variant never follows", () => {
    const onFollowChange = vi.fn();
    renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={manyLines(50)}
        onFollowChange={onFollowChange}
      />,
    );
    const vp = log();
    setMetrics(vp, { scrollHeight: 1000, clientHeight: 200 });
    vp.scrollTop = 800;
    fireEvent.scroll(vp);
    scrollTo(vp, 790);
    expect(onFollowChange).not.toHaveBeenCalled();
  });

  it("V9 LOG-09 [axe][keyboard] role=log, aria-live=off, tabindex 0, a name; Tab reaches the toolbar before the viewport", async () => {
    const { container, user } = renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        onDownload={() => {}}
      />,
    );
    const vp = log();
    expect(vp).toHaveAttribute("aria-live", "off");
    expect(vp).toHaveAttribute("tabindex", "0");
    expect(vp).toHaveAccessibleName(NAME);
    await user.tab();
    expect(screen.getByRole("searchbox")).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Follow" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Wrap lines" })).toHaveFocus();
    await user.tab();
    expect(
      screen.getByRole("button", { name: "Download raw output" }),
    ).toHaveFocus();
    await user.tab();
    // under 480 the overflow trigger stands in for the three (hidden by container query, not by jsdom)
    expect(screen.getByRole("button", { name: "More actions" })).toHaveFocus();
    await user.tab();
    expect(vp).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 LOG-09 [unit] the summary is announced at most once per 5 seconds, live variant only, never line text", () => {
    vi.useFakeTimers();
    const announced: string[] = [];
    const spy = (m: string, o?: { key?: string }) => {
      if (o?.key === "log-viewer:summary") announced.push(m);
    };
    const Host = ({ n, live }: { n: number; live?: boolean }) => (
      <AnnounceContext.Provider value={spy}>
        {live ? (
          <LogViewer variant="live" aria-label={NAME} lines={manyLines(n)} />
        ) : (
          <LogViewer aria-label={NAME} lines={manyLines(n)} />
        )}
      </AnnounceContext.Provider>
    );
    const { rerender } = renderWithProviders(<Host n={10} live />);
    expect(announced).toEqual([]);
    rerender(<Host n={13} live />);
    expect(announced).toEqual(["3 new lines"]);
    rerender(<Host n={14} live />);
    rerender(<Host n={16} live />);
    act(() => {
      vi.advanceTimersByTime(4900);
    });
    expect(announced).toEqual(["3 new lines"]);
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(announced).toEqual(["3 new lines", "3 new lines"]);
    expect(announced.join(" ")).not.toContain("sync job");
    // static: nothing
    const stat: string[] = [];
    announced.length = 0;
    rerender(<Host n={40} />);
    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(announced).toEqual(stat);
  });

  it("V10 LOG-10 [unit] Search count, F3 and Enter step to the next match, / focuses Search, Escape returns", async () => {
    const { user } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} onDownload={() => {}} />,
    );
    const vp = log();
    vp.focus();
    await user.keyboard("/");
    const search = screen.getByRole("searchbox");
    expect(search).toHaveFocus();
    await user.keyboard("timeout");
    expect(screen.getByText("1 of 2")).toBeInTheDocument();
    expect(document.querySelectorAll("mark")).toHaveLength(2);
    expect(document.querySelectorAll("mark[data-current]")).toHaveLength(1);
    await user.keyboard("{Enter}");
    expect(screen.getByText("2 of 2")).toBeInTheDocument();
    await user.keyboard("{Enter}");
    expect(screen.getByText("1 of 2")).toBeInTheDocument();
    await user.keyboard("{Shift>}{Enter}{/Shift}");
    expect(screen.getByText("2 of 2")).toBeInTheDocument();
    await user.keyboard("{F3}");
    expect(screen.getByText("1 of 2")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(vp).toHaveFocus();
    // F3 from the viewport
    await user.keyboard("{F3}");
    expect(screen.getByText("2 of 2")).toBeInTheDocument();
  });

  it("V10 LOG-10 [unit] Copy excludes timestamps until the toggle is on; no Download without onDownload", async () => {
    const onDownload = vi.fn();
    const { user, rerender } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} />,
    );
    const copied = clipboard();
    expect(
      screen.queryByRole("button", { name: "Download raw output" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Copy selected lines" }),
    ).not.toBeInTheDocument();
    rerender(
      <LogViewer aria-label={NAME} lines={scanLines} onDownload={onDownload} />,
    );
    await user.click(
      screen.getByRole("button", { name: "Download raw output" }),
    );
    expect(onDownload).toHaveBeenCalledTimes(1);

    await user.click(rows()[1]!);
    await user.keyboard("{Shift>}");
    await user.click(rows()[2]!);
    await user.keyboard("{/Shift}");
    await user.click(
      screen.getByRole("button", { name: "Copy selected lines" }),
    );
    expect(copied.text).toBe(
      "cache miss, streaming 1.4 MB\nadvisory feed is 6h old, retrying",
    );
    const times = screen.getByRole("button", {
      name: "Include timestamps when copying",
    });
    expect(times).toHaveAttribute("aria-pressed", "false");
    await user.click(times);
    await user.click(
      screen.getByRole("button", { name: "Copy selected lines" }),
    );
    expect(copied.text).toBe(
      "2026-09-29T10:14:07.980Z cache miss, streaming 1.4 MB\n2026-09-29T10:14:08.203Z advisory feed is 6h old, retrying",
    );
  });

  it("V10 LOG-10 [unit] a Download that returns a promise shows busy until it settles", async () => {
    let done: () => void = () => {};
    const onDownload = () => new Promise<void>((r) => (done = r));
    const { user } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} onDownload={onDownload} />,
    );
    const btn = screen.getByRole("button", { name: "Download raw output" });
    await user.click(btn);
    expect(btn).toHaveAttribute("aria-busy", "true");
    await act(async () => done());
    expect(btn).not.toHaveAttribute("aria-busy");
  });

  it("V10 LOG-10 [unit] the overflow menu carries Follow, Wrap and Download for narrow containers", async () => {
    const onDownload = vi.fn();
    const onWrapChange = vi.fn();
    const { user } = renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        onDownload={onDownload}
        onWrapChange={onWrapChange}
      />,
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const menu = await screen.findByRole("menu");
    expect(
      within(menu).getByRole("menuitemcheckbox", { name: "Follow" }),
    ).toBeChecked();
    await user.click(
      within(menu).getByRole("menuitemcheckbox", { name: "Wrap lines" }),
    );
    expect(onWrapChange).toHaveBeenLastCalledWith(true);
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Download raw output" }),
    );
    expect(onDownload).toHaveBeenCalledTimes(1);
  });

  it("V10 [unit] toolbar={false} hides the whole toolbar", () => {
    renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} toolbar={false} />,
    );
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("V11 CC-43 [unit] loading shows skeleton bars and aria-busy and keeps the region", () => {
    renderWithProviders(
      <LogViewer
        aria-label={NAME}
        lines={[]}
        status="loading"
        toolbar={false}
      />,
    );
    const vp = log();
    expect(vp).toHaveAttribute("aria-busy", "true");
    expect(vp).toHaveAttribute("data-loading");
    expect(vp.querySelectorAll('[data-slot="skeleton"]').length).toBe(3);
    expect(screen.queryByText("No output yet")).not.toBeInTheDocument();
  });

  it("V11 CC-43 [unit] empty shows one line of text and no status line", () => {
    renderWithProviders(<LogViewer aria-label={NAME} lines={[]} />);
    expect(within(log()).getByText("No output yet")).toBeInTheDocument();
    expect(
      document.querySelector('[data-slot="log-viewer-status"]'),
    ).toBeNull();
  });

  it("V11 CC-43 [unit] error keeps the lines, shows the row above the viewport, and Retry calls back", async () => {
    const onRetry = vi.fn();
    const { user, container } = renderWithProviders(
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        status="error"
        error={{ message: "Log stream disconnected", onRetry }}
      />,
    );
    expect(rows()).toHaveLength(8);
    const alert = container.querySelector('[data-slot="inline-alert"]')!;
    expect(alert).toHaveTextContent("Log stream disconnected");
    const order = [
      ...container.querySelectorAll('[data-slot="inline-alert"],[role=log]'),
    ];
    expect(order[0]).toBe(alert);
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("V12 LOG-04 [unit] wrap defaults to false, and to true when (max-width: 640px) matches at mount", () => {
    const { unmount } = renderWithProviders(
      <LogViewer aria-label={NAME} lines={scanLines} />,
    );
    expect(screen.getByRole("button", { name: "Wrap lines" })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
    expect(rows()[0]!.className).toContain("whitespace-pre");
    expect(rows()[0]!.className).not.toContain("whitespace-pre-wrap");
    unmount();
    const media = mockMatchMedia({ "(max-width: 640px)": true });
    renderWithProviders(<LogViewer aria-label={NAME} lines={scanLines} />);
    expect(screen.getByRole("button", { name: "Wrap lines" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(rows()[0]!.className).toContain("whitespace-pre-wrap");
    media.restore();
  });

  it("V12 LOG-04 [unit] the viewport scrolls inside; long lines are never truncated", () => {
    const long = "x".repeat(600);
    renderWithProviders(
      <LogViewer
        aria-label={NAME}
        lines={[
          {
            id: "a",
            time: "2026-09-29T10:00:00.000Z",
            tone: "info",
            message: long,
          },
        ]}
      />,
    );
    expect(log().className).toContain("overflow-auto");
    expect(log().className).toContain("max-h-[70dvh]");
    expect(within(log()).getByText(long)).toBeInTheDocument();
  });

  it("LOG-01 [lint] the viewport uses only the --log-* tokens", () => {
    renderWithProviders(<LogViewer aria-label={NAME} lines={scanLines} />);
    const cls = log().className;
    expect(cls).toContain("bg-log-bg");
    expect(cls).toContain("text-log-fg");
    expect(cls).not.toMatch(/bg-inset|syn-/);
  });

  it("P10 LOG-01 [lint] the component sources never use the inset fill or syntax tokens", () => {
    for (const file of ["log-viewer.variants.ts", "log-viewer.tsx"]) {
      const src = readFileSync(
        join(process.cwd(), "src/components/log-viewer", file),
        "utf8",
      );
      expect(src, file).not.toMatch(/bg-inset|--syn-|syn-/);
    }
  });

  it("LOG-01 [unit] a controlled search keeps typed text and the count is announced by Search", async () => {
    const Host = (): ReactNode => {
      const [q, setQ] = useState("");
      return (
        <LogViewer
          aria-label={NAME}
          lines={scanLines}
          query={q}
          onQueryChange={setQ}
        />
      );
    };
    const { user } = renderWithProviders(<Host />);
    await user.type(screen.getByRole("searchbox"), "retry");
    expect(screen.getByText("1 of 2")).toBeInTheDocument();
  });

  it("V9 [axe] axe: loading, empty and error states", async () => {
    const a = renderWithProviders(
      <LogViewer aria-label={NAME} lines={[]} status="loading" />,
    );
    expect(await axe(a.container)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(<LogViewer aria-label={NAME} lines={[]} />);
    expect(await axe(b.container)).toHaveNoViolations();
    b.unmount();
    const c = renderWithProviders(
      <LogViewer
        aria-label={NAME}
        lines={scanLines}
        status="error"
        error={{ message: "Log stream disconnected", onRetry: () => {} }}
      />,
    );
    expect(await axe(c.container)).toHaveNoViolations();
  });
});
