import fs from "node:fs";
import path from "node:path";
import { Component, createRef, useRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";

import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
  OverlayRefusalError,
} from "../overlay-stack";
import {
  AnchoredOverlay,
  AnchoredOverlayAnchor,
  AnchoredOverlayBody,
  AnchoredOverlayClose,
  AnchoredOverlayContent,
  AnchoredOverlayFooter,
  AnchoredOverlayHeader,
  AnchoredOverlayLevels,
  AnchoredOverlayList,
  AnchoredOverlayTitle,
  AnchoredOverlayTrigger,
  anchoredCloseBehavior,
  useAnchoredOverlay,
  useAnchoredSheetLevels,
  useAnchoredSurface,
  type AnchoredOverlayProps,
  type AnchoredOwner,
} from "./index";
import {
  capHeight,
  chooseSide,
  resolvePlacement,
} from "./anchored-overlay.placement";

// Radix portals and axe are slow under a loaded full run.
vi.setConfig({ testTimeout: 15000 });

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(async () => {
  // Unmount first, then let the overlay-stack's deferred focus restore (setTimeout 0) fire inside this test.
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 10));
  // mockResizeObserver().restore() unstubs the global the setup file installed.
  if (typeof ResizeObserver === "undefined") {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  }
  // V26 [CC-45]: nothing is logged; a case that expects a throw clears the spy itself.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  vi.restoreAllMocks();
  document.documentElement.removeAttribute("style");
});

// ---- fixtures ---------------------------------------------------------------

type FixtureProps = Partial<Omit<AnchoredOverlayProps, "children">> & {
  role?: "dialog" | "listbox" | "menu" | "navigation";
  items?: number;
  after?: boolean;
};

function CloseButtons() {
  const { close } = useAnchoredOverlay();
  return (
    <>
      <button type="button" onClick={() => close("select")}>
        Choose
      </button>
      <button type="button" onClick={() => close("scroll")}>
        Scroll close
      </button>
    </>
  );
}

// Outside the surface, inside the root: closes with a reason without a Radix outside press.
function OutsideControl() {
  const { close, side } = useAnchoredOverlay();
  return (
    <>
      <button type="button" onClick={() => close("scroll")}>
        Outside close
      </button>
      <output>{side ?? "unplaced"}</output>
    </>
  );
}

function Fixture({ role = "dialog", items = 3, after, ...root }: FixtureProps) {
  return (
    <>
      <button type="button">Before</button>
      <AnchoredOverlay owner="popover" {...root}>
        <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role={role} aria-label="Actions menu">
          {role === "dialog" ? (
            <AnchoredOverlayHeader>
              <AnchoredOverlayTitle>Actions</AnchoredOverlayTitle>
            </AnchoredOverlayHeader>
          ) : null}
          <AnchoredOverlayBody>
            {role === "dialog" ? <CloseButtons /> : null}
            {Array.from({ length: items }, (_, i) => (
              <button
                key={i}
                type="button"
                role={
                  role === "listbox"
                    ? "option"
                    : role === "menu"
                      ? "menuitem"
                      : undefined
                }
                aria-selected={role === "listbox" ? i === 1 : undefined}
                tabIndex={-1}
              >
                {`Item ${i + 1}`}
              </button>
            ))}
          </AnchoredOverlayBody>
          {role === "dialog" ? (
            <AnchoredOverlayFooter>
              <AnchoredOverlayClose>Cancel</AnchoredOverlayClose>
            </AnchoredOverlayFooter>
          ) : null}
        </AnchoredOverlayContent>
        <OutsideControl />
      </AnchoredOverlay>
      {after ? <button type="button">After</button> : null}
    </>
  );
}

const trigger = () => screen.getByRole("button", { name: "Actions" });
const surface = () =>
  document.querySelector<HTMLElement>('[data-slot="anchored-overlay-content"]');
const surfaceNow = () => {
  const el = surface();
  if (!el) throw new Error("surface not open");
  return el;
};
const rect = (top: number, left: number, w: number, h: number) =>
  ({
    top,
    left,
    width: w,
    height: h,
    right: left + w,
    bottom: top + h,
    x: left,
    y: top,
    toJSON: () => ({}),
  }) as DOMRect;
const stubRect = (el: Element, r: DOMRect) =>
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue(r);
const flushFrame = () =>
  act(
    () =>
      new Promise<void>((resolve) => requestAnimationFrame(() => resolve())),
  );

async function openIt(user: ReturnType<typeof renderWithProviders>["user"]) {
  await user.click(trigger());
  await waitFor(() => expect(surface()).not.toBeNull());
  await waitFor(() => expect(surfaceNow().style.visibility).toBe(""));
}

class Catch extends Component<
  { children: ReactNode },
  { error: Error | null }
> {
  override state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  override render() {
    return this.state.error ? (
      <p role="alert">{this.state.error.message}</p>
    ) : (
      this.props.children
    );
  }
}

// ---- V1 to V3 ---------------------------------------------------------------

describe("AnchoredOverlay closed and portal", () => {
  it("V1 ANO-22 [axe]: closed renders nothing in the overlay root and the trigger says aria-expanded false", async () => {
    const { container } = renderWithProviders(<Fixture />);
    expect(surface()).toBeNull();
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    expect(trigger()).toHaveAttribute("data-state", "closed");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V2 ANO-01 [unit]: the surface is in the overlay root, not under the trigger's overflow-hidden card", async () => {
    const { container, user } = renderWithProviders(
      <div style={{ overflow: "hidden" }}>
        <Fixture />
      </div>,
    );
    await openIt(user);
    expect(container.contains(surfaceNow())).toBe(false);
    const root = document.querySelector("[data-overlay-root]");
    expect(root?.contains(surfaceNow())).toBe(true);
    expect(
      surfaceNow().closest("[data-radix-popper-content-wrapper]")
        ?.parentElement,
    ).toBe(root);
  });

  it("V3 ANO-02 [unit]: side bottom by default, align start, end and center honored", async () => {
    for (const align of ["start", "end", "center"] as const) {
      const { user, unmount } = renderWithProviders(<Fixture align={align} />);
      await openIt(user);
      expect(surfaceNow()).toHaveAttribute("data-side", "bottom");
      expect(surfaceNow()).toHaveAttribute("data-align", align);
      unmount();
    }
  });

  it("V3 ANO-02 [unit]: sideOffset is read from --overlay-offset, not a literal", async () => {
    const triggerRef = createRef<HTMLButtonElement>();
    document.documentElement.style.setProperty("--overlay-offset", "6px");
    document.documentElement.style.setProperty("--overlay-margin", "10px");
    const { result } = renderHook(() =>
      useAnchoredSurface({ owner: "popover", open: true, triggerRef }),
    );
    await waitFor(() => expect(result.current.sideOffset).toBe(6));
    expect(result.current.collisionPadding).toBe(10);
    expect(result.current.side).toBe("bottom");
    expect(result.current.avoidCollisions).toBe(true);
    expect(result.current.updatePositionStrategy).toBe("optimized");
  });
});

// ---- V4 to V6 ---------------------------------------------------------------

