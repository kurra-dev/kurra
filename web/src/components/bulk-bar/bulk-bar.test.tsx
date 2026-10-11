import { createRef, useRef, type ReactElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, screen, within } from "@testing-library/react";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import { BulkBar, type BulkAction, type BulkBarProps } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let ro: ReturnType<typeof mockResizeObserver>;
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
});
afterEach(() => {
  vi.useRealTimers();
  cleanup();
  expect(errors).not.toHaveBeenCalled(); // V12
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
});

const typeOnly = (fn: () => unknown): void => void fn;
const noop = () => undefined;

const approve = (onSelect: BulkAction["onSelect"] = noop): BulkAction => ({
  id: "approve",
  label: "Approve",
  showCount: true,
  kind: "reversible",
  onSelect: onSelect as never,
});
const block = (onRequestConfirm: () => void = noop): BulkAction => ({
  id: "block",
  label: "Block",
  kind: "destructive",
  onRequestConfirm,
});

const base = (over: Partial<BulkBarProps> = {}): BulkBarProps => ({
  selection: { mode: "rows", count: 12 },
  loadedCount: 25,
  actions: [approve(), block()],
  onClear: noop,
  ...over,
});

function Host({
  width,
  children,
}: {
  width?: number;
  children: ReactNode;
}): ReactNode {
  return (
    <div
      data-testid="host"
      data-cname={width === undefined ? undefined : "x-table"}
    >
      {children}
    </div>
  );
}

function mountAt(width: number, props: BulkBarProps) {
  const view = renderWithProviders(
    <Host width={width}>
      <BulkBar {...props} />
    </Host>,
  );
  const host = view.container.querySelector("[data-cname]");
  if (!host) throw new Error("host");
  ro.fire(host, { width });
  return view;
}

const bar = () => screen.getByRole("toolbar", { name: "Bulk actions" });

