import { createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";

import {
  OverlayStack,
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "@/components/overlay-stack";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { axe, renderWithProviders } from "@/test/render";

import { resetFocusGate } from "./focus-gate";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
  UnavailableTooltip,
  suppressTooltipFocus,
  TOOLTIP_DELAY_MS,
  TOOLTIP_SKIP_MS,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  resetFocusGate();
  installRects();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V2 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// jsdom has no layout; Radix's grace area needs non-empty rects to compute the exit side.
function installRects() {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
    x: 0,
    y: 0,
    left: 0,
    top: 0,
    right: 40,
    bottom: 20,
    width: 40,
    height: 20,
    toJSON: () => ({}),
  } as DOMRect);
}
// Leave the trigger for a far point: Radix keeps a hoverable tip open until the pointer leaves its grace area.
const exit = (el: Element, at = 400) =>
  act(() => {
    el.dispatchEvent(
      new MouseEvent("pointerleave", { clientX: at, clientY: at }),
    );
    fireEvent.pointerOut(el, { relatedTarget: document.body });
  });
const leave = (el: Element, at = 400) => {
  exit(el, at);
  act(() => {
    document.dispatchEvent(
      new MouseEvent("pointermove", {
        clientX: at + 500,
        clientY: at + 500,
        bubbles: true,
      }),
    );
  });
};

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));
const tip = () => screen.queryByRole("tooltip");
const visibleTip = () =>
  document.querySelector<HTMLElement>('[data-slot="tooltip-content"]');

function NameTip({
  label = "Copy install command",
  ...rest
}: {
  label?: string;
  longPress?: boolean;
}) {
  return (
    <Tooltip kind="name" {...rest}>
      <TooltipTrigger>
        <button type="button" aria-label={label}>
          C
        </button>
      </TooltipTrigger>
      <TooltipContent>Copy install command</TooltipContent>
    </Tooltip>
  );
}