describe("placement rules", () => {
  it.each([
    { below: 150, above: 400, natural: null, flipMin: 200, side: "top" },
    { below: 150, above: 100, natural: null, flipMin: 200, side: "bottom" },
    { below: 250, above: 900, natural: null, flipMin: 200, side: "bottom" },
    { below: 60, above: 300, natural: 80, flipMin: 200, side: "top" },
    { below: 90, above: 300, natural: 80, flipMin: 200, side: "bottom" },
    { below: 199, above: 200, natural: 500, flipMin: 200, side: "top" },
    { below: 200, above: 900, natural: 500, flipMin: 200, side: "bottom" },
  ])(
    "V4 ANO-03 [unit]: below $below above $above natural $natural gives $side",
    (row) => {
      expect(chooseSide(row)).toBe(row.side);
    },
  );

  it("V4 ANO-03 [unit]: the decision is re-evaluated on every call (pure, no memory)", () => {
    const input = { below: 150, above: 400, natural: null, flipMin: 200 };
    expect(chooseSide(input)).toBe("top");
    expect(chooseSide({ ...input, below: 300 })).toBe("bottom");
    expect(chooseSide(input)).toBe("top");
  });

  it("V4 ANO-03 [unit]: a top preference stays on top and flips to bottom only when it does not fit", () => {
    const fits = { below: 900, above: 400, natural: null, flipMin: 200 };
    expect(chooseSide(fits, "top")).toBe("top");
    expect(chooseSide({ ...fits, above: 150 }, "top")).toBe("bottom");
    expect(chooseSide({ ...fits, above: 150, below: 100 }, "top")).toBe("top");
  });

  it("V5 ANO-04 ANO-05 [unit]: height is the space on the chosen side less the margin, floor 120", () => {
    expect(capHeight(500, 8, 120)).toBe(492);
    expect(capHeight(130, 8, 120)).toBe(122);
    expect(capHeight(100, 8, 120)).toBe(120);
    const tokens = { margin: 8, minH: 120 };
    const p = resolvePlacement(
      { below: 150, above: 900, natural: 700, flipMin: 200 },
      tokens,
    );
    expect(p).toEqual({ side: "top", maxHeight: 892, coversTrigger: false });
    const squeezed = resolvePlacement(
      { below: 150, above: 150, natural: 700, flipMin: 200 },
      tokens,
    );
    expect(squeezed.side).toBe("bottom");
    expect(squeezed.maxHeight).toBe(142);
  });

  it("V5 ANO-05 [unit]: neither side offers the floor, so the surface may cover its trigger", () => {
    const p = resolvePlacement(
      { below: 60, above: 80, natural: 700, flipMin: 200 },
      { margin: 8, minH: 120 },
    );
    expect(p.coversTrigger).toBe(true);
    expect(p.maxHeight).toBe(120);
  });

  it("V6 ANO-06 [unit]: matchTriggerWidth sets min-width from the trigger, never width; defaults per owner", async () => {
    const outcomes: Record<string, boolean> = {};
    for (const owner of ["select", "combobox", "popover", "menu"] as const) {
      const { user, unmount } = renderWithProviders(<Fixture owner={owner} />);
      const spy = vi
        .spyOn(HTMLButtonElement.prototype, "getBoundingClientRect")
        .mockReturnValue(rect(100, 20, 120, 32));
      await openIt(user);
      const el = surfaceNow();
      outcomes[owner] =
        el.style.getPropertyValue("--x-anchored-overlay-min-w") === "120px";
      expect(el.style.width).toBe("");
      expect(el.className).not.toMatch(/(^|\s)w-/);
      expect(el.className.includes("min-w-(--x-anchored-overlay-min-w)")).toBe(
        outcomes[owner],
      );
      spy.mockRestore();
      unmount();
    }
    expect(outcomes).toEqual({
      select: true,
      combobox: true,
      popover: false,
      menu: false,
    });
    const wide = renderWithProviders(<Fixture matchTriggerWidth />);
    vi.spyOn(
      HTMLButtonElement.prototype,
      "getBoundingClientRect",
    ).mockReturnValue(rect(100, 20, 2000, 32));
    await openIt(wide.user);
    const max = surfaceNow().style.getPropertyValue(
      "--x-anchored-overlay-max-w",
    );
    expect(parseFloat(max)).toBe(window.innerWidth - 16);
  });
});

// ---- V7 scope ---------------------------------------------------------------

describe("scope copy (G-89, E-04)", () => {
  it("V7 ANO-07 G-89 [unit]: each attribute comes from the trigger's nearest ancestor, independently", async () => {
    const { user } = renderWithProviders(
      <div data-theme="light" data-contrast="more">
        <div data-theme="dark" data-density="compact">
          <Fixture />
        </div>
      </div>,
    );
    await openIt(user);
    expect(surfaceNow()).toHaveAttribute("data-theme", "dark");
    expect(surfaceNow()).toHaveAttribute("data-density", "compact");
    expect(surfaceNow()).toHaveAttribute("data-contrast", "more");
  });

  it("V7 ANO-07 [unit]: none found writes nothing, and an ancestor change while open is followed", async () => {
    const { user, container } = renderWithProviders(
      <div data-testid-scope="">
        <Fixture />
      </div>,
    );
    await openIt(user);
    expect(surfaceNow()).not.toHaveAttribute("data-theme");
    expect(surfaceNow()).not.toHaveAttribute("data-density");
    const scope = container.querySelector("[data-testid-scope]") as HTMLElement;
    act(() => scope.setAttribute("data-theme", "dark"));
    await waitFor(() =>
      expect(surfaceNow()).toHaveAttribute("data-theme", "dark"),
    );
    act(() => scope.setAttribute("data-theme", "light"));
    await waitFor(() =>
      expect(surfaceNow()).toHaveAttribute("data-theme", "light"),
    );
  });
});

// ---- V8 follow --------------------------------------------------------------

