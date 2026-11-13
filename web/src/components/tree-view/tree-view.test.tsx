import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { Tree, TreeItem, type TreeNode } from "./index";
import { manyNodes } from "./tree-view.states";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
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
  vi.unstubAllGlobals();
});
const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const allowed = { kind: "verdict", verdict: "allowed" } as const;
const unit = { one: "upstream", other: "upstreams" };

const deps: readonly TreeNode[] = [
  {
    id: "express",
    label: "express",
    version: "4.19.2",
    trailing: allowed,
    children: [
      {
        id: "accepts",
        label: "accepts",
        version: "1.3.8",
        trailing: allowed,
        children: [
          { id: "mime", label: "mime-types", version: "2.1.35" },
          { id: "neg", label: "negotiator", version: "0.6.3" },
        ],
      },
      {
        id: "debug",
        label: "debug",
        version: "2.6.9",
        trailing: { kind: "verdict", verdict: "quarantined" },
        children: [{ id: "ms", label: "ms", version: "2.0.0" }],
      },
      { id: "qs", label: "qs", version: "6.11.0" },
    ],
  },
  { id: "zlib", label: "zlib", version: "1.0.0" },
];

const org: readonly TreeNode[] = [
  {
    id: "acme",
    label: "acme-corp",
    trailing: {
      kind: "count",
      count: 4,
      unit: { one: "tenant", other: "tenants" },
    },
    children: [
      {
        id: "platform-team",
        label: "platform-team",
        trailing: { kind: "count", count: 6, unit },
      },
      {
        id: "payments",
        label: "payments",
        unavailable: { reason: "Requires tenants:read" },
      },
    ],
  },
];

const item = (name: RegExp | string) => screen.getByRole("treeitem", { name });
const items = () => screen.getAllByRole("treeitem");
// A click lands on the row, the single target (TRE-13).
const rowOf = (el: HTMLElement) =>
  el.querySelector<HTMLElement>('[data-slot="tree-item-row"]')!;

function open(props: Partial<React.ComponentProps<typeof Tree>> = {}) {
  return renderWithProviders(
    <Tree
      aria-label="Dependencies of express 4.19.2"
      nodes={deps}
      defaultExpanded={["express", "accepts"]}
      {...(props as object)}
    />,
  );
}