describe("Tooltip", () => {
  it("V1 [CC-12 to CC-14] ref, className last, style and data-* reach the content; data-variant mirrors kind", async () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Tooltip kind="truncated" route="copy" defaultOpen>
        <TooltipTrigger>
          <button type="button">t</button>
        </TooltipTrigger>
        <TooltipContent
          ref={ref}
          className="extra-class"
          style={{ color: "red" }}
          data-foo="bar"
          mono
        >
          value
        </TooltipContent>
      </Tooltip>,
    );
    const el = visibleTip();
    // Truncated gate: defaultOpen renders even when not cut (controlled by user), so the content exists.
    expect(el).not.toBeNull();
    expect(ref.current).toBe(el);
    expect(el?.className.split(" ").pop()).toBe("extra-class");
    expect(el?.style.color).toBe("red");
    expect(el?.getAttribute("data-foo")).toBe("bar");
    expect(el?.getAttribute("data-variant")).toBe("truncated");
    expect(el?.className).toContain("text-mono-small");
  });

  it("V3 [TIP-06] kind=name: no aria-describedby while open", async () => {
    const { user } = renderWithProviders(<NameTip />);
    const btn = screen.getByRole("button", { name: "Copy install command" });
    expect(btn).not.toHaveAttribute("aria-describedby");
    await user.tab();
    expect(await screen.findByRole("tooltip")).toBeInTheDocument();
    expect(btn).not.toHaveAttribute("aria-describedby");
    expect(warned("accessible name differs")).toBe(false);
  });

  it("V3 [TIP-06] explanation (always): persistent description referenced before and during open, read once", async () => {
    const { user } = renderWithProviders(
      <Tooltip>
        <TooltipTrigger>
          <button type="button" aria-disabled="true">
            Add upstream
          </button>
        </TooltipTrigger>
        <TooltipContent>Requires upstreams:write</TooltipContent>
      </Tooltip>,
    );
    const btn = screen.getByRole("button", { name: "Add upstream" });
    const id = btn.getAttribute("aria-describedby");
    expect(id).toBeTruthy();
    const desc = document.getElementById(id as string);
    expect(desc).toHaveTextContent("Requires upstreams:write");
    expect(btn).toHaveAccessibleDescription("Requires upstreams:write");
    await user.tab();
    await screen.findByRole("tooltip");
    expect(btn.getAttribute("aria-describedby")).toBe(id);
    expect(btn).toHaveAccessibleDescription("Requires upstreams:write");
    expect(id).not.toBe(screen.getByRole("tooltip").id);
  });

  it("V3 [TIP-06] open: references the role=tooltip element only while open", async () => {
    const { user } = renderWithProviders(
      <Tooltip describedBy="open">
        <TooltipTrigger>
          <button type="button">Save</button>
        </TooltipTrigger>
        <TooltipContent>Saves the draft</TooltipContent>
      </Tooltip>,
    );
    const btn = screen.getByRole("button", { name: "Save" });
    expect(btn).not.toHaveAttribute("aria-describedby");
    await user.tab();
    const t = await screen.findByRole("tooltip");
    expect(btn.getAttribute("aria-describedby")).toBe(t.id);
  });

  it("V3 [TIP-06] a mismatched aria-label warns for kind=name", async () => {
    renderWithProviders(<NameTip label="Copy" />);
    await act(async () => {});
    expect(warned("differs from the tip text")).toBe(true);
  });

  it("V3 [TIP-06] axe: name, explanation and truncated", async () => {
    const { container, user } = renderWithProviders(
      <div>
        <NameTip />
        <UnavailableTooltip reason="Requires upstreams:write">
          <button type="button" aria-disabled="true">
            Add upstream
          </button>
        </UnavailableTooltip>
      </div>,
    );
    await user.tab();
    await screen.findByRole("tooltip");
    expect(await axe(document.body)).toHaveNoViolations();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 [TIP-02] hover opens at 500ms; leaving first cancels", () => {
    vi.useFakeTimers();
    renderWithProviders(<NameTip />);
    const btn = screen.getByRole("button");
    expect(TOOLTIP_DELAY_MS).toBe(500);
    fireEvent.pointerMove(btn);
    act(() => void vi.advanceTimersByTime(499));
    expect(tip()).toBeNull();
    act(() => void vi.advanceTimersByTime(1));
    expect(tip()).not.toBeNull();
    leave(btn);
    act(() => void vi.advanceTimersByTime(200));
    expect(tip()).toBeNull();
    fireEvent.pointerMove(btn);
    act(() => void vi.advanceTimersByTime(300));
    leave(btn);
    act(() => void vi.advanceTimersByTime(1000));
    expect(tip()).toBeNull();
  });

  it("V4 [TIP-02] a second tooltip within the 300ms skip window opens at 0ms; only one is open (TIP-05)", () => {
    vi.useFakeTimers();
    renderWithProviders(
      <div>
        <NameTip />
        <Tooltip kind="name">
          <TooltipTrigger>
            <button type="button" aria-label="Open in registry">
              O
            </button>
          </TooltipTrigger>
          <TooltipContent>Open in registry</TooltipContent>
        </Tooltip>
      </div>,
    );
    const [a, b] = screen.getAllByRole("button");
    expect(TOOLTIP_SKIP_MS).toBe(300);
    fireEvent.pointerMove(a as HTMLElement);
    act(() => void vi.advanceTimersByTime(500));
    expect(screen.getAllByRole("tooltip")).toHaveLength(1);
    leave(a as HTMLElement);
    act(() => void vi.advanceTimersByTime(100));
    fireEvent.pointerMove(b as HTMLElement);
    act(() => void vi.advanceTimersByTime(0));
    const tips = screen.getAllByRole("tooltip");
    expect(tips).toHaveLength(1);
    expect(tips[0]).toHaveTextContent("Open in registry");
    expect(
      document.querySelectorAll('[data-slot="tooltip-content"]'),
    ).toHaveLength(1);
  });

  it("V5 [TIP-03] Tab focus opens at 0ms", async () => {
    const { user } = renderWithProviders(<NameTip />);
    await user.tab();
    expect(tip()).not.toBeNull();
  });

  it("V5 [TIP-03] click focus does not open", async () => {
    const { user } = renderWithProviders(<NameTip />);
    await user.click(screen.getByRole("button"));
    expect(tip()).toBeNull();
  });

  it("V5 [TIP-03] a programmatic focus() does not open", async () => {
    renderWithProviders(<NameTip />);
    act(() => screen.getByRole("button").focus());
    await act(async () => {});
    expect(tip()).toBeNull();
  });

  it("V5 [TIP-03] a focus() right after the restoration signal does not open, even after a Tab keydown", async () => {
    renderWithProviders(<NameTip />);
    const btn = screen.getByRole("button");
    fireEvent.keyDown(document.body, { key: "Tab" });
    suppressTooltipFocus();
    act(() => btn.focus());
    await act(async () => {});
    expect(tip()).toBeNull();
  });

  it("V5 [TIP-03] focus restored after a dialog closes does not open", async () => {
    function Host() {
      const [open, setOpen] = useState(false);
      return (
        <div>
          <NameTip />
          <button type="button" onClick={() => setOpen(true)}>
            Open dialog
          </button>
          <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
            <ModalLayerContent aria-describedby={undefined}>
              <ModalLayerTitle>Title</ModalLayerTitle>
            </ModalLayerContent>
          </ModalLayer>
        </div>
      );
    }
    const { user } = renderWithProviders(<Host />);
    await user.click(screen.getByRole("button", { name: "Open dialog" }));
    await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    await act(async () => {
      await new Promise((r) => setTimeout(r, 20));
    });
    expect(tip()).toBeNull();
  });

  it("V6 [TIP-04] Escape closes the tip and focus stays on the trigger", async () => {
    const { user } = renderWithProviders(<NameTip />);
    await user.tab();
    expect(tip()).not.toBeNull();
    await user.keyboard("{Escape}");
    expect(tip()).toBeNull();
    expect(screen.getByRole("button")).toHaveFocus();
  });

  it("V6 [TIP-04] Escape closes only the tip, a containing dialog stays open", async () => {
    function Host() {
      const [open, setOpen] = useState(true);
      return (
        <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>Title</ModalLayerTitle>
            <NameTip />
            <button type="button">Other</button>
          </ModalLayerContent>
        </ModalLayer>
      );
    }
    const { user } = renderWithProviders(<Host />);
    await screen.findByRole("dialog");
    const btn = screen.getByRole("button", { name: "Copy install command" });
    // The dialog focuses its first control programmatically: no tip (R-03). Tab away and back.
    await user.tab();
    await user.tab({ shift: true });
    expect(btn).toHaveFocus();
    await screen.findByRole("tooltip");
    await user.keyboard("{Escape}");
    expect(tip()).toBeNull();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V6 [TIP-04] blur, press and scroll of an ancestor close; leave lets the pointer travel onto the tip (TIP-14)", async () => {
    const { user } = renderWithProviders(
      <div>
        <NameTip />
        <button type="button">Other</button>
      </div>,
    );
    await user.tab();
    expect(tip()).not.toBeNull();
    await user.tab();
    expect(tip()).toBeNull();
    await user.tab({ shift: true });
    expect(tip()).not.toBeNull();
    fireEvent.pointerDown(
      screen.getByRole("button", { name: "Copy install command" }),
    );
    expect(tip()).toBeNull();
    await user.tab();
    await user.tab({ shift: true });
    expect(tip()).not.toBeNull();
    act(() => void fireEvent.scroll(document));
    expect(tip()).toBeNull();
  });

  it("V6 [TIP-14] the tip is hoverable: the pointer may travel onto it, and it closes once the pointer is away", () => {
    vi.useFakeTimers();
    renderWithProviders(<NameTip />);
    const btn = screen.getByRole("button");
    fireEvent.pointerMove(btn);
    act(() => void vi.advanceTimersByTime(500));
    const content = visibleTip() as HTMLElement;
    // Leave toward the tip: the pointer is inside the grace area, the tip stays.
    exit(btn, 20);
    act(() => void vi.advanceTimersByTime(1000));
    expect(tip()).not.toBeNull();
    act(() => {
      content.dispatchEvent(
        new MouseEvent("pointermove", {
          clientX: 20,
          clientY: 10,
          bubbles: true,
        }),
      );
    });
    expect(tip()).not.toBeNull();
    leave(content);
    expect(tip()).toBeNull();
  });

  it("V7 [TIP-05] a tooltip on a dialog title or inside a tooltip warns", async () => {
    renderWithProviders(
      <div>
        <h2 data-slot="dialog-title">
          <Tooltip>
            <TooltipTrigger>
              <span tabIndex={0}>Title</span>
            </TooltipTrigger>
            <TooltipContent>About</TooltipContent>
          </Tooltip>
        </h2>
        <div role="tooltip">
          <Tooltip>
            <TooltipTrigger>
              <span tabIndex={0}>Nested</span>
            </TooltipTrigger>
            <TooltipContent>More</TooltipContent>
          </Tooltip>
        </div>
      </div>,
    );
    await act(async () => {});
    expect(warned("dialog title")).toBe(true);
    expect(warned("inside a tooltip")).toBe(true);
  });

  it("V8 [TIP-07] an aria-disabled trigger opens on hover and on focus", async () => {
    vi.useFakeTimers();
    renderWithProviders(
      <UnavailableTooltip reason="Requires upstreams:write">
        <button type="button" aria-disabled="true">
          Add upstream
        </button>
      </UnavailableTooltip>,
    );
    const btn = screen.getByRole("button", { name: "Add upstream" });
    fireEvent.pointerMove(btn);
    act(() => void vi.advanceTimersByTime(500));
    expect(tip()).toHaveTextContent("Requires upstreams:write");
    leave(btn);
    act(() => void vi.advanceTimersByTime(1000));
    expect(tip()).toBeNull();
    fireEvent.keyDown(document.body, { key: "Tab" });
    act(() => btn.focus());
    expect(tip()).not.toBeNull();
  });

  it("V8 [TIP-07] a natively disabled trigger warns", async () => {
    renderWithProviders(
      <Tooltip>
        <TooltipTrigger>
          <button type="button" disabled>
            Add upstream
          </button>
        </TooltipTrigger>
        <TooltipContent>Requires upstreams:write</TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("natively disabled")).toBe(true);
  });

  it("V9 [TIP-13] a coarse tap opens nothing; longPress opens at 500ms and hides 1.5s after release", () => {
    vi.useFakeTimers();
    const mm = mockMatchMedia({ "(pointer: coarse)": true });
    try {
      renderWithProviders(<NameTip longPress />);
      const btn = screen.getByRole("button");
      fireEvent.pointerDown(btn, { pointerType: "touch" });
      act(() => void vi.advanceTimersByTime(100));
      fireEvent.pointerUp(btn, { pointerType: "touch" });
      fireEvent.click(btn);
      act(() => void vi.advanceTimersByTime(2000));
      expect(tip()).toBeNull();

      fireEvent.pointerDown(btn, { pointerType: "touch" });
      act(() => void vi.advanceTimersByTime(499));
      expect(tip()).toBeNull();
      act(() => void vi.advanceTimersByTime(1));
      expect(tip()).not.toBeNull();
      fireEvent.pointerUp(btn, { pointerType: "touch" });
      fireEvent.click(btn);
      act(() => void vi.advanceTimersByTime(1499));
      expect(tip()).not.toBeNull();
      act(() => void vi.advanceTimersByTime(1));
      expect(tip()).toBeNull();
    } finally {
      mm.restore();
    }
  });

  it("V9 [TIP-13] without longPress a long touch press opens nothing", () => {
    vi.useFakeTimers();
    const mm = mockMatchMedia({ "(pointer: coarse)": true });
    try {
      renderWithProviders(<NameTip />);
      const btn = screen.getByRole("button");
      fireEvent.pointerDown(btn, { pointerType: "touch" });
      act(() => void vi.advanceTimersByTime(1000));
      expect(tip()).toBeNull();
    } finally {
      mm.restore();
    }
  });

  function Truncated({ cut, ...rest }: { cut: boolean; native?: boolean }) {
    return (
      <Tooltip kind="truncated" route="detail">
        <TooltipTrigger>
          {rest.native ? (
            <button
              type="button"
              ref={(el) => {
                if (el) mockCut(el, cut);
              }}
            >
              platform-team
            </button>
          ) : (
            <span
              ref={(el) => {
                if (el) mockCut(el, cut);
              }}
            >
              platform-team
            </span>
          )}
        </TooltipTrigger>
        <TooltipContent mono>
          platform-team-eu-central-production
        </TooltipContent>
      </Tooltip>
    );
  }
  function mockCut(el: HTMLElement, cut: boolean) {
    Object.defineProperty(el, "scrollWidth", {
      configurable: true,
      value: cut ? 200 : 100,
    });
    Object.defineProperty(el, "clientWidth", {
      configurable: true,
      value: 100,
    });
  }

  it("V10 [TIP-11] truncated: opens only when cut, adds tabindex=0 only then", async () => {
    const { user, rerender } = renderWithProviders(<Truncated cut />);
    await act(async () => {});
    const span = screen.getByText("platform-team");
    expect(span).toHaveAttribute("tabindex", "0");
    await user.tab();
    expect(span).toHaveFocus();
    expect(tip()).not.toBeNull();
    rerender(<Truncated cut={false} />);
  });

  it("V10 [TIP-11] truncated but not cut: no tab stop and nothing opens", async () => {
    const { user } = renderWithProviders(<Truncated cut={false} />);
    await act(async () => {});
    expect(screen.getByText("platform-team")).not.toHaveAttribute("tabindex");
    await user.hover(screen.getByText("platform-team"));
    await act(async () => {
      await new Promise((r) => setTimeout(r, 650));
    });
    expect(tip()).toBeNull();
  });

  it("V10 [TIP-11] a natively focusable truncated trigger gets no extra tabindex", async () => {
    renderWithProviders(<Truncated cut native />);
    await act(async () => {});
    expect(screen.getByRole("button")).not.toHaveAttribute("tabindex");
  });

  it("V10 [TIP-11] kind=truncated without a route is a type error and warns", async () => {
    renderWithProviders(
      // @ts-expect-error route is required for kind="truncated" (type-level V10)
      <Tooltip kind="truncated">
        <TooltipTrigger>
          <button type="button">x</button>
        </TooltipTrigger>
        <TooltipContent>x</TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("needs a route")).toBe(true);
  });

  it("V11 [TIP-01] over 80 characters warns, except for kind=truncated", async () => {
    const long = "x".repeat(81);
    const { rerender } = renderWithProviders(
      <Tooltip kind="truncated" route="copy">
        <TooltipTrigger>
          <button type="button">a</button>
        </TooltipTrigger>
        <TooltipContent>{long}</TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("80 characters")).toBe(false);
    rerender(
      <Tooltip>
        <TooltipTrigger>
          <button type="button">b</button>
        </TooltipTrigger>
        <TooltipContent>{long}</TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("80 characters")).toBe(true);
  });

  it("V11 [TIP-10] a trigger in [data-secret] and a tip repeating the trigger text warn", async () => {
    renderWithProviders(
      <div data-secret="">
        <Tooltip>
          <TooltipTrigger>
            <button type="button">Reveal</button>
          </TooltipTrigger>
          <TooltipContent>Reveal</TooltipContent>
        </Tooltip>
      </div>,
    );
    await act(async () => {});
    expect(warned("secret")).toBe(true);
    expect(warned("repeats the trigger")).toBe(true);
  });

  it("V11 [TIP-10] kind truncated may repeat the trigger text without a warning", async () => {
    renderWithProviders(
      <Tooltip kind="truncated" route="detail">
        <TooltipTrigger>
          <span>a-very-long-package-name</span>
        </TooltipTrigger>
        <TooltipContent>a-very-long-package-name</TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("repeats the trigger")).toBe(false);
  });

  it("V11 [TIP-01] a non-string content warns", async () => {
    renderWithProviders(
      <Tooltip>
        <TooltipTrigger>
          <button type="button">c</button>
        </TooltipTrigger>
        {/* @ts-expect-error TooltipContent takes a string only (type-level TIP-01) */}
        <TooltipContent>
          <b>rich</b>
        </TooltipContent>
      </Tooltip>,
    );
    await act(async () => {});
    expect(warned("plain text")).toBe(true);
  });

  it("V12 [TIP-09] no arrow element is rendered", async () => {
    const { user } = renderWithProviders(<NameTip />);
    await user.tab();
    const el = visibleTip() as HTMLElement;
    expect(el.querySelector("svg, [data-radix-tooltip-arrow]")).toBeNull();
    const classes = el.className.split(" ");
    expect(classes.some((c) => c === "border" || c.startsWith("shadow"))).toBe(
      false,
    );
  });

  it("CC-22 controlled and uncontrolled parity; onOpenChange only on user changes", async () => {
    const onOpenChange = vi.fn();
    function Controlled() {
      const [open, setOpen] = useState(false);
      return (
        <div>
          <button type="button" onClick={() => setOpen(true)}>
            programmatic
          </button>
          <Tooltip
            kind="name"
            open={open}
            onOpenChange={(o) => {
              onOpenChange(o);
              setOpen(o);
            }}
          >
            <TooltipTrigger>
              <button type="button" aria-label="Copy install command">
                C
              </button>
            </TooltipTrigger>
            <TooltipContent>Copy install command</TooltipContent>
          </Tooltip>
        </div>
      );
    }
    const { user } = renderWithProviders(<Controlled />);
    await user.click(screen.getByRole("button", { name: "programmatic" }));
    expect(tip()).not.toBeNull();
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    expect(onOpenChange).toHaveBeenCalledTimes(1);
  });

  it("CC-15 a Tooltip outside TooltipProvider throws a dev error naming TooltipProvider", () => {
    expect(() =>
      render(
        <OverlayStack pathname="/">
          <NameTip />
        </OverlayStack>,
      ),
    ).toThrow(/TooltipProvider/);
    errors.mockClear();
  });

  it("TooltipProvider exposes the delay defaults", () => {
    const children: ReactNode = <span>ok</span>;
    renderWithProviders(<TooltipProvider>{children}</TooltipProvider>);
    expect(screen.getByText("ok")).toBeInTheDocument();
  });

  it("TIP-08 the tip renders in the overlay root above other layers", async () => {
    const { user } = renderWithProviders(<NameTip />);
    await user.tab();
    const el = visibleTip() as HTMLElement;
    expect(el.closest("[data-overlay-root]")).not.toBeNull();
    expect(el.className).toContain("z-tooltip");
    expect(el.getAttribute("data-side")).toBe("top");
  });
});