describe("following the trigger", () => {
  it("V8 ANO-08 [unit]: ancestor scroll, resize and observed size changes schedule one update per frame", async () => {
    const ro = mockResizeObserver();
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    await flushFrame();
    const raf = vi.spyOn(window, "requestAnimationFrame");
    const frames = async (fire: () => void) => {
      raf.mockClear();
      act(fire);
      const n = raf.mock.calls.length;
      await flushFrame();
      return n;
    };
    const scrollOnce = await frames(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    expect(scrollOnce).toBeGreaterThanOrEqual(1);
    // three events in one frame cost the same as one
    expect(
      await frames(() => {
        window.dispatchEvent(new Event("scroll"));
        window.dispatchEvent(new Event("scroll"));
        window.dispatchEvent(new Event("scroll"));
      }),
    ).toBe(scrollOnce);
    expect(
      await frames(() => {
        window.dispatchEvent(new Event("resize"));
      }),
    ).toBeGreaterThanOrEqual(1);
    const observed = await frames(() => {
      ro.fire(trigger(), { width: 90 });
      ro.fire(surfaceNow(), { width: 90 });
    });
    expect(observed).toBeGreaterThanOrEqual(1);
    // a scroll that starts inside the surface does not schedule an update
    const inside = await frames(() => {
      fireEvent.scroll(screen.getByRole("button", { name: "Item 1" }));
    });
    expect(inside).toBeLessThan(scrollOnce);
    ro.restore();
  });

  it("V8 ANO-08 [unit]: a moved trigger flips the surface within the frame and back", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    const spy = stubRect(trigger(), rect(720, 20, 80, 32));
    act(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    await waitFor(() =>
      expect(screen.getByText(/^(top|bottom|unplaced)$/)).toHaveTextContent(
        "top",
      ),
    );
    spy.mockReturnValue(rect(100, 20, 80, 32));
    act(() => {
      window.dispatchEvent(new Event("scroll"));
    });
    await waitFor(() =>
      expect(screen.getByText(/^(top|bottom|unplaced)$/)).toHaveTextContent(
        "bottom",
      ),
    );
  });
});

// ---- V9 to V11 close and focus ----------------------------------------------

describe("closing", () => {
  it("V9 ANO-09 OVS-08 [keyboard]: Escape closes; outside pointerdown closes", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(surface()).toBeNull());
    await openIt(user);
    await user.click(screen.getByRole("button", { name: "Before" }));
    await waitFor(() => expect(surface()).toBeNull());
  });

  it("V9 ANO-09 [keyboard]: a drag that starts inside and ends outside does not close", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    fireEvent.pointerDown(screen.getByRole("button", { name: "Item 1" }));
    fireEvent.pointerUp(document.body);
    fireEvent.click(document.body);
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(surface()).not.toBeNull();
  });

  it("V9 ANO-09 [keyboard]: pressing the open trigger closes and does not reopen in the same gesture", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Fixture onOpenChange={onOpenChange} />,
    );
    await openIt(user);
    onOpenChange.mockClear();
    await user.click(trigger());
    await waitFor(() => expect(surface()).toBeNull());
    expect(onOpenChange.mock.calls).toEqual([[false]]);
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
  });

  it("V10 ANO-10 [keyboard]: Escape and select return focus to the trigger", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    screen.getByRole("button", { name: "Item 1" }).focus();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(trigger()).toHaveFocus());
    await openIt(user);
    await user.click(screen.getByRole("button", { name: "Choose" }));
    await waitFor(() => expect(surface()).toBeNull());
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V10 ANO-10 [keyboard]: an outside press leaves focus where the press landed", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    const other = screen.getByRole("button", { name: "Before" });
    await user.click(other);
    await waitFor(() => expect(surface()).toBeNull());
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(other).toHaveFocus();
  });

  it("V10 ANO-10 [keyboard]: Tab continues to the next tabbable after the trigger (menu owner)", async () => {
    const { user } = renderWithProviders(
      <Fixture owner="menu" role="menu" after />,
    );
    await openIt(user);
    screen.getByRole("menuitem", { name: "Item 1" }).focus();
    await user.tab();
    await waitFor(() => expect(surface()).toBeNull());
    expect(screen.getByRole("button", { name: "Outside close" })).toHaveFocus();
  });

  it("V10 ANO-10 [keyboard]: scroll and resize move focus only when it was inside the surface", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    // focus inside the surface: it goes back to the trigger through the overlay's fallback chain
    await user.click(screen.getByRole("button", { name: "Scroll close" }));
    await waitFor(() => expect(surface()).toBeNull());
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V10 ANO-10 [keyboard]: scroll, resize and detach return focus only when it was inside the surface", () => {
    const outside = document.createElement("button");
    const surfaceEl = document.createElement("div");
    const inner = document.createElement("button");
    surfaceEl.append(inner);
    document.body.append(outside, surfaceEl);
    const triggerRef = { current: outside };
    const restore = vi.fn((event: Event) => event.preventDefault());
    const { result } = renderHook(() =>
      useAnchoredSurface({
        owner: "popover",
        open: true,
        triggerRef,
        restoreFocus: restore,
      }),
    );
    act(() => result.current.ref(surfaceEl));
    for (const reason of ["scroll", "resize", "detached", "route"] as const) {
      restore.mockClear();
      act(() => outside.focus());
      act(() => result.current.close(reason));
      const away = new Event("focus", { cancelable: true });
      result.current.onCloseAutoFocus(away);
      expect(restore, `${reason} outside`).not.toHaveBeenCalled();
      expect(away.defaultPrevented).toBe(true);
      act(() => inner.focus());
      act(() => result.current.close(reason));
      const back = new Event("focus", { cancelable: true });
      result.current.onCloseAutoFocus(back);
      expect(restore, `${reason} inside`).toHaveBeenCalledTimes(1);
    }
    for (const reason of ["escape", "select", "programmatic"] as const) {
      restore.mockClear();
      act(() => outside.focus());
      act(() => result.current.close(reason));
      result.current.onCloseAutoFocus(new Event("focus", { cancelable: true }));
      expect(restore, reason).toHaveBeenCalledTimes(1);
    }
    for (const reason of ["outside-press", "tab"] as const) {
      restore.mockClear();
      act(() => inner.focus());
      act(() => result.current.close(reason));
      result.current.onCloseAutoFocus(new Event("focus", { cancelable: true }));
      expect(restore, reason).not.toHaveBeenCalled();
    }
    outside.remove();
    surfaceEl.remove();
  });
});

describe("close table", () => {
  it.each(Object.entries(anchoredCloseBehavior))(
    "V11 close table [keyboard]: %s row",
    (owner, row) => {
      expect([
        "close-and-move",
        "close-no-commit",
        "move-inside",
        "focus-leaving-closes",
        "not-applicable",
        "trapped",
      ]).toContain(row.tab);
      expect(["reposition", "close", "locked"]).toContain(row.ancestorScroll);
      expect(["reposition", "close", "close-if-crossing-480"]).toContain(
        row.windowResize,
      );
      expect(owner.length).toBeGreaterThan(0);
    },
  );

  it("V11 close table [keyboard]: the rows are exactly the contract's", () => {
    expect(anchoredCloseBehavior.menu).toEqual({
      tab: "close-and-move",
      ancestorScroll: "reposition",
      windowResize: "reposition",
    });
    expect(anchoredCloseBehavior.select).toEqual({
      tab: "close-no-commit",
      ancestorScroll: "close",
      windowResize: "close",
    });
    expect(anchoredCloseBehavior.combobox).toEqual({
      tab: "close-no-commit",
      ancestorScroll: "reposition",
      windowResize: "reposition",
    });
    expect(anchoredCloseBehavior.datetime).toEqual({
      tab: "move-inside",
      ancestorScroll: "reposition",
      windowResize: "reposition",
    });
    expect(anchoredCloseBehavior.popover).toEqual({
      tab: "focus-leaving-closes",
      ancestorScroll: "reposition",
      windowResize: "reposition",
    });
    expect(anchoredCloseBehavior.flyout.tab).toBe("focus-leaving-closes");
    expect(anchoredCloseBehavior.tooltip.tab).toBe("not-applicable");
    expect(anchoredCloseBehavior.sheet).toEqual({
      tab: "trapped",
      ancestorScroll: "locked",
      windowResize: "close-if-crossing-480",
    });
  });

  it.each([
    ["select", "scroll", true],
    ["select", "resize", true],
    ["menu", "scroll", false],
    ["menu", "resize", false],
    ["combobox", "scroll", false],
    ["combobox", "resize", false],
    ["datetime", "scroll", false],
    ["popover", "resize", false],
    ["flyout", "scroll", false],
  ] as const)(
    "V11 close table [keyboard]: %s on window %s closes: %s",
    async (owner, kind, closes) => {
      const { user } = renderWithProviders(<Fixture owner={owner} />);
      await openIt(user);
      act(() => {
        if (kind === "scroll") document.dispatchEvent(new Event("scroll"));
        else window.dispatchEvent(new Event("resize"));
      });
      if (closes) await waitFor(() => expect(surface()).toBeNull());
      else {
        await flushFrame();
        expect(surface()).not.toBeNull();
      }
    },
  );

  it.each([
    ["menu", true],
    ["select", true],
    ["combobox", true],
    ["datetime", false],
    ["popover", false],
  ] as const)(
    "V11 close table [keyboard]: %s Tab from the trigger closes: %s",
    async (owner, closes) => {
      const { user } = renderWithProviders(<Fixture owner={owner} after />);
      await openIt(user);
      trigger().focus();
      await user.tab();
      if (closes) await waitFor(() => expect(surface()).toBeNull());
      else expect(surface()).not.toBeNull();
    },
  );

  it("V11 close table [keyboard]: popover and flyout close when focus leaves", async () => {
    for (const owner of ["popover", "flyout"] as const) {
      const { user, unmount } = renderWithProviders(
        <Fixture owner={owner} after />,
      );
      await openIt(user);
      screen.getByRole("button", { name: "Item 1" }).focus();
      act(() => screen.getByRole("button", { name: "After" }).focus());
      await waitFor(() => expect(surface()).toBeNull());
      unmount();
    }
  });
});