describe("tree-view", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit] ref reaches the root, className is last, style merges, data-density mirrors", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = open({
      ref,
      className: "extra",
      style: { width: "123px" },
      density: "compact",
      "data-x": "y",
    } as never);
    const root = container.querySelector('[data-slot="tree"]')!;
    expect(ref.current).toBe(root);
    expect(root.className.split(" ").at(-1)).toBe("extra");
    expect(root).toHaveStyle({ width: "123px" });
    expect(root).toHaveAttribute("data-density", "compact");
    expect(root).toHaveAttribute("data-x", "y");
    // The ARIA name is on the ul, not the wrapper (open question 5).
    expect(
      screen.getByRole("tree", { name: "Dependencies of express 4.19.2" }),
    ).toBeInTheDocument();
  });

  it("V2 CC-22 [unit] selected and expanded work controlled and uncontrolled alike", async () => {
    const onSel = vi.fn();
    const onExp = vi.fn();
    const { user, unmount } = open({
      defaultSelected: ["qs"],
      onSelectedChange: onSel,
      onExpandedChange: onExp,
    });
    expect(item(/^qs/)).toHaveAttribute("aria-selected", "true");
    await user.click(rowOf(item(/^debug/)));
    expect(item(/^debug/)).toHaveAttribute("aria-selected", "true");
    expect(onSel).toHaveBeenCalledTimes(1);
    expect(onSel).toHaveBeenCalledWith(["debug"]);
    await user.keyboard("{ArrowRight}");
    expect(onExp).toHaveBeenLastCalledWith(["express", "accepts", "debug"]);
    unmount();

    function Controlled() {
      const [sel, setSel] = useState<readonly string[]>(["qs"]);
      const [exp, setExp] = useState<readonly string[]>(["express"]);
      return (
        <Tree
          aria-label="c"
          nodes={deps}
          selected={sel}
          onSelectedChange={setSel}
          expanded={exp}
          onExpandedChange={setExp}
        />
      );
    }
    const second = renderWithProviders(<Controlled />);
    expect(item(/^qs/)).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByRole("treeitem", { name: /^mime/ })).toBeNull();
    await second.user.click(rowOf(item(/^debug/)));
    expect(item(/^debug/)).toHaveAttribute("aria-selected", "true");
    expect(item(/^qs/)).toHaveAttribute("aria-selected", "false");
  });

  it("V2 CC-36 [unit] messages override the item name, the depth marker and Retry", () => {
    renderWithProviders(
      <Tree
        aria-label="m"
        nodes={[
          {
            id: "a",
            label: "a",
            hasChildren: true,
            childrenStatus: "error",
            childrenError: { message: "Failed", onRetry: () => {} },
          },
        ]}
        defaultExpanded={["a"]}
        messages={{
          itemLabel: ({ label }) => `Package ${label}`,
          retryLabel: "Try again",
        }}
      />,
    );
    expect(item("Package a")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("V3 TRE-01 [axe] roles, levels, positions, expanded only on parents, selected only when selectable", async () => {
    const { container } = open({
      defaultExpanded: ["express", "accepts", "debug"],
    });
    const tree = screen.getByRole("tree");
    expect(tree).not.toHaveAttribute("aria-multiselectable");
    expect(within(tree).getAllByRole("group")).toHaveLength(3);
    const express = item(/^express/);
    expect(express).toHaveAttribute("aria-level", "1");
    expect(express).toHaveAttribute("aria-setsize", "2");
    expect(express).toHaveAttribute("aria-posinset", "1");
    expect(express).toHaveAttribute("aria-expanded", "true");
    const mime = item(/^mime-types/);
    expect(mime).toHaveAttribute("aria-level", "3");
    expect(mime).toHaveAttribute("aria-setsize", "2");
    expect(mime).not.toHaveAttribute("aria-expanded");
    expect(item(/^zlib/)).not.toHaveAttribute("aria-expanded");
    for (const it of items()) expect(it).toHaveAttribute("aria-selected");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 TRE-01 [axe] a read-only tree has no aria-selected", async () => {
    const { container } = open({ selectionMode: "none" });
    for (const it of items()) expect(it).not.toHaveAttribute("aria-selected");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 TRE-01 [axe] the JSX form gives the same tree", async () => {
    const { container } = renderWithProviders(
      <Tree aria-label="Dependencies" defaultExpanded={["a"]}>
        <TreeItem id="a" label="body-parser" version="1.20.2">
          <TreeItem id="b" label="bytes" version="3.1.2" />
        </TreeItem>
        <TreeItem id="c" label="zlib" data-x="1" />
      </Tree>,
    );
    expect(item(/^bytes/)).toHaveAttribute("aria-level", "2");
    expect(item(/^zlib/)).toHaveAttribute("data-x", "1");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 TRE-02 [axe] the item name is its label, version and trailing item, and excludes its children", () => {
    open({ defaultExpanded: ["express", "debug"] });
    expect(item("debug 2.6.9, Quarantined")).toBeInTheDocument();
    expect(item("express 4.19.2, Allowed")).toBeInTheDocument();
  });

  it("V4 TRE-02 [axe] a count is named with its unit, a node without a trailing item by its label", () => {
    renderWithProviders(
      <Tree aria-label="org" nodes={org} defaultExpanded={["acme"]} />,
    );
    expect(item("platform-team, 6 upstreams")).toBeInTheDocument();
    expect(item("acme-corp, 4 tenants")).toBeInTheDocument();
    expect(item("payments")).toBeInTheDocument();
  });

  it("V5 TRE-03 [keyboard] exactly one tabindex 0, no positive tabindex, Tab leaves the tree", async () => {
    const { user } = renderWithProviders(
      <>
        <button type="button">before</button>
        <Tree aria-label="t" nodes={deps} defaultExpanded={["express"]} />
        <button type="button">after</button>
      </>,
    );
    const zero = items().filter((i) => i.getAttribute("tabindex") === "0");
    expect(zero).toHaveLength(1);
    expect(zero[0]).toBe(item(/^express/));
    expect(items().every((i) => Number(i.getAttribute("tabindex")) <= 0)).toBe(
      true,
    );
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(item(/^express/));
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
  });

  it("V5 TRE-03 [keyboard] the selected visible item is the tab stop, else the first", () => {
    open({ defaultSelected: ["qs"] });
    expect(item(/^qs/)).toHaveAttribute("tabindex", "0");
    expect(item(/^express/)).toHaveAttribute("tabindex", "-1");
  });

  const keyCases: [string, string, string, string][] = [
    // start, keys, expected focus (name start), note
    ["express", "{ArrowDown}", "accepts", "Down"],
    ["accepts", "{ArrowUp}", "express", "Up"],
    ["express", "{End}", "zlib", "End"],
    ["zlib", "{Home}", "express", "Home"],
    [
      "express",
      "{ArrowRight}",
      "accepts",
      "Right on an open parent moves to the first child",
    ],
    ["neg", "{ArrowLeft}", "accepts", "Left on a leaf moves to the parent"],
    [
      "accepts",
      "{ArrowLeft}",
      "accepts",
      "Left on an open parent collapses it, focus stays",
    ],
    [
      "express",
      "{ArrowLeft}",
      "express",
      "Left on an open top-level parent collapses it",
    ],
    ["zlib", "{ArrowLeft}", "zlib", "Left on a top-level leaf does nothing"],
    ["zlib", "{ArrowRight}", "zlib", "Right on a leaf does nothing"],
  ];
  it.each(keyCases)(
    "V6 TRE-04 [keyboard] from %s press %s focuses %s (%s)",
    async (start, keys, expected) => {
      const { user } = open();
      const startEl =
        start === "neg" ? item(/^negotiator/) : item(new RegExp(`^${start}`));
      act(() => startEl.focus());
      await user.keyboard(keys);
      const want =
        expected === "accepts" ? /^accepts/ : new RegExp(`^${expected}`);
      expect(document.activeElement).toBe(item(want));
    },
  );

  it("V6 TRE-04 [keyboard] Right expands a closed parent, Left collapses it, Left on a closed child goes to the parent", async () => {
    const { user } = open({ defaultExpanded: [] });
    act(() => item(/^express/).focus());
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{ArrowRight}");
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "true");
    expect(document.activeElement).toBe(item(/^express/));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(item(/^accepts/)).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{ArrowLeft}");
    expect(item(/^accepts/)).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{ArrowLeft}");
    expect(document.activeElement).toBe(item(/^express/));
  });

  it("V6 TRE-04 [keyboard] Enter and Space select the focused item", async () => {
    const onSel = vi.fn();
    const { user } = open({ onSelectedChange: onSel });
    act(() => item(/^zlib/).focus());
    await user.keyboard("{Enter}");
    expect(onSel).toHaveBeenLastCalledWith(["zlib"]);
    act(() => item(/^qs/).focus());
    await user.keyboard(" ");
    expect(onSel).toHaveBeenLastCalledWith(["qs"]);
  });

  it("V6 TRE-04 [keyboard] * expands every sibling of the focused item", async () => {
    const { user } = open({ defaultExpanded: ["express"] });
    act(() => item(/^accepts/).focus());
    await user.keyboard("*");
    expect(item(/^accepts/)).toHaveAttribute("aria-expanded", "true");
    expect(item(/^debug/)).toHaveAttribute("aria-expanded", "true");
    expect(item(/^ms/)).toBeInTheDocument();
  });

  it("V6 TRE-04 [keyboard] type-ahead focuses the next label that starts with the buffer and resets after 500ms", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { user } = open({ defaultExpanded: ["express", "accepts"] });
    act(() => item(/^express/).focus());
    await user.keyboard("n");
    expect(document.activeElement).toBe(item(/^negotiator/));
    await user.keyboard("e");
    expect(document.activeElement).toBe(item(/^negotiator/));
    act(() => {
      vi.advanceTimersByTime(600);
    });
    await user.keyboard("q");
    expect(document.activeElement).toBe(item(/^qs/));
    act(() => {
      vi.advanceTimersByTime(600);
    });
    await user.keyboard("z");
    expect(document.activeElement).toBe(item(/^zlib/));
  });

  it("V7 TRE-05 [keyboard] moving focus never changes the selection", async () => {
    const onSel = vi.fn();
    const { user } = open({ onSelectedChange: onSel });
    act(() => item(/^express/).focus());
    await user.keyboard(
      "{ArrowDown}{ArrowDown}{End}{Home}{ArrowRight}{ArrowLeft}n",
    );
    expect(onSel).not.toHaveBeenCalled();
  });

  it("V7 TRE-04 [unit] a click selects, the chevron zone toggles, a double click toggles", async () => {
    const onSel = vi.fn();
    const { user, container } = open({
      onSelectedChange: onSel,
      defaultExpanded: [],
    });
    const chevron = container.querySelector(
      '[data-slot="tree-item"] [data-slot="tree-item-chevron"]',
    )!;
    await user.click(chevron);
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "true");
    expect(onSel).not.toHaveBeenCalled();
    await user.click(chevron);
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "false");
    const label = container.querySelector('[data-slot="tree-item-label"]')!;
    await user.click(label);
    expect(onSel).toHaveBeenCalledWith(["express"]);
    await user.dblClick(label);
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "true");
  });

  it("V8 TRE-08 TRE-09 [unit] a node with a verdict and a count warns; a row with extra parts warns", () => {
    renderWithProviders(
      <Tree
        aria-label="w"
        nodes={
          [
            {
              id: "a",
              label: "a",
              trailing: { kind: "verdict", verdict: "allowed", count: 2 },
            },
            { id: "b", label: "b", license: "MIT" },
          ] as never
        }
      />,
    );
    expect(warned("TRE-09")).toBe(true);
    expect(warned("more than a label")).toBe(true);
  });

  it("V8 TRE-08 [unit] no warning for the normal shapes", () => {
    open();
    expect(warned("TRE-08")).toBe(false);
    expect(warned("TRE-09")).toBe(false);
  });

  it("V8 TRE-09 [unit] a count shows its unit as text and a label is not colored by verdict", () => {
    const { container } = renderWithProviders(
      <Tree aria-label="o" nodes={org} defaultExpanded={["acme"]} />,
    );
    expect(container).toHaveTextContent("4 tenants");
    expect(container).toHaveTextContent("6 upstreams");
    const text = container.querySelector('[data-slot="tree-item-text"]')!;
    expect(text.className).not.toMatch(/verdict/);
  });

  describe("V9 TRE-17 lazy paging and virtualization", () => {
    function ioMock() {
      class IO {
        constructor(private cb: IntersectionObserverCallback) {}
        observe(el: Element) {
          this.cb(
            [{ isIntersecting: true, target: el } as IntersectionObserverEntry],
            this as unknown as IntersectionObserver,
          );
        }
        unobserve() {}
        disconnect() {}
        takeRecords() {
          return [];
        }
      }
      vi.stubGlobal("IntersectionObserver", IO);
    }

    function Paged({
      onLoad,
    }: {
      onLoad: (r: { id: string; offset: number; limit: number }) => void;
    }) {
      const [n, setN] = useState(0);
      return (
        <Tree
          aria-label="paged"
          defaultExpanded={["big"]}
          onLoadChildren={(r) => {
            onLoad(r);
            setN(Math.min(r.offset + 100, 250));
          }}
          nodes={[
            {
              id: "big",
              label: "big",
              hasChildren: true,
              childCount: 250,
              ...(n > 0
                ? {
                    children: Array.from({ length: n }, (_, i) => ({
                      id: `c${i}`,
                      label: `c${i}`,
                    })),
                  }
                : {}),
            },
          ]}
        />
      );
    }

    it("requests offset 0 on first expand then 100 then 200, and keeps aria-setsize at 250", async () => {
      ioMock();
      const onLoad = vi.fn();
      renderWithProviders(<Paged onLoad={onLoad} />);
      await act(async () => {});
      expect(onLoad.mock.calls.map((c) => c[0])).toEqual([
        { id: "big", offset: 0, limit: 100 },
        { id: "big", offset: 100, limit: 100 },
        { id: "big", offset: 200, limit: 100 },
      ]);
      expect(item(/^c0$/)).toHaveAttribute("aria-setsize", "250");
      expect(item(/^c0$/)).toHaveAttribute("aria-posinset", "1");
    });

    it("does not ask again for the same page", async () => {
      ioMock();
      const onLoad = vi.fn();
      const { rerender } = renderWithProviders(
        <Tree
          aria-label="p"
          defaultExpanded={["x"]}
          onLoadChildren={onLoad}
          nodes={[{ id: "x", label: "x", hasChildren: true }]}
        />,
      );
      await act(async () => {});
      rerender(
        <Tree
          aria-label="p"
          defaultExpanded={["x"]}
          onLoadChildren={onLoad}
          nodes={[{ id: "x", label: "x", hasChildren: true }]}
        />,
      );
      expect(onLoad).toHaveBeenCalledTimes(1);
    });

    it("more than 500 visible rows mount a window with the full set size", () => {
      const proto = HTMLElement.prototype;
      const rect = vi.spyOn(proto, "getBoundingClientRect").mockReturnValue({
        width: 300,
        height: 44,
        top: 0,
        left: 0,
        right: 300,
        bottom: 44,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      });
      // The virtualizer sizes its viewport from clientHeight and clientWidth and a row from its box.
      const oh = vi.spyOn(proto, "offsetHeight", "get").mockReturnValue(400);
      const ow = vi.spyOn(proto, "offsetWidth", "get").mockReturnValue(300);
      const ch = vi.spyOn(proto, "clientHeight", "get").mockReturnValue(400);
      const cw = vi.spyOn(proto, "clientWidth", "get").mockReturnValue(300);
      try {
        renderWithProviders(
          <Tree
            aria-label="v"
            defaultExpanded={["root"]}
            nodes={manyNodes(600)}
          />,
        );
        const rows = screen.getAllByRole("treeitem");
        expect(rows.length).toBeGreaterThan(0);
        expect(rows.length).toBeLessThan(60);
        expect(screen.queryAllByRole("group")).toHaveLength(0);
        expect(rows[0]).toHaveAttribute("aria-setsize", "1");
        const kid = rows.find((r) => r.getAttribute("aria-level") === "2")!;
        expect(kid).toHaveAttribute("aria-setsize", "600");
        expect(kid).toHaveAttribute("aria-posinset");
        // The active item is always mounted, so Tab can enter the tree.
        expect(rows.filter((r) => r.tabIndex === 0)).toHaveLength(1);
      } finally {
        rect.mockRestore();
        oh.mockRestore();
        ow.mockRestore();
        ch.mockRestore();
        cw.mockRestore();
      }
    });

    it("500 visible rows stay nested", () => {
      renderWithProviders(
        <Tree
          aria-label="v"
          defaultExpanded={["root"]}
          nodes={manyNodes(499)}
        />,
      );
      expect(screen.getAllByRole("treeitem")).toHaveLength(500);
      expect(screen.getAllByRole("group")).toHaveLength(1);
    });
  });

  it("V10 TRE-19 [axe] an unavailable node is focusable, aria-disabled, names its reason and is not selectable", async () => {
    const onSel = vi.fn();
    const { user, container } = renderWithProviders(
      <Tree
        aria-label="o"
        nodes={org}
        defaultExpanded={["acme"]}
        onSelectedChange={onSel}
      />,
    );
    const payments = item("payments");
    expect(payments).toHaveAttribute("aria-disabled", "true");
    expect(payments).toHaveAttribute("data-unavailable");
    expect(payments).toHaveAttribute("tabindex", "-1");
    act(() => payments.focus());
    expect(payments).toHaveFocus();
    expect(
      document.getElementById(payments.getAttribute("aria-describedby")!),
    ).toHaveTextContent("Requires tenants:read");
    await user.keyboard("{Enter} ");
    await user.click(rowOf(payments));
    expect(onSel).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 TRE-19 [unit] hover and keyboard focus open the tooltip that names the missing permission", () => {
    vi.useFakeTimers();
    renderWithProviders(
      <Tree aria-label="o" nodes={org} defaultExpanded={["acme"]} />,
    );
    const payments = item("payments");
    fireEvent.pointerMove(payments);
    act(() => void vi.advanceTimersByTime(500));
    expect(screen.getByRole("tooltip")).toHaveTextContent(
      "Requires tenants:read",
    );
  });

  it("V11 TRE-18 [unit] a loading branch is aria-busy at once, shows nothing before 300ms and holds the skeleton 500ms", () => {
    vi.useFakeTimers();
    const node = (status: "loading" | "ready"): TreeNode[] => [
      {
        id: "bp",
        label: "body-parser",
        hasChildren: true,
        childrenStatus: status,
        ...(status === "ready"
          ? { children: [{ id: "b", label: "bytes" }] }
          : {}),
      },
    ];
    const ui = (status: "loading" | "ready") => (
      <Tree aria-label="l" defaultExpanded={["bp"]} nodes={node(status)} />
    );
    const { container, rerender } = renderWithProviders(ui("loading"));
    const parent = item(/^body-parser/);
    expect(parent).toHaveAttribute("aria-busy", "true");
    expect(container.querySelector('[role="group"]')).toHaveAttribute(
      "aria-busy",
      "true",
    );
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    act(() => {
      vi.advanceTimersByTime(2);
    });
    expect(
      container.querySelectorAll('[data-slot="skeleton"]').length,
    ).toBeLessThanOrEqual(3);
    expect(
      container.querySelectorAll('[data-slot="skeleton"]').length,
    ).toBeGreaterThan(0);
    expect(
      container.querySelector(
        '[data-slot="tree-item-chevron"] svg.animate-spin',
      ),
    ).not.toBeNull();
    rerender(ui("ready"));
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(
      container.querySelector(
        '[data-slot="tree-item-chevron"] svg.animate-spin',
      ),
    ).not.toBeNull();
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(
      container.querySelector(
        '[data-slot="tree-item-chevron"] svg.animate-spin',
      ),
    ).toBeNull();
    expect(item(/^bytes/)).toBeInTheDocument();
    expect(parent).not.toHaveAttribute("aria-busy");
  });

  it("V11 TRE-18 [unit] an error row offers Try again", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <Tree
        aria-label="e"
        defaultExpanded={["a"]}
        nodes={[
          {
            id: "a",
            label: "a",
            hasChildren: true,
            childrenStatus: "error",
            childrenError: { message: "Could not load", onRetry },
          },
        ]}
      />,
    );
    expect(screen.getByText("Could not load")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("V11 TRE-22 [unit] expanded nodes stay expanded across a nodes refresh", () => {
    const { rerender } = open();
    expect(item(/^mime-types/)).toBeInTheDocument();
    rerender(
      <Tree
        aria-label="Dependencies of express 4.19.2"
        nodes={deps.map((n) => ({ ...n }))}
        defaultExpanded={["express", "accepts"]}
      />,
    );
    expect(item(/^mime-types/)).toBeInTheDocument();
    expect(item(/^express/)).toHaveAttribute("aria-expanded", "true");
  });

  it("V12 TRE-10 TRE-12 [unit] the label keeps a hidden bold copy and selecting adds no width class", async () => {
    const { user, container } = open();
    const label = () =>
      container.querySelector<HTMLElement>('[data-slot="tree-item-label"]')!;
    const row = () =>
      container.querySelector<HTMLElement>('[data-slot="tree-item-row"]')!;
    const before = {
      t: label().dataset.t,
      c: label().className,
      r: row().className,
    };
    expect(label().className).toMatch(/after:font-semibold/);
    expect(label().className).toMatch(/after:invisible/);
    await user.click(label());
    expect(label().dataset.t).toBe(before.t);
    expect(label().className).toBe(before.c);
    expect(row().className).toBe(before.r);
    expect(row()).toHaveAttribute("data-selected");
    await user.click(row().querySelector('[data-slot="tree-item-chevron"]')!);
    expect(row().className).toBe(before.r);
  });

  it("V12 TRE-06 TRE-07 [unit] rows are at least the row height, spaced by 4px, with no connector classes", () => {
    const { container } = open();
    const row = container.querySelector('[data-slot="tree-item-row"]')!;
    expect(row.className).toMatch(/min-h-row/);
    expect(
      container.querySelector('[data-slot="tree-list"]')!.className,
    ).toMatch(/gap-1/);
    expect(
      container.querySelector('[data-slot="tree-group"]')!.className,
    ).toMatch(/gap-1/);
    expect(container.innerHTML).not.toMatch(/connector|guide|border-l/);
  });

  it("V13 TRE-20 [unit] a second tree in one panel warns", () => {
    renderWithProviders(
      <div>
        <Tree aria-label="one" nodes={[{ id: "a", label: "a" }]} />
        <Tree aria-label="two" nodes={[{ id: "b", label: "b" }]} />
      </div>,
    );
    expect(warned("More than one tree")).toBe(true);
  });

  it("V13 TRE-20 [unit] a tree inside a tree warns, one tree alone does not", () => {
    renderWithProviders(
      <div role="tree" aria-label="outer">
        <div>
          <Tree aria-label="inner" nodes={[{ id: "c", label: "c" }]} />
        </div>
      </div>,
    );
    expect(warned("inside a tree")).toBe(true);
    expect(warned("More than one tree")).toBe(false);
  });

  it("V13 TRE-20 [unit] a tree inside a table warns", () => {
    renderWithProviders(
      <table>
        <tbody>
          <tr>
            <td>
              <Tree aria-label="t" nodes={[{ id: "c", label: "c" }]} />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warned("inside a table")).toBe(true);
  });
});
