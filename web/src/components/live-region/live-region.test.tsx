import { StrictMode, createRef, useEffect, type ReactNode } from "react";
import { act, render, renderHook, screen } from "@testing-library/react";
import * as Dialog from "@radix-ui/react-dialog";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useAnnounce as useAnnounceHook } from "@/hooks";
import { axe } from "@/test/render";

import { LIVE_REGION_TIMING, LiveRegionProvider, useAnnounce } from "./index";
import type { Announce } from "./index";

let announce: Announce;
function Grab() {
  announce = useAnnounce() as Announce;
  return null;
}

function setup(props: { routeKey?: string; devLog?: boolean } = {}) {
  const view = render(
    <LiveRegionProvider {...props}>
      <Grab />
    </LiveRegionProvider>,
  );
  return view;
}
const polite = () => screen.getByRole("status");
const assertive = () => screen.getByRole("alert");
const tick = (ms: number) => act(() => void vi.advanceTimersByTime(ms));
const say = (m: string, o?: Parameters<Announce>[1]) =>
  act(() => announce(m, o));

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

describe("LiveRegionProvider", () => {
  it("V1 LVR-01 [unit][axe] one status and one alert, empty; nested and sibling providers throw; StrictMode is safe", async () => {
    vi.useRealTimers();
    const { container } = setup();
    expect(polite()).toBeEmptyDOMElement();
    expect(assertive()).toBeEmptyDOMElement();
    expect(await axe(container)).toHaveNoViolations();

    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() =>
      render(
        <LiveRegionProvider>
          <LiveRegionProvider>x</LiveRegionProvider>
        </LiveRegionProvider>,
      ),
    ).toThrow(/already mounted/);
    error.mockRestore();
  });

  it("V1 LVR-01 [unit] an announcement made by a child on mount is delivered", () => {
    function Mounter() {
      const say = useAnnounce();
      useEffect(() => {
        say("Mounted message");
      }, [say]);
      return null;
    }
    render(
      <LiveRegionProvider>
        <Mounter />
      </LiveRegionProvider>,
    );
    tick(LIVE_REGION_TIMING.settleMs + 500);
    expect(polite()).toHaveTextContent("Mounted message");
  });

  it("V1 LVR-01 [unit] a second sibling provider throws in development", () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() =>
      render(
        <>
          <LiveRegionProvider>a</LiveRegionProvider>
          <LiveRegionProvider>b</LiveRegionProvider>
        </>,
      ),
    ).toThrow(/already mounted/);
    error.mockRestore();
  });

  it("V1 LVR-01 [unit] StrictMode double mount renders one pair", () => {
    render(
      <StrictMode>
        <LiveRegionProvider>
          <Grab />
        </LiveRegionProvider>
      </StrictMode>,
    );
    expect(screen.getAllByRole("status")).toHaveLength(1);
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    say("Digest copied");
    tick(100);
    expect(polite()).toHaveTextContent("Digest copied");
  });

  it("V2 LVR-02 [axe][unit] roles, aria-live, aria-atomic; a modal dialog does not hide the regions", () => {
    render(
      <LiveRegionProvider>
        <div data-testid-app="">
          <button type="button">Open</button>
        </div>
        <Dialog.Root defaultOpen>
          <Dialog.Portal>
            <Dialog.Content aria-describedby={undefined}>
              <Dialog.Title>Copy</Dialog.Title>
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      </LiveRegionProvider>,
    );
    for (const [el, live] of [
      [polite(), "polite"],
      [assertive(), "assertive"],
    ] as const) {
      expect(el).toHaveAttribute("aria-live", live);
      expect(el).toHaveAttribute("aria-atomic", "true");
    }
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Open" })).toBeNull();
    expect(polite().closest("[aria-hidden]")).toBeNull();
    expect(assertive().closest("[aria-hidden]")).toBeNull();
  });

  it("V3 LVR-03 [unit] visually hidden by clipping, never display none or aria-hidden", () => {
    setup();
    for (const el of [polite(), assertive()]) {
      expect(el).toHaveStyle({
        position: "absolute",
        width: "1px",
        height: "1px",
        overflow: "hidden",
        whiteSpace: "nowrap",
      });
      expect(el.style.clip).toMatch(/rect\(0(px)?, 0(px)?, 0(px)?, 0(px)?\)/);
      expect(el).not.toHaveStyle({ display: "none" });
      expect(el).not.toHaveStyle({ visibility: "hidden" });
      expect(el).not.toHaveStyle({ opacity: "0" });
      expect(el.style.left).toBe("");
      expect(el).not.toHaveAttribute("hidden");
      expect(el).not.toHaveAttribute("aria-hidden");
    }
    const wrapper = polite().parentElement!;
    expect(wrapper).toHaveAttribute("data-slot", "live-region");
    expect(wrapper).not.toHaveAttribute("aria-hidden");
    expect(wrapper).not.toHaveAttribute("hidden");
  });

  it("V4 LVR-04 [unit] clears, then sets at 100ms with text nodes only; markup is rejected; the same text re-announces after the window", () => {
    setup();
    polite().textContent = "old";
    say("Digest copied");
    tick(0);
    expect(polite()).toBeEmptyDOMElement();
    tick(99);
    expect(polite()).toBeEmptyDOMElement();
    tick(1);
    expect(polite()).toHaveTextContent("Digest copied");
    expect([...polite().childNodes].every((n) => n.nodeType === 3)).toBe(true);

    vi.spyOn(console, "warn").mockImplementation(() => {});
    say("<b>bold</b>");
    tick(1000);
    expect(polite().querySelector("b")).toBeNull();
    expect(polite()).toHaveTextContent("Digest copied");

    say("Digest copied");
    tick(0);
    expect(polite()).toBeEmptyDOMElement();
    tick(100);
    expect(polite()).toHaveTextContent("Digest copied");
  });

  it("V5 LVR-05 [unit] writes are 500ms apart and ordered; depth drops the oldest; same key replaces in place", () => {
    setup();
    say("One");
    say("Two");
    say("Three");
    tick(100);
    expect(polite()).toHaveTextContent("One");
    tick(399);
    expect(polite()).toHaveTextContent("One");
    tick(101);
    expect(polite()).toHaveTextContent("Two");
    tick(399);
    expect(polite()).toHaveTextContent("Two");
    tick(101);
    expect(polite()).toHaveTextContent("Three");
    tick(LIVE_REGION_TIMING.clearMs);

    // one in flight, then five pending: the seventh call drops the oldest pending
    for (let i = 1; i <= 7; i++) say(`Message ${i}`);
    const seen: string[] = [];
    for (let i = 0; i < 40; i++) {
      tick(100);
      const t = polite().textContent;
      if (t && seen[seen.length - 1] !== t) seen.push(t);
    }
    expect(seen).toEqual([
      "Message 1",
      "Message 3",
      "Message 4",
      "Message 5",
      "Message 6",
      "Message 7",
    ]);
  });

  it("V5 LVR-05 [unit] a fourth pending assertive message drops the oldest; a same key replaces in place", () => {
    setup();
    const a = (m: string, key?: string) =>
      say(m, { politeness: "assertive", key });
    a("A1");
    for (let i = 2; i <= 5; i++) a(`A${i}`);
    const seen: string[] = [];
    for (let i = 0; i < 60; i++) {
      tick(100);
      const t = assertive().textContent;
      if (t && seen[seen.length - 1] !== t) seen.push(t);
    }
    expect(seen).toEqual(["A1", "A3", "A4", "A5"]);

    tick(6000);
    say("First");
    say("Count 1", { key: "k" });
    say("Second");
    say("Count 2", { key: "k" });
    const order: string[] = [];
    for (let i = 0; i < 60; i++) {
      tick(100);
      const t = polite().textContent;
      if (t && order[order.length - 1] !== t) order.push(t);
    }
    expect(order).toEqual(["First", "Count 2", "Second"]);
  });

  it("V6 LVR-06 [unit] identical text inside 1000ms is written once; per region", () => {
    setup();
    const writes: string[] = [];
    const orig = Object.getOwnPropertyDescriptor(
      Node.prototype,
      "textContent",
    )!;
    Object.defineProperty(polite(), "textContent", {
      configurable: true,
      get: () => orig.get!.call(polite()),
      set: (v: string) => {
        if (v) writes.push(v);
        orig.set!.call(polite(), v);
      },
    });
    say("Digest copied");
    tick(150);
    say("Digest copied");
    tick(150);
    say("Digest copied");
    tick(1500);
    expect(writes).toEqual(["Digest copied"]);
    tick(0);
    say("Digest copied");
    tick(1000);
    expect(writes).toEqual(["Digest copied", "Digest copied"]);

    say("Same", { politeness: "assertive" });
    say("Same");
    tick(200);
    expect(assertive()).toHaveTextContent("Same");
    expect(polite()).toHaveTextContent("Same");
  });

  it("V7 LVR-07 [unit][axe] polite by default; assertive writes 1000ms apart and never touch the polite region", () => {
    setup();
    say("Polite one");
    tick(100);
    expect(assertive()).toBeEmptyDOMElement();
    say("Bad one", { politeness: "assertive" });
    say("Bad two", { politeness: "assertive" });
    tick(100);
    expect(assertive()).toHaveTextContent("Bad one");
    expect(polite()).toHaveTextContent("Polite one");
    tick(899);
    expect(assertive()).toHaveTextContent("Bad one");
    tick(101);
    expect(assertive()).toHaveTextContent("Bad two");
    expect(polite()).toHaveTextContent("Polite one");
  });

  it("V8 LVR-08 [unit] the announcer takes plain strings and writes exactly what it is given", () => {
    setup();
    say("Digest copied");
    tick(100);
    expect(polite().textContent).toBe("Digest copied");
  });

  it("V9 LVR-09 [unit] text is emptied 5000ms after its write; routeKey flushes polite, keeps assertive, not on first mount", () => {
    const { rerender } = setup({ routeKey: "/a" });
    say("Digest copied");
    tick(100);
    tick(4999);
    expect(polite()).toHaveTextContent("Digest copied");
    tick(1);
    expect(polite()).toBeEmptyDOMElement();

    say("P1");
    say("P2");
    say("P3");
    say("A1", { politeness: "assertive" });
    say("A2", { politeness: "assertive" });
    tick(100);
    expect(polite()).toHaveTextContent("P1");
    rerender(
      <LiveRegionProvider routeKey="/b">
        <Grab />
      </LiveRegionProvider>,
    );
    tick(3000);
    expect(polite()).toHaveTextContent("P1");
    expect(assertive()).toHaveTextContent("A2");
  });

  it("V9 LVR-09 [unit] the first render does not flush", () => {
    setup({ routeKey: "/a" });
    say("P1");
    say("P2");
    tick(700);
    expect(polite()).toHaveTextContent("P2");
  });

  it("V10 LVR-10 [unit] three counts with one key produce one announcement of the final count", () => {
    setup();
    const history: string[] = [];
    for (const n of [9, 14, 42])
      say(`${n} versions`, { key: "toolbar:result-count" });
    for (let i = 0; i < 30; i++) {
      tick(100);
      const t = polite().textContent;
      if (t && history[history.length - 1] !== t) history.push(t);
    }
    expect(history).toEqual(["42 versions"]);
  });

  it("V11 LVR-11 [unit] 120 characters pass; 121, empty, whitespace and markup are rejected and warned", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    setup();
    say("a".repeat(120));
    tick(100);
    expect(polite().textContent).toHaveLength(120);
    expect(warn).not.toHaveBeenCalled();
    tick(6000);
    for (const bad of ["b".repeat(121), "", "   ", "<b>x</b>"]) {
      say(bad);
      tick(700);
    }
    expect(warn).toHaveBeenCalledTimes(4);
    expect(polite()).toBeEmptyDOMElement();
    say("Version a<3 is fine".replace("<", " < "));
    tick(100);
    expect(polite()).toHaveTextContent("Version a < 3 is fine");
  });

  it("V12 LVR-12 [unit] a mount-time announce is queued until the provider is ready; an event-handler announce works", () => {
    function Early() {
      const a = useAnnounce() as Announce;
      useEffect(() => a("Too early"), [a]);
      return <button onClick={() => a("Digest copied")}>Copy</button>;
    }
    render(
      <LiveRegionProvider>
        <Early />
      </LiveRegionProvider>,
    );
    tick(1000);
    expect(polite()).toHaveTextContent("Too early");
    tick(LIVE_REGION_TIMING.clearMs + LIVE_REGION_TIMING.gapMs);
    act(() => screen.getByRole("button", { name: "Copy" }).click());
    tick(100);
    expect(polite()).toHaveTextContent("Digest copied");
  });

  it("V12 LVR-12 [axe] no violations with text in both regions", async () => {
    vi.useRealTimers();
    const { container } = setup();
    act(() => announce("Digest copied"));
    act(() => announce("Token creation failed.", { politeness: "assertive" }));
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V12 LVR-12 [unit] the dev log lists announcements and rejections", () => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
    const { container } = setup({ devLog: true });
    say("Digest copied");
    say("");
    tick(100);
    const log = container.querySelector('[data-slot="live-region-log"]')!;
    expect(log).toHaveAttribute("aria-hidden", "true");
    expect(log).toHaveTextContent("Digest copied");
    expect(log).toHaveTextContent("rejected");
  });

  it("V13 CC-63 [unit] useAnnounce outside the provider throws in development and no-ops in production", () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => renderHook(() => useAnnounce())).toThrow(/LiveRegionProvider/);
    vi.stubEnv("DEV", false);
    const { result } = renderHook(() => useAnnounceHook());
    expect(() => result.current("Digest copied")).not.toThrow();
    error.mockRestore();
  });

  it("V13 CC-41 [unit] announce keeps a stable identity across rerenders", () => {
    const seen: Announce[] = [];
    function Spy({ n }: { n: number }) {
      seen.push(useAnnounce() as Announce);
      return <>{n}</>;
    }
    const wrap = (n: number): ReactNode => (
      <LiveRegionProvider>
        <Spy n={n} />
      </LiveRegionProvider>
    );
    const { rerender } = render(wrap(1));
    rerender(wrap(2));
    expect(new Set(seen).size).toBe(1);
  });

  it("V14 CC-12 [unit] ref reaches the wrapper div", () => {
    const ref = createRef<HTMLDivElement>();
    render(
      <LiveRegionProvider ref={ref}>
        <Grab />
      </LiveRegionProvider>,
    );
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toHaveAttribute("data-slot", "live-region");
    expect(ref.current).toContainElement(polite());
  });

  it("V15 CC-45 [unit] unmount clears timers and logs no console.error", () => {
    const error = vi.spyOn(console, "error");
    const { unmount } = setup();
    say("Digest copied");
    unmount();
    expect(vi.getTimerCount()).toBe(0);
    tick(10000);
    expect(error).not.toHaveBeenCalled();
  });
});