// ---- V12 sheet --------------------------------------------------------------

describe("sheet presentation", () => {
  const sheetOwners: AnchoredOwner[] = [
    "select",
    "combobox",
    "datetime",
    "popover",
  ];

  function SheetFixture({
    owner,
    itemCount,
  }: {
    owner: AnchoredOwner;
    itemCount?: number;
  }) {
    return (
      <main>
        <h1>Registry</h1>
        <AnchoredOverlay
          owner={owner}
          itemCount={itemCount}
          presentation="sheet"
        >
          <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
          <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
            <AnchoredOverlayHeader>
              <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
            </AnchoredOverlayHeader>
            <AnchoredOverlayBody>
              <button type="button">npm</button>
            </AnchoredOverlayBody>
            <AnchoredOverlayFooter>
              <AnchoredOverlayClose>Cancel</AnchoredOverlayClose>
            </AnchoredOverlayFooter>
          </AnchoredOverlayContent>
        </AnchoredOverlay>
      </main>
    );
  }

  it.each(sheetOwners)(
    "V12 ANO-12 [unit]: %s becomes a modal bottom sheet",
    async (owner) => {
      const { user } = renderWithProviders(<SheetFixture owner={owner} />);
      await user.click(trigger());
      const sheet = await screen.findByRole("dialog", { name: "Ecosystem" });
      expect(sheet).toHaveAttribute("aria-modal", "true");
      expect(sheet.className).toContain("rounded-t-sheet");
      expect((sheet as HTMLElement).style.getPropertyValue("--control-h")).toBe(
        "var(--target-touch)",
      );
      expect(document.querySelector("main")?.closest("[inert]")).not.toBeNull();
      expect(
        document.querySelector("[data-radix-popper-content-wrapper]"),
      ).toBeNull();
      expect(
        document.querySelector('[data-slot="modal-layer-scrim"]'),
      ).not.toBeNull();
      expect(document.documentElement.style.overflow).toBe("hidden");
    },
  );

  it("V12 ANO-12 [unit]: menu adapts above 4 items only; tooltip and flyout never", async () => {
    const five = renderWithProviders(
      <SheetFixture owner="menu" itemCount={5} />,
    );
    await five.user.click(trigger());
    expect(await screen.findByRole("dialog")).toHaveAttribute(
      "aria-modal",
      "true",
    );
    five.unmount();
    const four = renderWithProviders(
      <SheetFixture owner="menu" itemCount={4} />,
    );
    await four.user.click(trigger());
    await waitFor(() => expect(surface()).not.toBeNull());
    expect(surface()).not.toHaveAttribute("aria-modal");
    four.unmount();
    for (const owner of ["tooltip", "flyout"] as const) {
      const r = renderWithProviders(<SheetFixture owner={owner} />);
      await r.user.click(trigger());
      await waitFor(() => expect(surface()).not.toBeNull());
      expect(
        document.querySelector('[data-slot="modal-layer-content"]'),
      ).toBeNull();
      r.unmount();
    }
  });

  it("V12 ANO-13 [keyboard]: closes on scrim press, Escape and Cancel; a swipe does not close", async () => {
    const { user } = renderWithProviders(<SheetFixture owner="popover" />);
    await user.click(trigger());
    const sheet = await screen.findByRole("dialog");
    fireEvent.touchStart(sheet, { touches: [{ clientX: 10, clientY: 10 }] });
    fireEvent.touchMove(sheet, { touches: [{ clientX: 10, clientY: 400 }] });
    fireEvent.touchEnd(sheet);
    fireEvent.pointerMove(sheet, { clientY: 400 });
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(screen.queryByRole("dialog")).not.toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(trigger());
    await user.click(await screen.findByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(trigger());
    await screen.findByRole("dialog");
    // A press is pointerdown, pointerup and click: the layer dismisses on the click that completes it.
    const scrim = document.querySelector(
      '[data-slot="modal-layer-scrim"]',
    ) as HTMLElement;
    fireEvent.pointerDown(scrim);
    fireEvent.pointerUp(scrim);
    fireEvent.click(scrim);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V12 ANO-14 [keyboard]: focus is trapped in the sheet", async () => {
    const { user } = renderWithProviders(<SheetFixture owner="popover" />);
    await user.click(trigger());
    const sheet = await screen.findByRole("dialog");
    for (let i = 0; i < 6; i++) {
      await user.tab();
      expect(sheet.contains(document.activeElement)).toBe(true);
    }
  });

  it("V12 ANO-14 [unit]: a Select sheet opens over a Dialog sheet without refusal", async () => {
    const { user } = renderWithProviders(
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent aria-describedby={undefined}>
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <AnchoredOverlay owner="select" presentation="sheet">
            <AnchoredOverlayTrigger>Ecosystem</AnchoredOverlayTrigger>
            <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
              <AnchoredOverlayHeader>
                <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
              </AnchoredOverlayHeader>
              <AnchoredOverlayBody>npm</AnchoredOverlayBody>
            </AnchoredOverlayContent>
          </AnchoredOverlay>
        </ModalLayerContent>
      </ModalLayer>,
    );
    await user.click(await screen.findByRole("button", { name: "Ecosystem" }));
    const sheet = await screen.findByRole("dialog", { name: "Ecosystem" });
    expect(sheet).toHaveAttribute("data-layer", "dialog-menu");
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(2);
  });

  it("V12 ANO-12 [viewport]: a coarse pointer takes the sheet, and crossing while open closes the surface", async () => {
    const media = mockMatchMedia();
    const { user } = renderWithProviders(
      <AnchoredOverlay owner="popover">
        <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
          <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
          <AnchoredOverlayBody>npm</AnchoredOverlayBody>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    await user.click(trigger());
    await waitFor(() => expect(surface()).not.toBeNull());
    await act(() => new Promise((r) => setTimeout(r, 40)));
    media.set("(pointer: coarse)", true);
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { hidden: true })).toBeNull(),
    );
    await user.click(trigger());
    expect(await screen.findByRole("dialog")).toHaveAttribute(
      "aria-modal",
      "true",
    );
    media.restore();
  });

  it("V12 ANO-12 [viewport]: a container under 480 takes the sheet, 480 and over stays anchored", async () => {
    const ro = mockResizeObserver();
    const real = window.getComputedStyle.bind(window);
    vi.spyOn(window, "getComputedStyle").mockImplementation(
      (el: Element, pseudo?: string | null) => {
        const base = real(el, pseudo);
        return new Proxy(base, {
          get(target, prop) {
            if (prop === "containerName")
              return el.hasAttribute("data-cname") ? "vp" : "";
            if (prop === "containerType")
              return el.hasAttribute("data-cname") ? "inline-size" : "normal";
            const v = Reflect.get(target, prop);
            return typeof v === "function" ? v.bind(target) : v;
          },
        });
      },
    );
    let vpWidth = 0;
    const realRect = Element.prototype.getBoundingClientRect;
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
      function (this: Element) {
        return this.hasAttribute("data-cname")
          ? rect(0, 0, vpWidth, 600)
          : realRect.call(this);
      },
    );
    const forms: string[] = [];
    for (const width of [479, 480]) {
      vpWidth = width;
      const { user, unmount, container } = renderWithProviders(
        <div data-cname="vp">
          <AnchoredOverlay owner="popover">
            <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
            <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
              <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
              <AnchoredOverlayBody>npm</AnchoredOverlayBody>
            </AnchoredOverlayContent>
          </AnchoredOverlay>
        </div>,
      );
      const vp = container.querySelector("[data-cname]") as HTMLElement;
      await act(async () => {});
      ro.fire(vp, { width });
      await user.click(trigger());
      await waitFor(() =>
        expect(
          document.querySelector(
            '[data-slot="anchored-overlay-content"],[data-slot="modal-layer-content"]',
          ),
        ).not.toBeNull(),
      );
      forms.push(
        document.querySelector('[data-slot="modal-layer-content"]')
          ? "sheet"
          : "popper",
      );
      unmount();
    }
    expect(forms).toEqual(["sheet", "popper"]);
    ro.restore();
  });
});

