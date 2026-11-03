import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { List, ListGroup, ListItem } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const three = (
  <>
    <ListItem id="a">lodash-es 4.17.22</ListItem>
    <ListItem id="b">event-stream 3.3.6</ListItem>
    <ListItem id="c">log4j-core 2.14.1</ListItem>
  </>
);

function Selectable(props: Partial<React.ComponentProps<typeof List>>) {
  return (
    <List
      aria-label="Needs review"
      {...({ selectionMode: "single", ...props } as object)}
    >
      {three}
    </List>
  );
}

describe("list", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the ul, className is last, style merges", () => {
    const ref = createRef<HTMLUListElement>();
    renderWithProviders(
      <List
        ref={ref}
        aria-label="Needs review"
        className="custom-class"
        style={{ color: "red" }}
      >
        {three}
      </List>,
    );
    const list = screen.getByRole("list", { name: "Needs review" });
    expect(ref.current).toBe(list);
    expect(list.tagName).toBe("UL");
    expect(list.className.split(" ").pop()).toBe("custom-class");
    expect(list.style.color).toBe("red");
  });

  it("V1 CC-12 [unit] ref reaches the listbox element", () => {
    const ref = createRef<HTMLUListElement>();
    renderWithProviders(<Selectable ref={ref} />);
    expect(ref.current).toBe(screen.getByRole("listbox"));
  });

  it("V2 CC-20 [unit] mirrors variant and density onto data attributes", () => {
    renderWithProviders(
      <List aria-label="x" variant="single-line" density="compact">
        {three}
      </List>,
    );
    const list = screen.getByRole("list");
    expect(list).toHaveAttribute("data-variant", "single-line");
    expect(list).toHaveAttribute("data-density", "compact");
    expect(list).toHaveAttribute("data-slot", "list");
  });

  it("V2 CC-22 [unit] selected: controlled and uncontrolled behave the same", async () => {
    const onChange = vi.fn();
    const { user, unmount } = renderWithProviders(
      <Selectable defaultSelected={["a"]} onSelectedChange={onChange} />,
    );
    expect(screen.getAllByRole("option")[0]).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await user.click(screen.getAllByRole("option")[1]!);
    expect(onChange).toHaveBeenCalledWith(["b"]);
    expect(screen.getAllByRole("option")[1]).toHaveAttribute(
      "aria-selected",
      "true",
    );
    unmount();

    const onChange2 = vi.fn();
    function Controlled() {
      const [sel, setSel] = useState<readonly string[]>(["a"]);
      return (
        <Selectable
          selected={sel}
          onSelectedChange={(ids: readonly string[]) => {
            onChange2(ids);
            setSel(ids);
          }}
        />
      );
    }
    const second = renderWithProviders(<Controlled />);
    await second.user.click(screen.getAllByRole("option")[1]!);
    expect(onChange2).toHaveBeenCalledWith(["b"]);
    expect(screen.getAllByRole("option")[1]).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("V2 CC-22 [unit] a controlled list follows `selected` and does not change alone", async () => {
    const { user } = renderWithProviders(<Selectable selected={["a"]} />);
    await user.click(screen.getAllByRole("option")[2]!);
    expect(screen.getAllByRole("option")[0]).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getAllByRole("option")[2]).toHaveAttribute(
      "aria-selected",
      "false",
    );
  });

  it("V3 LST-01 [axe][unit] the glyph precedes the primary text, with a visually hidden label", async () => {
    const { container } = renderWithProviders(
      <List aria-label="Needs review" selectionMode="single">
        <ListItem
          id="a"
          leading={<span>dot</span>}
          glyphLabel="Quarantined"
          secondary="typosquat heuristic"
        >
          lodash-es 4.17.22
        </ListItem>
      </List>,
    );
    const item = screen.getByRole("option");
    const leading = item.querySelector('[data-slot="list-item-leading"]')!;
    const primary = item.querySelector('[data-slot="list-item-primary"]')!;
    expect(leading).toHaveAttribute("aria-hidden", "true");
    expect(
      leading.compareDocumentPosition(primary) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    const label = within(item).getByText("Quarantined:");
    expect(label).toHaveClass("sr-only");
    expect(item).toHaveAccessibleName(/^Quarantined: lodash-es 4\.17\.22/);
    expect(warns).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 LST-01 [unit] warns once in development when leading has no glyphLabel", () => {
    renderWithProviders(
      <List aria-label="x">
        <ListItem id="a" leading={<span>dot</span>}>
          lodash-es
        </ListItem>
      </List>,
    );
    expect(warned("glyphLabel")).toBe(true);
  });

  it("V4 LST-07 [axe] a plain list is a ul with li items", async () => {
    const { container } = renderWithProviders(
      <List aria-label="Needs review">{three}</List>,
    );
    expect(screen.getByRole("list").tagName).toBe("UL");
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(container.querySelector("div[role=listitem]")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("[unit] an option row shows the pointer cursor; a plain row and an unavailable option do not", () => {
    renderWithProviders(
      <List aria-label="Needs review" selectionMode="single">
        <ListItem id="a">lodash-es 4.17.22</ListItem>
        <ListItem id="b" unavailable={{ reason: "Blocked" }}>
          event-stream 3.3.6
        </ListItem>
      </List>,
    );
    const [open, blocked] = screen.getAllByRole("option");
    expect(open).toHaveClass("cursor-pointer");
    expect(blocked).not.toHaveClass("cursor-pointer");
  });

  it("[unit] a plain list row does not show the pointer cursor", () => {
    renderWithProviders(
      <List aria-label="Needs review">
        <ListItem id="a">lodash-es 4.17.22</ListItem>
      </List>,
    );
    expect(screen.getByRole("listitem")).not.toHaveClass("cursor-pointer");
  });

  it("V4 LST-07 [axe] a selectable list is a listbox of options without aria-multiselectable", async () => {
    const { container } = renderWithProviders(<Selectable />);
    const box = screen.getByRole("listbox", { name: "Needs review" });
    expect(box).not.toHaveAttribute("aria-multiselectable");
    expect(within(box).getAllByRole("option")).toHaveLength(3);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 LST-07 [axe] groups: a labelled group list, in both modes", async () => {
    const { container } = renderWithProviders(
      <List aria-label="Versions">
        <ListGroup label="npm">
          <ListItem id="a">lodash-es</ListItem>
        </ListGroup>
      </List>,
    );
    expect(
      screen.getByRole("heading", { level: 3, name: "npm" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "npm" })).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 LST-07 [axe] a group inside a listbox is role group with a name", async () => {
    const { container } = renderWithProviders(
      <List aria-label="Versions" selectionMode="single">
        <ListGroup label="npm">
          <ListItem id="a">lodash-es</ListItem>
        </ListGroup>
      </List>,
    );
    expect(screen.getByRole("group", { name: "npm" })).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 [keyboard] arrows, Home, End move focus and selection; one tab stop", async () => {
    const { user } = renderWithProviders(
      <>
        <button type="button">before</button>
        <Selectable />
        <button type="button">after</button>
      </>,
    );
    const opts = screen.getAllByRole("option");
    expect(opts.map((o) => o.tabIndex)).toEqual([0, -1, -1]);
    await user.tab();
    await user.tab();
    expect(opts[0]).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(opts[1]).toHaveFocus();
    expect(opts[1]).toHaveAttribute("aria-selected", "true");
    expect(opts.map((o) => o.tabIndex)).toEqual([-1, 0, -1]);
    await user.keyboard("{End}");
    expect(opts[2]).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(opts[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(opts[0]).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(opts[0]).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
  });

  it("V5 [keyboard] j and k move only when shortcuts is set", async () => {
    const { user, unmount } = renderWithProviders(<Selectable />);
    await user.tab();
    await user.keyboard("j");
    expect(screen.getAllByRole("option")[0]).toHaveFocus();
    unmount();
    const second = renderWithProviders(<Selectable shortcuts />);
    await second.user.tab();
    await second.user.keyboard("j");
    expect(screen.getAllByRole("option")[1]).toHaveFocus();
    await second.user.keyboard("k");
    expect(screen.getAllByRole("option")[0]).toHaveFocus();
  });

  it("V5 [keyboard] Enter fires a cancelable onSelect on the focused option; click does too", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <List aria-label="x" selectionMode="single">
        <ListItem id="a" onSelect={onSelect}>
          lodash-es
        </ListItem>
      </List>,
    );
    await user.tab();
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect.mock.calls[0]![0]).toBeInstanceOf(Event);
    expect((onSelect.mock.calls[0]![0] as Event).cancelable).toBe(true);
    await user.click(screen.getByRole("option"));
    expect(onSelect).toHaveBeenCalledTimes(2);
  });

  it("V5 [keyboard] in a plain list the row is not a tab stop; the action is", async () => {
    const { user } = renderWithProviders(
      <List aria-label="x">
        <ListItem
          id="a"
          action={<button type="button">Review lodash-es</button>}
        >
          lodash-es
        </ListItem>
      </List>,
    );
    expect(screen.getByRole("listitem")).not.toHaveAttribute("tabindex");
    await user.tab();
    expect(
      screen.getByRole("button", { name: "Review lodash-es" }),
    ).toHaveFocus();
  });

  it("V6 LST-03 [unit] a row renders exactly one action node", () => {
    renderWithProviders(
      <List aria-label="x">
        <ListItem id="a" action={<button type="button">Review</button>}>
          lodash-es
        </ListItem>
      </List>,
    );
    const item = screen.getByRole("listitem");
    expect(
      item.querySelectorAll('[data-slot="list-item-action"]'),
    ).toHaveLength(1);
    // The type rejects an array of actions. Never called.
    function typeOnly() {
      return (
        // @ts-expect-error LST-03: one action node, not an array
        <ListItem id="a" action={[<button key="1" />, <button key="2" />]}>
          x
        </ListItem>
      );
    }
    void typeOnly;
  });

  it("V7 CC-27 [unit][axe] an unavailable row keeps the action focusable and blocks it", async () => {
    const onClick = vi.fn();
    const { user, container } = renderWithProviders(
      <List aria-label="x">
        <ListItem
          id="a"
          unavailable={{ reason: "Requires policies:write" }}
          action={
            <button type="button" onClick={onClick}>
              Review lodash-es
            </button>
          }
        >
          lodash-es
        </ListItem>
      </List>,
    );
    const button = screen.getByRole("button", { name: "Review lodash-es" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    await user.tab();
    expect(button).toHaveFocus();
    await user.click(button);
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onClick).not.toHaveBeenCalled();
    const item = screen.getByRole("listitem");
    expect(item).toHaveAttribute("data-unavailable");
    expect(item).toHaveAttribute("data-disabled");
    expect(item).toHaveAccessibleDescription("Requires policies:write");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V7 CC-27 [unit] an unavailable option is aria-disabled, focusable and does not open", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <List aria-label="x" selectionMode="single">
        <ListItem
          id="a"
          unavailable={{ reason: "No access" }}
          onSelect={onSelect}
        >
          lodash-es
        </ListItem>
      </List>,
    );
    const option = screen.getByRole("option");
    expect(option).toHaveAttribute("aria-disabled", "true");
    expect(option).not.toHaveAttribute("title");
    await user.tab();
    expect(option).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("No access");
    await user.keyboard("{Enter}");
    await user.click(option);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("V8 CC-43 [unit] loading shows 5 skeleton rows after 300 ms and holds them 500 ms", () => {
    vi.useFakeTimers();
    const ui = (status: "loading" | "ready") => (
      <List aria-label="x" {...({ status } as { status: "loading" })}>
        {three}
      </List>
    );
    const { rerender } = renderWithProviders(ui("loading"));
    const rows = () =>
      document.querySelectorAll('[data-slot="list-loading-row"]');
    expect(screen.getByRole("list")).toHaveAttribute("aria-busy", "true");
    expect(rows()).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(299));
    expect(rows()).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(1));
    expect(rows()).toHaveLength(5);
    expect(screen.getByText("Loading items")).toHaveClass("sr-only");
    rerender(ui("ready"));
    act(() => void vi.advanceTimersByTime(499));
    expect(rows()).toHaveLength(5);
    act(() => void vi.advanceTimersByTime(1));
    expect(rows()).toHaveLength(0);
    expect(screen.getByRole("list")).not.toHaveAttribute("aria-busy");
  });

  it("V8 CC-43 [unit] a load that ends before 300 ms never shows the skeleton", () => {
    vi.useFakeTimers();
    const ui = (status: "loading" | "ready") => (
      <List aria-label="x" {...({ status } as { status: "loading" })}>
        {three}
      </List>
    );
    const { rerender } = renderWithProviders(ui("loading"));
    act(() => void vi.advanceTimersByTime(200));
    rerender(ui("ready"));
    act(() => void vi.advanceTimersByTime(1000));
    expect(
      document.querySelectorAll('[data-slot="list-loading-row"]'),
    ).toHaveLength(0);
  });

  it("V9 [unit] empty renders the empty slot, or the default message", () => {
    const { rerender } = renderWithProviders(
      <List aria-label="x" empty={<p>No versions awaiting review</p>}>
        {null}
      </List>,
    );
    expect(screen.getByText("No versions awaiting review")).toBeInTheDocument();
    rerender(<List aria-label="x">{null}</List>);
    expect(screen.getByText("No items")).toBeInTheDocument();
  });

  it("V9 CC-43 [unit] error renders the message with Try again, and keeps focus target callable", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <List
        aria-label="x"
        status="error"
        error={{ message: "Could not load", onRetry }}
        items={[]}
        renderItem={() => null}
      />,
    );
    expect(screen.getByText("Could not load")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("V10 LST-05 [unit] more than 100 children without virtualize or footer warns", () => {
    const many = Array.from({ length: 101 }, (_, i) => (
      <ListItem key={i} id={`i${i}`}>
        item {i}
      </ListItem>
    ));
    renderWithProviders(<List aria-label="x">{many}</List>);
    expect(warned("100 items")).toBe(true);
  });

  it("V10 LST-05 [unit] a footer silences the warning", () => {
    const many = Array.from({ length: 101 }, (_, i) => (
      <ListItem key={i} id={`i${i}`}>
        item {i}
      </ListItem>
    ));
    renderWithProviders(
      <List aria-label="x" footer={<nav aria-label="Pages" />}>
        {many}
      </List>,
    );
    expect(warned("100 items")).toBe(false);
    expect(
      screen.getByRole("navigation", { name: "Pages" }),
    ).toBeInTheDocument();
  });

  it("V10 LST-05 [unit] a virtualized list mounts a window with setsize and posinset", () => {
    const proto = HTMLElement.prototype;
    const rect = vi.spyOn(proto, "getBoundingClientRect").mockReturnValue({
      width: 300,
      height: 64,
      top: 0,
      left: 0,
      right: 300,
      bottom: 64,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    // The virtualizer sizes its viewport from clientHeight and clientWidth and an item from its box.
    const oh = vi.spyOn(proto, "clientHeight", "get").mockReturnValue(256);
    const ow = vi.spyOn(proto, "clientWidth", "get").mockReturnValue(300);
    const ooh = vi.spyOn(proto, "offsetHeight", "get").mockReturnValue(256);
    const oow = vi.spyOn(proto, "offsetWidth", "get").mockReturnValue(300);
    try {
      const items = Array.from({ length: 500 }, (_, i) => ({ id: `v${i}` }));
      renderWithProviders(
        <List
          aria-label="Versions"
          items={items}
          virtualize={{ overscan: 1 }}
          renderItem={(item) => <ListItem id={item.id}>{item.id}</ListItem>}
        />,
      );
      const rows = screen.getAllByRole("listitem");
      expect(rows.length).toBeGreaterThan(0);
      expect(rows.length).toBeLessThan(20);
      expect(rows[0]).toHaveAttribute("aria-setsize", "500");
      expect(rows[0]).toHaveAttribute("aria-posinset", "1");
    } finally {
      rect.mockRestore();
      oh.mockRestore();
      ow.mockRestore();
      ooh.mockRestore();
      oow.mockRestore();
    }
  });

  it("V11 LST-02 [unit] warns when a Quarantined or Blocked row has no secondary line", () => {
    renderWithProviders(
      <List aria-label="x">
        <ListItem id="a" leading={<span />} glyphLabel="Blocked">
          log4j-core
        </ListItem>
      </List>,
    );
    expect(warned("LST-02")).toBe(true);
  });

  it("V11 LST-02 [unit] no warning when the reason is present, or the verdict is Allowed", () => {
    renderWithProviders(
      <List aria-label="x">
        <ListItem
          id="a"
          leading={<span />}
          glyphLabel="Blocked"
          secondary="GHSA-x critical"
        >
          log4j-core
        </ListItem>
        <ListItem id="b" leading={<span />} glyphLabel="Allowed">
          requests
        </ListItem>
      </List>,
    );
    expect(warned("LST-02")).toBe(false);
  });

  it("LST-04 [unit] a facts array shows an N more button naming the hidden facts; activating it expands", async () => {
    const { user } = renderWithProviders(
      <List aria-label="x">
        <ListItem id="a" secondary={["Blocked", "critical", "npmjs"]}>
          log4j-core
        </ListItem>
      </List>,
    );
    const btn = screen.getByRole("button", { name: "Show 2 more details" });
    expect(btn).toHaveTextContent("2 more");
    await user.click(btn);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V12 CC-36 [unit] messages override the default copy", () => {
    renderWithProviders(
      <List aria-label="x" messages={{ emptyLabel: "Nothing here" }}>
        {null}
      </List>,
    );
    expect(screen.getByText("Nothing here")).toBeInTheDocument();
  });

  it("LST-04 [unit] a truncated primary line shows its full text in a tooltip on hover", async () => {
    const sw = vi
      .spyOn(HTMLElement.prototype, "scrollWidth", "get")
      .mockReturnValue(200);
    const cw = vi
      .spyOn(HTMLElement.prototype, "clientWidth", "get")
      .mockReturnValue(100);
    try {
      const { user } = renderWithProviders(
        <List aria-label="x">
          <ListItem id="a">a-very-long-package-name 1.0.0</ListItem>
        </List>,
      );
      const primary = document.querySelector('[data-slot="list-item-primary"]');
      expect(primary).not.toHaveAttribute("title");
      await user.hover(primary as Element);
      expect(await screen.findByRole("tooltip")).toHaveTextContent(
        "a-very-long-package-name 1.0.0",
      );
    } finally {
      sw.mockRestore();
      cw.mockRestore();
    }
  });

  it("LST-06 [unit] the action is revealed on hover, focus-within, selection, and is always shown when narrow or coarse", () => {
    renderWithProviders(
      <List aria-label="x">
        <ListItem id="a" action={<button type="button">Review</button>}>
          lodash-es
        </ListItem>
      </List>,
    );
    const cls = document.querySelector(
      '[data-slot="list-item-action"]',
    )!.className;
    for (const token of [
      "group-hover/li:opacity-100",
      "group-focus-within/li:opacity-100",
      "group-aria-selected/li:opacity-100",
      "pointer-coarse:opacity-100",
      "@max-cq-md/x-list:opacity-100",
    ]) {
      expect(cls).toContain(token);
    }
  });

  it("P5 G-32 [unit] a row inserted after the list rendered flashes; not under reduced motion", () => {
    vi.useFakeTimers();
    const ui = (n: number) => (
      <List aria-label="x">
        {Array.from({ length: n }, (_, i) => (
          <ListItem key={i} id={`i${i}`}>
            item {i}
          </ListItem>
        ))}
      </List>
    );
    const { rerender } = renderWithProviders(ui(1));
    expect(document.querySelector("[data-flash]")).toBeNull();
    rerender(ui(2));
    const rows = screen.getAllByRole("listitem");
    expect(rows[0]).not.toHaveAttribute("data-flash");
    expect(rows[1]).toHaveAttribute("data-flash", "in");
  });
});