describe("BulkBar", () => {
  it("V1 BLK-01 [unit] count 0 renders nothing; 1 renders the toolbar", () => {
    const { rerender } = renderWithProviders(
      <BulkBar {...base({ selection: { mode: "rows", count: 0 } })} />,
    );
    expect(screen.queryByRole("toolbar")).toBeNull();
    rerender(<BulkBar {...base({ selection: { mode: "rows", count: 1 } })} />);
    expect(bar()).toBeInTheDocument();
    expect(bar()).toHaveAttribute("data-slot", "bulk-bar");
  });

  it("V1 BLK-01 [unit] header placement by default and with a wide container; data-variant mirrors it", () => {
    const { unmount } = renderWithProviders(<BulkBar {...base()} />);
    expect(bar()).toHaveAttribute("data-variant", "header");
    unmount();
    mountAt(720, base());
    expect(bar()).toHaveAttribute("data-variant", "header");
  });

  it("V2 BLK-02 [unit] the count reads '12 selected'", () => {
    renderWithProviders(<BulkBar {...base()} />);
    expect(within(bar()).getByText("12 selected")).toBeInTheDocument();
  });

  it("V2 BLK-02 [unit] rapid count changes give one announcement, 500 ms after the last", () => {
    vi.useFakeTimers();
    const announce = vi.fn();
    const ui = (count: number): ReactElement => (
      <AnnounceContext.Provider value={announce}>
        <BulkBar {...base({ selection: { mode: "rows", count } })} />
      </AnnounceContext.Provider>
    );
    const { rerender } = renderWithProviders(ui(1));
    for (const n of [2, 3, 4, 5]) {
      act(() => {
        vi.advanceTimersByTime(100);
      });
      rerender(ui(n));
    }
    expect(announce).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(499);
    });
    expect(announce).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith(
      "5 selected",
      expect.objectContaining({ politeness: "polite" }),
    );
  });

  it("V2 BLK-02 [axe] no violations", async () => {
    const { container } = renderWithProviders(<BulkBar {...base()} />);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 BLK-03 [unit] select-all is offered only for a fully selected page smaller than the total, with the exact total in its name", async () => {
    const onSelectAllMatching = vi.fn();
    const props = base({
      selection: { mode: "rows", count: 25, matchingTotal: 1204 },
      selectAllLabel: (n) =>
        `Select all ${n.toLocaleString("en")} matching versions`,
      onSelectAllMatching,
    });
    const { user, rerender } = renderWithProviders(<BulkBar {...props} />);
    await user.click(
      screen.getByRole("button", {
        name: "Select all 1,204 matching versions",
      }),
    );
    expect(onSelectAllMatching).toHaveBeenCalledTimes(1);

    rerender(
      <BulkBar
        {...props}
        selection={{ mode: "rows", count: 3, matchingTotal: 1204 }}
      />,
    );
    expect(screen.queryByRole("button", { name: /Select all/ })).toBeNull();
    rerender(
      <BulkBar
        {...props}
        selection={{ mode: "rows", count: 25, matchingTotal: 25 }}
      />,
    );
    expect(screen.queryByRole("button", { name: /Select all/ })).toBeNull();
  });

  it("V3 BLK-03 [unit] the bottom placement puts the offer on a second line with the page note", () => {
    mountAt(
      600,
      base({
        selection: { mode: "rows", count: 25, matchingTotal: 1204 },
        selectAllLabel: (n) => `Select all ${n} matching versions`,
        onSelectAllMatching: noop,
      }),
    );
    expect(bar()).toHaveAttribute("data-variant", "bottom");
    const note = bar().querySelector('[data-slot="bulk-bar-note"]');
    expect(note).toHaveTextContent("25 selected on this page, 1,204 in total.");
    expect(
      within(bar()).getAllByRole("button", {
        name: /Select all 1204 matching/,
      }),
    ).toHaveLength(1);
  });

  it("V4 BLK-03 [unit] all-matching reads 'All 1,204 selected' and the action states the total", () => {
    renderWithProviders(
      <BulkBar
        {...base({
          selection: { mode: "all-matching", matchingTotal: 1204 },
          loadedCount: 25,
        })}
      />,
    );
    expect(within(bar()).getByText("All 1,204 selected")).toBeInTheDocument();
    expect(
      within(bar()).getByRole("button", { name: "Approve (1,204)" }),
    ).toBeInTheDocument();
    expect(
      within(bar()).getByRole("button", { name: "Clear selection" }),
    ).toBeInTheDocument();
  });

  it("V4 BLK-03 [unit] the action context carries the scope and the exact total", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <BulkBar
        {...base({
          selection: { mode: "all-matching", matchingTotal: 1204 },
          actions: [approve(onSelect)],
        })}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Approve (1,204)" }));
    expect(onSelect).toHaveBeenCalledWith({
      scope: "all-matching",
      count: 1204,
      matchingTotal: 1204,
    });
  });

  it("V5 BLK-04 [unit][lint] four actions do not compile; there is no primary or variant prop", () => {
    typeOnly(() => (
      <BulkBar
        {...base()}
        // @ts-expect-error at most three actions
        actions={[approve(), block(), approve(), approve()]}
      />
    ));
    typeOnly(() => (
      // @ts-expect-error no variant prop
      <BulkBar {...base()} variant="primary" />
    ));
    typeOnly(() => (
      // @ts-expect-error no sticky or position prop
      <BulkBar {...base()} sticky />
    ));
    renderWithProviders(<BulkBar {...base()} />);
    for (const b of within(bar()).getAllByRole("button")) {
      expect(b).not.toHaveAttribute("data-variant", "primary");
    }
  });

  it("V5 BLK-04 [unit] two destructive actions log a dev warning", () => {
    renderWithProviders(
      <BulkBar
        {...base({
          actions: [block()],
          overflow: [{ ...block(), id: "remove", label: "Remove" }],
        })}
      />,
    );
    expect(
      warns.mock.calls.some((c: unknown[]) =>
        /at most one destructive/.test(String(c[0])),
      ),
    ).toBe(true);
  });

  it("V6 BLK-05 [unit][keyboard] destructive calls onRequestConfirm, never onSelect; Delete and Backspace do nothing; reversible runs at once", async () => {
    const onSelect = vi.fn();
    const onRequestConfirm = vi.fn();
    const { user } = renderWithProviders(
      <BulkBar
        {...base({ actions: [approve(onSelect), block(onRequestConfirm)] })}
      />,
    );
    const blockButton = screen.getByRole("button", { name: "Block" });
    blockButton.focus();
    await user.keyboard("{Delete}{Backspace}");
    expect(onRequestConfirm).not.toHaveBeenCalled();
    await user.click(blockButton);
    expect(onRequestConfirm).toHaveBeenCalledTimes(1);
    expect(onRequestConfirm).toHaveBeenCalledWith({ scope: "rows", count: 12 });
    expect(onSelect).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Approve (12)" }));
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it("V7 CC-42 G-62 [unit] a running action shows a spinner after 300 ms, others are aria-disabled, the selection stays", () => {
    vi.useFakeTimers();
    renderWithProviders(<BulkBar {...base({ busyActionId: "approve" })} />);
    const approveButton = screen.getByRole("button", { name: /Approve/ });
    const blockButton = screen.getByRole("button", { name: "Block" });
    expect(bar()).toHaveAttribute("aria-busy", "true");
    expect(bar()).toHaveAttribute("data-loading");
    expect(approveButton).toHaveAttribute("aria-busy", "true");
    expect(approveButton).toHaveAttribute("data-loading");
    expect(blockButton).toHaveAttribute("aria-disabled", "true");
    expect(blockButton).toHaveAttribute("data-disabled");
    const spinner = approveButton.querySelector('[data-slot="spinner"]');
    expect(spinner).toHaveClass("invisible");
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(spinner).not.toHaveClass("invisible");
    expect(within(bar()).getByText("12 selected")).toBeInTheDocument();
  });

  it("V7 CC-42 [unit] a busy bar ignores clicks on the other actions", async () => {
    const onRequestConfirm = vi.fn();
    const { user } = renderWithProviders(
      <BulkBar
        {...base({
          busyActionId: "approve",
          actions: [approve(), block(onRequestConfirm)],
        })}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Block" }));
    expect(onRequestConfirm).not.toHaveBeenCalled();
  });

  it("V7 CC-23(6) [unit] a promise from onSelect keeps the action loading until it settles", async () => {
    let settle: () => void = noop;
    const onSelect = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          settle = resolve;
        }),
    );
    const { user } = renderWithProviders(
      <BulkBar {...base({ actions: [approve(onSelect)] })} />,
    );
    const button = screen.getByRole("button", { name: "Approve (12)" });
    await user.click(button);
    expect(button).toHaveAttribute("aria-busy", "true");
    await act(async () => {
      settle();
    });
    expect(button).not.toHaveAttribute("aria-busy");
  });

  it("V8 BLK-09 CC-27 [axe] an unavailable action stays visible, is focusable and aria-disabled, and does not run", async () => {
    const onSelect = vi.fn();
    const { user, container } = renderWithProviders(
      <BulkBar
        {...base({
          headerCheckbox: <input type="checkbox" aria-label="Selection" />,
          actions: [
            {
              ...approve(onSelect),
              unavailable: { reason: "Requires governance:write" },
            },
            block(),
          ],
        })}
      />,
    );
    const button = screen.getByRole("button", { name: "Approve (12)" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-unavailable");
    await user.tab();
    await user.tab();
    expect(button).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires governance:write",
    );
    await user.click(button);
    expect(onSelect).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 BLK-07 [keyboard] Escape inside the bar calls onClear", async () => {
    const onClear = vi.fn();
    const { user } = renderWithProviders(<BulkBar {...base({ onClear })} />);
    screen.getByRole("button", { name: "Block" }).focus();
    await user.keyboard("{Escape}");
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it("V9 BLK-07 [keyboard] Escape while focus is inside escapeScopeRef calls onClear once", async () => {
    const onClear = vi.fn();
    function Scene(): ReactNode {
      const scope = useRef<HTMLDivElement>(null);
      return (
        <div ref={scope}>
          <input aria-label="Row" />
          <BulkBar {...base({ onClear, escapeScopeRef: scope })} />
        </div>
      );
    }
    const { user } = renderWithProviders(<Scene />);
    screen.getByRole("textbox", { name: "Row" }).focus();
    await user.keyboard("{Escape}");
    expect(onClear).toHaveBeenCalledTimes(1);
    onClear.mockClear();
    screen.getByRole("button", { name: "Block" }).focus();
    await user.keyboard("{Escape}");
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it("V9 BLK-07 [unit] a resetKey change calls onClear, the first render does not", () => {
    const onClear = vi.fn();
    const { rerender } = renderWithProviders(
      <BulkBar {...base({ onClear, resetKey: "q=a" })} />,
    );
    expect(onClear).not.toHaveBeenCalled();
    rerender(<BulkBar {...base({ onClear, resetKey: "q=a" })} />);
    expect(onClear).not.toHaveBeenCalled();
    rerender(<BulkBar {...base({ onClear, resetKey: "q=b" })} />);
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it("V9 BLK-01 [keyboard] Tab follows DOM order: checkbox, offer, actions, overflow", async () => {
    const { user } = renderWithProviders(
      <BulkBar
        {...base({
          selection: { mode: "rows", count: 25, matchingTotal: 1204 },
          headerCheckbox: <input type="checkbox" aria-label="Selection" />,
          selectAllLabel: (n) => `Select all ${n} matching`,
          onSelectAllMatching: noop,
          overflow: [
            { id: "x", label: "Export", kind: "reversible", onSelect: noop },
          ],
        })}
      />,
    );
    const order = [
      "Selection",
      /Select all/,
      /Approve/,
      "Block",
      "More actions",
    ];
    for (const name of order) {
      await user.tab();
      expect(
        screen.getByRole(name === "Selection" ? "checkbox" : "button", {
          name,
        }),
      ).toHaveFocus();
    }
  });

  it("V10 BLK-08 [keyboard] appearing does not move focus; going to 0 focuses focusTargetRef", () => {
    const target = createRef<HTMLInputElement>();
    const outside = <input aria-label="Outside" />;
    const ui = (count: number): ReactElement => (
      <>
        <input ref={target} type="checkbox" aria-label="Header checkbox" />
        {outside}
        <BulkBar
          {...base({
            selection: { mode: "rows", count },
            focusTargetRef: target,
          })}
        />
      </>
    );
    const { rerender } = renderWithProviders(ui(0));
    screen.getByRole("textbox", { name: "Outside" }).focus();
    rerender(ui(2));
    expect(screen.getByRole("textbox", { name: "Outside" })).toHaveFocus();
    screen.getByRole("button", { name: "Block" }).focus();
    rerender(ui(0));
    expect(screen.queryByRole("toolbar")).toBeNull();
    expect(target.current).toHaveFocus();
  });

  it("V11 CC-12 CC-13 CC-14 [unit] ref reaches the root, className is last, style is kept", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <BulkBar
        {...base({ ref, className: "custom-x", style: { color: "red" } })}
      />,
    );
    expect(ref.current).toBe(bar());
    expect(bar().className.trim().endsWith("custom-x")).toBe(true);
    expect(bar().style.color).toBe("red");
  });

  it("V11 CC-36 [unit] messages override the default copy", () => {
    renderWithProviders(
      <BulkBar
        {...base({
          "aria-label": undefined,
          messages: {
            groupLabel: "Actions en masse",
            selectedCount: (n) => `${n} sélectionnés`,
            moreLabel: "Plus",
          },
          overflow: [
            { id: "x", label: "Export", kind: "reversible", onSelect: noop },
          ],
        })}
      />,
    );
    expect(
      screen.getByRole("toolbar", { name: "Actions en masse" }),
    ).toBeInTheDocument();
    expect(screen.getByText("12 sélectionnés")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Plus" })).toBeInTheDocument();
  });

  it("V11 CC-15 [unit] an aria-label prop names the toolbar", () => {
    renderWithProviders(
      <BulkBar {...base({ "aria-label": "Version actions" })} />,
    );
    expect(
      screen.getByRole("toolbar", { name: "Version actions" }),
    ).toBeInTheDocument();
  });

  it("BLK-06 [unit] under 720 the bar is the bottom placement; at 720 and 719 the switch happens exactly", () => {
    const { unmount } = mountAt(719, base());
    expect(bar()).toHaveAttribute("data-variant", "bottom");
    unmount();
    mountAt(720, base());
    expect(bar()).toHaveAttribute("data-variant", "header");
  });

  it("BLK-06 [unit] under 480 one action plus overflow; at 480 all actions", async () => {
    const onRequestConfirm = vi.fn();
    const props = base({
      actions: [approve(), block(onRequestConfirm)],
      overflow: [
        { id: "x", label: "Export", kind: "reversible", onSelect: noop },
      ],
    });
    const { unmount } = mountAt(479, props);
    expect(screen.queryByRole("button", { name: "Block" })).toBeNull();
    expect(
      screen.getByRole("button", { name: "More actions" }),
    ).toHaveAttribute("aria-haspopup", "menu");
    unmount();
    mountAt(480, props);
    expect(screen.getByRole("button", { name: "Block" })).toBeInTheDocument();
  });

  it("BLK-05 [unit] the overflow menu runs a reversible item at once and sends a destructive one to confirmation", async () => {
    const onSelect = vi.fn();
    const onRequestConfirm = vi.fn();
    const { user } = renderWithProviders(
      <BulkBar
        {...base({
          actions: [approve()],
          overflow: [
            { id: "export", label: "Export", kind: "reversible", onSelect },
            {
              id: "remove",
              label: "Remove selected",
              kind: "destructive",
              onRequestConfirm,
            },
          ],
        })}
      />,
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Export" }));
    expect(onSelect).toHaveBeenCalledWith({ scope: "rows", count: 12 });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Remove selected" }),
    );
    expect(onRequestConfirm).toHaveBeenCalledTimes(1);
  });

  it("BLK-09 [unit] an unavailable overflow item is aria-disabled and does not run", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <BulkBar
        {...base({
          actions: [approve()],
          overflow: [
            {
              id: "export",
              label: "Export",
              kind: "reversible",
              onSelect,
              unavailable: { reason: "Requires export permission" },
            },
          ],
        })}
      />,
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const item = await screen.findByRole("menuitem", { name: "Export" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    await user.click(item);
    expect(onSelect).not.toHaveBeenCalled();
  });

  const axeCases = [
    ["header", 800, {}],
    ["bottom", 600, {}],
    ["busy", 800, { busyActionId: "approve" }],
    [
      "all-matching",
      800,
      { selection: { mode: "all-matching", matchingTotal: 1204 } },
    ],
  ] as const;
  for (const [name, width, over] of axeCases) {
    it(`CC-45 [axe] ${name} has no violations`, async () => {
      const { container } = mountAt(width, base(over as Partial<BulkBarProps>));
      expect(await axe(container)).toHaveNoViolations();
    });
  }

  it("the header checkbox slot is rendered in the leading position", () => {
    renderWithProviders(
      <BulkBar
        {...base({
          headerCheckbox: <input type="checkbox" aria-label="Selection" />,
        })}
      />,
    );
    expect(bar().firstElementChild).toBe(
      within(bar()).getByRole("checkbox", { name: "Selection" }),
    );
  });

  it("Clear selection is offered when there is no header checkbox", async () => {
    const onClear = vi.fn();
    const { user } = renderWithProviders(<BulkBar {...base({ onClear })} />);
    await user.click(screen.getByRole("button", { name: "Clear selection" }));
    expect(onClear).toHaveBeenCalledTimes(1);
  });
});