// ---- V13 keys and aria ------------------------------------------------------

describe("trigger keys and ARIA", () => {
  it.each(["{Enter}", " ", "{ArrowDown}"])(
    "V13 ANO-22 [keyboard]: %j on the trigger opens a menu-class overlay and focuses the first item",
    async (key) => {
      const { user } = renderWithProviders(
        <Fixture owner="menu" role="menu" />,
      );
      trigger().focus();
      await user.keyboard(key);
      await waitFor(() =>
        expect(screen.getByRole("menuitem", { name: "Item 1" })).toHaveFocus(),
      );
    },
  );

  it("V13 ANO-22 [keyboard]: the selected option takes focus first", async () => {
    const { user } = renderWithProviders(
      <Fixture owner="select" role="listbox" />,
    );
    trigger().focus();
    await user.keyboard("{ArrowDown}");
    await waitFor(() =>
      expect(screen.getByRole("option", { name: "Item 2" })).toHaveFocus(),
    );
  });

  it.each([
    ["menu", "menu", "menu"],
    ["select", "listbox", "listbox"],
    ["combobox", "listbox", "listbox"],
    ["datetime", "dialog", "dialog"],
    ["popover", "dialog", "dialog"],
  ] as const)(
    "V13 ANO-22 [axe]: %s trigger says aria-haspopup %s and controls the surface",
    async (owner, role, popup) => {
      const { user, container } = renderWithProviders(
        <Fixture owner={owner} role={role} />,
      );
      expect(trigger()).toHaveAttribute("aria-haspopup", popup);
      await openIt(user);
      const el = surfaceNow();
      expect(trigger()).toHaveAttribute("aria-expanded", "true");
      expect(trigger()).toHaveAttribute("aria-controls", el.id);
      expect(screen.getByRole(role, { name: "Actions menu" })).toBe(el);
      expect(await axe(container)).toHaveNoViolations();
      expect(await axe(el)).toHaveNoViolations();
    },
  );

  it("V13 ANO-22 [axe]: popup none omits aria-haspopup (flyout, a navigation surface)", async () => {
    const { user } = renderWithProviders(
      <AnchoredOverlay owner="flyout">
        <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="navigation" aria-label="Registry links">
          <AnchoredOverlayBody>
            <a href="/registry">Upstreams</a>
          </AnchoredOverlayBody>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    expect(trigger()).not.toHaveAttribute("aria-haspopup");
    await user.click(trigger());
    const nav = await screen.findByRole("navigation", {
      name: "Registry links",
    });
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
    expect(trigger()).toHaveAttribute("aria-controls", nav.id);
    expect(await axe(nav)).toHaveNoViolations();
  });

  it("V13 ANO-22 [axe]: role presentation needs no name (a combobox surface with its listbox inside)", async () => {
    renderWithProviders(
      <>
        <AnchoredOverlay owner="combobox" defaultOpen>
          <AnchoredOverlayAnchor>
            <input aria-label="Upstream" />
          </AnchoredOverlayAnchor>
          <AnchoredOverlayContent
            role="presentation"
            onOpenAutoFocus={(e) => e.preventDefault()}
          >
            <AnchoredOverlayBody>
              <div role="listbox" aria-label="Upstreams">
                <div role="option" aria-selected="false">
                  npm
                </div>
              </div>
            </AnchoredOverlayBody>
          </AnchoredOverlayContent>
        </AnchoredOverlay>
      </>,
    );
    const el = await screen.findByRole("listbox", { name: "Upstreams" });
    expect(el.closest('[role="presentation"]')).not.toBeNull();
    expect(
      await axe(el.closest('[role="presentation"]') as HTMLElement),
    ).toHaveNoViolations();
  });

  it("V13 ANO-22 [axe]: the sheet is a named modal dialog", async () => {
    renderWithProviders(
      <AnchoredOverlay owner="popover" presentation="sheet" defaultOpen>
        <AnchoredOverlayTrigger>Ecosystem</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
          <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
          <AnchoredOverlayBody>npm</AnchoredOverlayBody>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAttribute("aria-modal", "true");
    expect(dialog).toHaveAccessibleName("Ecosystem");
    expect(await axe(dialog)).toHaveNoViolations();
  });
});

// ---- V14 to V17 layers, placement gate, skin ---------------------------------

describe("layers, first placement and skin", () => {
  it("V14 ANO-11 [lint][unit]: menu layer, dialog-menu inside a dialog, tooltip layer; never a numeric z", async () => {
    const { user, unmount } = renderWithProviders(<Fixture />);
    await openIt(user);
    expect(surfaceNow()).toHaveAttribute("data-layer", "menu");
    expect(surfaceNow().className).toMatch(/(^|\s)z-menu(\s|$)/);
    unmount();
    const inDialog = renderWithProviders(
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent aria-describedby={undefined}>
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <Fixture />
        </ModalLayerContent>
      </ModalLayer>,
    );
    await inDialog.user.click(
      await screen.findByRole("button", { name: "Actions" }),
    );
    await waitFor(() => expect(surface()).not.toBeNull());
    expect(surfaceNow()).toHaveAttribute("data-layer", "dialog-menu");
    expect(surfaceNow().className).toMatch(/(^|\s)z-dialog-menu(\s|$)/);
    inDialog.unmount();
    const tip = renderWithProviders(<Fixture owner="tooltip" />);
    await tip.user.click(trigger());
    await waitFor(() => expect(surface()).not.toBeNull());
    expect(surfaceNow()).toHaveAttribute("data-layer", "tooltip");
    expect(surfaceNow().className).toMatch(/(^|\s)z-tooltip(\s|$)/);
    expect(surfaceNow().className).not.toMatch(/(^|\s)z-\d/);
  });

  it("V15 ANO-15 [unit]: the surface is hidden until its first placement", async () => {
    renderWithProviders(<Fixture />);
    fireEvent.click(trigger());
    await waitFor(() => expect(surface()).not.toBeNull());
    const wrapper = surfaceNow().closest<HTMLElement>(
      "[data-radix-popper-content-wrapper]",
    ) as HTMLElement;
    act(() => {
      wrapper.style.transform = "translate(0, -200%)";
    });
    expect(wrapper.style.transform).toContain("-200%");
    await waitFor(() => expect(surfaceNow().style.visibility).toBe(""));
    const { result } = renderHook(() =>
      useAnchoredSurface({
        owner: "popover",
        open: true,
        triggerRef: createRef<HTMLElement>(),
      }),
    );
    expect(result.current.hidden).toBe(true);
    const parked = document.createElement("div");
    parked.setAttribute("data-radix-popper-content-wrapper", "");
    parked.style.transform = "translate(0, -200%)";
    const el = document.createElement("div");
    parked.append(el);
    document.body.append(parked);
    act(() => result.current.ref(el));
    expect(result.current.hidden).toBe(true);
    act(() => {
      parked.style.transform = "translate(12px, 40px)";
    });
    await waitFor(() => expect(result.current.hidden).toBe(false));
    parked.remove();
  });

  it.each([
    ["list", "rounded-panel", "p-1"],
    ["content", "rounded-dialog", ""],
  ] as const)(
    "V16 ANO-16 ANO-17 [unit]: %s skin, no arrow, motion classes with reduced-motion removal",
    async (variant, radius, pad) => {
      const { user } = renderWithProviders(<Fixture variant={variant} />);
      await openIt(user);
      const cls = surfaceNow().className;
      for (const token of [
        "bg-bg-raised",
        "border-border-default",
        "shadow-menu",
        radius,
      ]) {
        expect(cls).toContain(token);
      }
      if (pad) expect(cls).toContain(pad);
      expect(surfaceNow()).toHaveAttribute("data-variant", variant);
      expect(
        surfaceNow().querySelector('[data-slot*="arrow"], svg'),
      ).toBeNull();
      expect(cls).toContain("data-[state=open]:animate-in");
      expect(cls).toContain("data-[state=open]:duration-base");
      expect(cls).toContain("data-[state=closed]:duration-fast");
      expect(cls).toContain("motion-reduce:data-[state=open]:animate-none");
      expect(cls).toContain("motion-reduce:data-[state=closed]:animate-none");
      expect(cls).toContain("data-[side=bottom]:slide-in-from-top-1");
      expect(cls).toContain("data-[side=top]:slide-in-from-bottom-1");
    },
  );

  it("V16 ANO-16 [lint]: forbidden props are not part of the public type", () => {
    const typeOnly = (fn: () => unknown): void => void fn;
    typeOnly(() => (
      // @ts-expect-error no modal prop: non-modal always (ANO-14)
      <AnchoredOverlay owner="popover" modal>
        <span />
      </AnchoredOverlay>
    ));
    typeOnly(() => (
      // @ts-expect-error no side prop: chosen by the flip rule
      <AnchoredOverlay owner="popover" side="top">
        <span />
      </AnchoredOverlay>
    ));
    typeOnly(() => (
      // @ts-expect-error no withArrow prop (ANO-16)
      <AnchoredOverlay owner="popover" withArrow>
        <span />
      </AnchoredOverlay>
    ));
    typeOnly(() => (
      // @ts-expect-error no hoverOpen prop (ANO-21)
      <AnchoredOverlay owner="popover" hoverOpen>
        <span />
      </AnchoredOverlay>
    ));
    typeOnly(() => (
      // @ts-expect-error no theme prop (G-88)
      <AnchoredOverlay owner="popover" theme="dark">
        <span />
      </AnchoredOverlay>
    ));
    expect(true).toBe(true);
  });

  it("V17 ANO-18 [unit]: forced-colors border and contrast-more edge on the surface", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    expect(surfaceNow().className).toContain(
      "forced-colors:border-[CanvasText]",
    );
    expect(surfaceNow().className).toContain(
      "contrast-more:border-border-strong",
    );
  });

  it("V17 ANO-18 [unit]: a selected item in the sheet list is marked by an outline under forced colors", async () => {
    renderWithProviders(
      <AnchoredOverlay owner="select" presentation="sheet" defaultOpen>
        <AnchoredOverlayTrigger>Ecosystem</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="dialog" aria-label="Ecosystem">
          <AnchoredOverlayTitle>Ecosystem</AnchoredOverlayTitle>
          <AnchoredOverlayList role="listbox" aria-label="Ecosystem">
            <div role="option" aria-selected="true">
              npm
            </div>
          </AnchoredOverlayList>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    const list = await screen.findByRole("listbox", { name: "Ecosystem" });
    expect(list.className).toContain(
      "forced-colors:[&_[aria-selected=true]]:outline-2",
    );
    expect(list.className).toContain(
      "forced-colors:[&_[aria-selected=true]]:outline-solid",
    );
  });
});

// ---- V18 detach ----------------------------------------------------------------

describe("detach (ANO-19)", () => {
  function Toggle({ initial = true }: { initial?: boolean }) {
    const [shown, setShown] = useState(initial);
    return (
      <>
        <button type="button" onClick={() => setShown(false)}>
          Remove trigger
        </button>
        <AnchoredOverlay owner="popover" defaultOpen>
          {shown ? (
            <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
          ) : null}
          <AnchoredOverlayContent role="dialog" aria-label="Actions menu">
            <AnchoredOverlayBody>npm</AnchoredOverlayBody>
          </AnchoredOverlayContent>
        </AnchoredOverlay>
      </>
    );
  }

  it("V18 ANO-19 [unit]: unmounting the trigger closes at once without focusing a removed node", async () => {
    const { user } = renderWithProviders(<Toggle />);
    await waitFor(() => expect(surface()).not.toBeNull());
    const remove = screen.getByRole("button", { name: "Remove trigger" });
    fireEvent.click(remove);
    await waitFor(() => expect(surface()).toBeNull());
    await act(() => new Promise((r) => setTimeout(r, 20)));
    expect(document.body.contains(document.activeElement)).toBe(true);
    expect(user).toBeDefined();
  });

  it("V18 ANO-19 [unit]: display none closes; a zero-size rect closes", async () => {
    for (const hide of ["display", "zero"] as const) {
      const { user, unmount } = renderWithProviders(<Fixture />);
      await openIt(user);
      if (hide === "display") trigger().style.display = "none";
      else {
        vi.spyOn(
          document.documentElement,
          "getBoundingClientRect",
        ).mockReturnValue(rect(0, 0, 1024, 768));
        stubRect(trigger(), rect(0, 0, 0, 0));
      }
      act(() => {
        window.dispatchEvent(new Event("resize"));
      });
      await waitFor(() => expect(surface()).toBeNull());
      unmount();
      vi.restoreAllMocks();
      errors = vi.spyOn(console, "error").mockImplementation(() => {});
    }
  });

  it("V18 ANO-19 [unit]: a fixed trigger is not clipped by an overflow-hidden ancestor it escapes", async () => {
    const { user, container } = renderWithProviders(
      <div
        data-card=""
        style={{ overflow: "hidden", overflowX: "hidden", overflowY: "hidden" }}
      >
        <div style={{ position: "fixed" }}>
          <Fixture />
        </div>
      </div>,
    );
    await openIt(user);
    vi.spyOn(document.documentElement, "getBoundingClientRect").mockReturnValue(
      rect(0, 0, 1024, 768),
    );
    stubRect(
      container.querySelector("[data-card]") as HTMLElement,
      rect(0, 0, 400, 200),
    );
    stubRect(trigger(), rect(500, 20, 80, 32));
    act(() => {
      window.dispatchEvent(new Event("resize"));
    });
    await flushFrame();
    expect(surface()).not.toBeNull();
  });

  it("V18 ANO-19 [unit]: a trigger scrolled fully out of its clipping ancestor closes; a moved one repositions", async () => {
    const { user, container } = renderWithProviders(
      <div
        data-card=""
        style={{ overflow: "hidden", overflowX: "hidden", overflowY: "hidden" }}
      >
        <Fixture />
      </div>,
    );
    await openIt(user);
    vi.spyOn(document.documentElement, "getBoundingClientRect").mockReturnValue(
      rect(0, 0, 1024, 768),
    );
    const card = container.querySelector("[data-card]") as HTMLElement;
    stubRect(card, rect(0, 0, 400, 200));
    const t = stubRect(trigger(), rect(50, 20, 80, 32));
    act(() => {
      window.dispatchEvent(new Event("resize"));
    });
    await flushFrame();
    expect(surface()).not.toBeNull();
    t.mockReturnValue(rect(300, 20, 80, 32));
    act(() => {
      window.dispatchEvent(new Event("resize"));
    });
    await waitFor(() => expect(surface()).toBeNull());
  });
});

// ---- V19, V20, V24 chain, hover, refusal ----------------------------------------

describe("chain, hover and refusal", () => {
  function Two() {
    return (
      <>
        {(["A", "B"] as const).map((n) => (
          <AnchoredOverlay key={n} owner="popover">
            <AnchoredOverlayTrigger>{`Open ${n}`}</AnchoredOverlayTrigger>
            <AnchoredOverlayContent role="dialog" aria-label={`Surface ${n}`}>
              <AnchoredOverlayBody>{n}</AnchoredOverlayBody>
            </AnchoredOverlayContent>
          </AnchoredOverlay>
        ))}
      </>
    );
  }

  it("V19 ANO-20 [unit]: opening a second root overlay closes the first", async () => {
    const { user } = renderWithProviders(<Two />);
    await user.click(screen.getByRole("button", { name: "Open A" }));
    await screen.findByRole("dialog", { name: "Surface A" });
    await user.click(screen.getByRole("button", { name: "Open B" }));
    await screen.findByRole("dialog", { name: "Surface B" });
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "Surface A" })).toBeNull(),
    );
  });

  it("V19 ANO-20 [unit]: a tooltip is exempt from the single chain", async () => {
    renderWithProviders(
      <>
        <AnchoredOverlay owner="tooltip" defaultOpen>
          <AnchoredOverlayTrigger>Tip</AnchoredOverlayTrigger>
          <AnchoredOverlayContent role="presentation">
            <AnchoredOverlayBody>Copy URL</AnchoredOverlayBody>
          </AnchoredOverlayContent>
        </AnchoredOverlay>
        <Fixture />
      </>,
    );
    await waitFor(() =>
      expect(screen.getByText("Copy URL")).toBeInTheDocument(),
    );
    fireEvent.click(trigger());
    await screen.findByRole("dialog", { name: "Actions menu" });
    expect(screen.getByText("Copy URL")).toBeInTheDocument();
  });

  it("V20 ANO-21 [keyboard][viewport]: no owner opens on hover alone", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const owners: AnchoredOwner[] = [
      "menu",
      "select",
      "combobox",
      "datetime",
      "popover",
      "tooltip",
      "flyout",
    ];
    for (const owner of owners) {
      const { user, unmount } = renderWithProviders(<Fixture owner={owner} />);
      await user.hover(trigger());
      await act(() => vi.advanceTimersByTimeAsync(1000));
      expect(surface(), owner).toBeNull();
      unmount();
    }
    vi.useRealTimers();
  });

  it("V20 ANO-21 [keyboard]: every owner has a keyboard route (Enter on the trigger)", async () => {
    const { user } = renderWithProviders(<Fixture owner="flyout" />);
    trigger().focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(surface()).not.toBeNull());
  });

  it("V24 OVS-04 OVS-17 [unit]: a popover inside a popover is refused, throws in dev, leaves the first open", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Catch>
        <AnchoredOverlay owner="popover">
          <AnchoredOverlayTrigger>Outer</AnchoredOverlayTrigger>
          <AnchoredOverlayContent role="dialog" aria-label="Outer surface">
            <AnchoredOverlayBody>
              <AnchoredOverlay owner="popover" onOpenChange={onOpenChange}>
                <AnchoredOverlayTrigger>Inner</AnchoredOverlayTrigger>
                <AnchoredOverlayContent
                  role="dialog"
                  aria-label="Inner surface"
                >
                  <AnchoredOverlayBody>x</AnchoredOverlayBody>
                </AnchoredOverlayContent>
              </AnchoredOverlay>
            </AnchoredOverlayBody>
          </AnchoredOverlayContent>
        </AnchoredOverlay>
      </Catch>,
    );
    await user.click(screen.getByRole("button", { name: "Outer" }));
    await screen.findByRole("dialog", { name: "Outer surface" });
    await user.click(screen.getByRole("button", { name: "Inner" }));
    expect(await screen.findByText(/OVS-17/)).toBeInTheDocument();
    expect(OverlayRefusalError).toBeDefined();
    expect(onOpenChange).toHaveBeenCalledWith(false);
    errors.mockClear();
  });
});

// ---- V21 to V26 conventions ---------------------------------------------------

describe("conventions", () => {
  it("V21 CC-12 CC-13 CC-14 CC-20 [unit]: ref on the surface, className last, style merged, data-variant", async () => {
    const ref = createRef<HTMLDivElement>();
    const { user } = renderWithProviders(
      <AnchoredOverlay owner="popover">
        <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
        <AnchoredOverlayContent
          ref={ref}
          role="dialog"
          aria-label="Actions menu"
          className="max-w-xs"
          style={{ marginTop: 3 }}
          data-extra="1"
        >
          <AnchoredOverlayBody>x</AnchoredOverlayBody>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    await user.click(trigger());
    await waitFor(() => expect(ref.current).not.toBeNull());
    const el = surfaceNow();
    expect(ref.current).toBe(el);
    expect(el.className.split(" ").at(-1)).toBe("max-w-xs");
    expect(el.className).not.toContain("max-w-(--x-anchored-overlay-max-w)");
    expect(el.style.marginTop).toBe("3px");
    expect(el.style.getPropertyValue("--x-anchored-overlay-max-h")).not.toBe(
      "",
    );
    expect(el).toHaveAttribute("data-extra", "1");
    expect(el).toHaveAttribute("data-variant", "content");
    expect(el).toHaveAttribute("data-slot", "anchored-overlay-content");
  });

  it("V22 CC-22 [unit]: controlled and uncontrolled give the same call sequence", async () => {
    const seq = async (controlled: boolean) => {
      const calls: boolean[] = [];
      function Host() {
        const [open, setOpen] = useState(false);
        const props = controlled
          ? {
              open,
              onOpenChange: (o: boolean) => {
                calls.push(o);
                setOpen(o);
              },
            }
          : { onOpenChange: (o: boolean) => calls.push(o) };
        return <Fixture {...props} />;
      }
      const { user, unmount } = renderWithProviders(<Host />);
      await user.click(trigger());
      await waitFor(() => expect(surface()).not.toBeNull());
      await user.keyboard("{Escape}");
      await waitFor(() => expect(surface()).toBeNull());
      await user.click(trigger());
      await waitFor(() => expect(surface()).not.toBeNull());
      await user.click(trigger());
      await waitFor(() => expect(surface()).toBeNull());
      unmount();
      return calls;
    };
    const a = await seq(true);
    const b = await seq(false);
    expect(a).toEqual([true, false, true, false]);
    expect(b).toEqual(a);
  });

  it("V22 CC-22 [unit]: defaultOpen opens; a controlled open follows the prop", async () => {
    const r = renderWithProviders(<Fixture defaultOpen />);
    await waitFor(() => expect(surface()).not.toBeNull());
    r.unmount();
    const c = renderWithProviders(<Fixture open={false} />);
    await c.user.click(trigger());
    await act(() => new Promise((res) => setTimeout(res, 30)));
    expect(surface()).toBeNull();
    c.rerender(<Fixture open />);
    await waitFor(() => expect(surface()).not.toBeNull());
  });

  it("V23 CC-15 CC-17 [unit]: asChild on Trigger, Title and Close renders the child", async () => {
    const { user } = renderWithProviders(
      <AnchoredOverlay owner="popover">
        <AnchoredOverlayTrigger asChild>
          <a href="#actions">Actions</a>
        </AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="dialog" aria-label="Actions menu">
          <AnchoredOverlayTitle asChild level={3}>
            <h3>Heading</h3>
          </AnchoredOverlayTitle>
          <AnchoredOverlayClose asChild>
            <button type="button">Dismiss</button>
          </AnchoredOverlayClose>
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    const link = screen.getByRole("link", { name: "Actions" });
    expect(link).toHaveAttribute("data-slot", "anchored-overlay-trigger");
    await user.click(link);
    expect(
      await screen.findByRole("heading", { level: 3, name: "Heading" }),
    ).toHaveAttribute("data-slot", "anchored-overlay-title");
    await user.click(screen.getByRole("button", { name: "Dismiss" }));
    await waitFor(() => expect(surface()).toBeNull());
  });

  it("V23 CC-17 [unit]: asChild with text children is a type error", () => {
    const typeOnly = (fn: () => unknown): void => void fn;
    typeOnly(() => (
      // @ts-expect-error asChild needs a single element child
      <AnchoredOverlayTrigger asChild>text</AnchoredOverlayTrigger>
    ));
    expect(true).toBe(true);
  });

  it("V23 CC-13 [unit]: the title is level 2 by default and sr-only when anchored", async () => {
    const { user } = renderWithProviders(<Fixture />);
    await openIt(user);
    const title = screen.getByRole("heading", { level: 2, name: "Actions" });
    expect(title.className).toContain("sr-only");
  });

  it("V25 CC-10 [unit]: a part outside the root throws naming both", () => {
    for (const [name, ui] of [
      ["AnchoredOverlayBody", <AnchoredOverlayBody key="b" />],
      [
        "AnchoredOverlayTrigger",
        <AnchoredOverlayTrigger key="t">x</AnchoredOverlayTrigger>,
      ],
      [
        "AnchoredOverlayContent",
        <AnchoredOverlayContent key="c" role="presentation" />,
      ],
    ] as const) {
      expect(() => render(ui), name).toThrow(
        new RegExp(`${name} must be used within AnchoredOverlay`),
      );
    }
    errors.mockClear();
  });
});

// ---- V27 sheet list -------------------------------------------------------------

describe("sheet list and levels (R-01)", () => {
  function Sub() {
    const { push } = useAnchoredSheetLevels();
    return (
      <button
        type="button"
        role="menuitem"
        onClick={() =>
          push({
            key: "more",
            title: "More actions",
            content: (
              <AnchoredOverlayList role="menu" aria-label="More actions">
                <button type="button" role="menuitem">
                  Rotate credentials
                </button>
              </AnchoredOverlayList>
            ),
          })
        }
      >
        More
      </button>
    );
  }
  function SheetMenu({ messages }: { messages?: { back: string } }) {
    return (
      <AnchoredOverlay owner="menu" itemCount={6} presentation="sheet">
        <AnchoredOverlayTrigger>Actions</AnchoredOverlayTrigger>
        <AnchoredOverlayContent role="menu" aria-label="Actions menu">
          <AnchoredOverlayHeader>
            <AnchoredOverlayTitle>Actions</AnchoredOverlayTitle>
          </AnchoredOverlayHeader>
          <AnchoredOverlayBody>
            <AnchoredOverlayLevels messages={messages}>
              <AnchoredOverlayList role="menu" aria-label="Actions">
                <button type="button" role="menuitem">
                  Edit upstream
                </button>
                <button type="button" role="menuitem">
                  Copy URL
                </button>
                <button type="button" role="menuitem" aria-disabled="true">
                  Disabled
                </button>
                <button type="button" role="menuitem">
                  Delete upstream
                </button>
                <Sub />
              </AnchoredOverlayList>
            </AnchoredOverlayLevels>
          </AnchoredOverlayBody>
        </AnchoredOverlayContent>
      </AnchoredOverlay>
    );
  }

  it("V27 ANO-12 ANO-14 [keyboard]: one tab stop, arrows, Home, End and typeahead", async () => {
    const { user } = renderWithProviders(<SheetMenu />);
    await user.click(trigger());
    await waitFor(() =>
      expect(
        screen.getByRole("menuitem", { name: "Edit upstream" }),
      ).toHaveFocus(),
    );
    const stops = screen
      .getAllByRole("menuitem")
      .filter((el) => el.getAttribute("tabindex") === "0");
    expect(stops).toHaveLength(1);
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Copy URL" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(
      screen.getByRole("menuitem", { name: "Delete upstream" }),
    ).toHaveFocus();
    await user.keyboard("{End}");
    expect(screen.getByRole("menuitem", { name: "More" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "More" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(
      screen.getByRole("menuitem", { name: "Edit upstream" }),
    ).toHaveFocus();
    await user.keyboard("del");
    expect(
      screen.getByRole("menuitem", { name: "Delete upstream" }),
    ).toHaveFocus();
    expect(
      screen
        .getAllByRole("menuitem")
        .filter((el) => el.getAttribute("tabindex") === "0"),
    ).toHaveLength(1);
  });

  it("V27 ANO-14 [keyboard]: a submenu pushes a level with a Back row; Back and Escape pop one level; Escape at the root closes", async () => {
    const { user } = renderWithProviders(<SheetMenu />);
    await user.click(trigger());
    await user.click(await screen.findByRole("menuitem", { name: "More" }));
    expect(
      screen.getByRole("menuitem", { name: "Rotate credentials" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Back" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(
      screen.getByRole("menuitem", { name: "Edit upstream" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "More" }));
    await user.keyboard("{Escape}");
    expect(
      screen.getByRole("menuitem", { name: "Edit upstream" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V27 CC-36 [unit]: the Back label comes from messages", async () => {
    const { user } = renderWithProviders(
      <SheetMenu messages={{ back: "Zurueck" }} />,
    );
    await user.click(trigger());
    await user.click(await screen.findByRole("menuitem", { name: "More" }));
    expect(screen.getByRole("button", { name: "Zurueck" })).toBeInTheDocument();
  });

  it("pseudo-locale: the Back row has no untranslated text", async () => {
    const { user } = renderWithProviders(<SheetMenu />, { locale: "en-XA" });
    await user.click(
      await screen.findByText("Actions", { selector: "button" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "More" }));
    const level = document.querySelector<HTMLElement>(
      '[data-slot="anchored-overlay-level"]',
    )!;
    expect(
      untranslatedText(level, {
        allow: ["More actions", "Rotate credentials"],
      }),
    ).toEqual([]);
  });

  it("V27 ANO-12 [unit]: the sheet renders no Radix Popper element and the source has no !important", async () => {
    const { user } = renderWithProviders(<SheetMenu />);
    await user.click(trigger());
    await screen.findByRole("dialog");
    expect(
      document.querySelector("[data-radix-popper-content-wrapper]"),
    ).toBeNull();
    const dir = path.dirname(new URL(import.meta.url).pathname);
    const shipped = fs
      .readdirSync(dir)
      .filter(
        (f) => /\.(ts|tsx|css)$/.test(f) && !/\.(test|states|demo)\./.test(f),
      );
    for (const file of shipped) {
      const text = fs.readFileSync(path.join(dir, file), "utf8");
      expect(text, file).not.toMatch(/!important/);
      for (const literal of text.match(/"[^"\n]*"/g) ?? []) {
        expect(literal, file).not.toMatch(/(^"|\s)![a-z]|[a-z\]]!(\s|"$)/);
      }
    }
  });
});

void useRef;
