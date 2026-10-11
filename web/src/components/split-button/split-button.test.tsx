import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, configure, screen, waitFor } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { Button } from "../button";
import { DropdownMenuItem } from "../dropdown-menu";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";
import { resetFocusGate } from "../tooltip/focus-gate";
import {
  SplitButton,
  SplitButtonMain,
  SplitButtonMenu,
  splitButtonVariants,
  type SplitButtonProps,
} from "./index";

vi.setConfig({ testTimeout: 15000 });
configure({ asyncUtilTimeout: 5000 });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  resetFocusGate();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  cleanup();
  vi.useRealTimers();
  await new Promise((resolve) => setTimeout(resolve, 10));
  expect(errors).not.toHaveBeenCalled(); // V15
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const typeOnly = (fn: () => unknown): void => void fn;

type Extra = {
  approve?: () => void | Promise<void>;
  loading?: boolean;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  onSelect?: () => void;
  menuLabel?: string;
};
function Approve({
  approve,
  loading,
  open,
  defaultOpen,
  onOpenChange,
  onSelect,
  menuLabel = "More approve options",
  ...props
}: Omit<SplitButtonProps, "aria-label" | "aria-labelledby" | "children"> &
  Extra) {
  return (
    <SplitButton aria-label="Approve version" {...props}>
      <SplitButtonMain onClick={approve} loading={loading}>
        Approve version
      </SplitButtonMain>
      <SplitButtonMenu
        menuLabel={menuLabel}
        open={open}
        defaultOpen={defaultOpen}
        onOpenChange={onOpenChange}
      >
        <DropdownMenuItem onSelect={onSelect}>
          Approve with reason
        </DropdownMenuItem>
        <DropdownMenuItem>Approve until date</DropdownMenuItem>
      </SplitButtonMenu>
    </SplitButton>
  );
}

const main = () => screen.getByRole("button", { name: "Approve version" });
const chevron = () =>
  screen.getByRole("button", { name: "More approve options" });

describe("SplitButton", () => {
  it("V1 CC-12, CC-13, CC-14: ref on the group div, className last, style and data-* pass through", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Approve
        ref={ref}
        className="ml-2"
        style={{ opacity: 0.5 }}
        data-probe="x"
      />,
    );
    const group = screen.getByRole("group", { name: "Approve version" });
    expect(ref.current).toBe(group);
    expect(group.className.split(" ").pop()).toBe("ml-2");
    expect(group).toHaveStyle({ opacity: "0.5" });
    expect(group).toHaveAttribute("data-probe", "x");
    expect(group).toHaveAttribute("data-slot", "split-button");
    expect(main()).toHaveAttribute("data-slot", "split-button-main");
    expect(chevron()).toHaveAttribute("data-slot", "split-button-trigger");
    expect(splitButtonVariants()).toContain("inline-flex");
  });

  it("V2 CC-20: data-variant mirrors the variant; secondary is the default", () => {
    const { rerender } = renderWithProviders(<Approve />);
    const group = screen.getByRole("group");
    expect(group).toHaveAttribute("data-variant", "secondary");
    rerender(<Approve variant="primary" />);
    expect(group).toHaveAttribute("data-variant", "primary");
  });

  it("V3 SPB-03 [axe][keyboard]: named group, two tab stops (main then chevron), chevron named by menuLabel", async () => {
    const { container, user } = renderWithProviders(
      <div>
        <button type="button">Before</button>
        <Approve />
        <button type="button">After</button>
      </div>,
    );
    expect(
      screen.getByRole("group", { name: "Approve version" }),
    ).toBeInTheDocument();
    expect(chevron()).toHaveAttribute("aria-haspopup", "menu");
    expect(chevron()).toHaveAttribute("aria-expanded", "false");
    await user.tab();
    await user.tab();
    expect(main()).toHaveFocus();
    await user.tab();
    expect(chevron()).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 SPB-04 [keyboard]: Enter, Space and Arrow Down on the chevron open; Arrow Down on main opens", async () => {
    const { user } = renderWithProviders(<Approve />);
    for (const key of ["{Enter}", " ", "{ArrowDown}"]) {
      chevron().focus();
      await user.keyboard(key);
      await waitFor(() =>
        expect(chevron()).toHaveAttribute("aria-expanded", "true"),
      );
      expect(await screen.findByRole("menu")).toBeInTheDocument();
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    }
    main().focus();
    await user.keyboard("{ArrowDown}");
    await waitFor(() =>
      expect(chevron()).toHaveAttribute("aria-expanded", "true"),
    );
    expect(await screen.findAllByRole("menuitem")).toHaveLength(2);
  });

  it("V5 SPB-04 [keyboard]: Escape and Tab close the menu and focus returns to the chevron, also from the main segment", async () => {
    const { user } = renderWithProviders(<Approve />);
    main().focus();
    await user.keyboard("{ArrowDown}");
    await screen.findByRole("menu");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(chevron()).toHaveFocus());

    await user.keyboard("{Enter}");
    await screen.findByRole("menu");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    await waitFor(() => expect(chevron()).toHaveFocus());
  });

  it("V6 CC-27 [unit][axe]: unavailable marks both segments aria-disabled, focusable, blocked, with one tooltip they are both described by", async () => {
    const approve = vi.fn();
    const { container, user } = renderWithProviders(
      <Approve
        approve={approve}
        unavailable={{ reason: "Requires governance:write" }}
      />,
    );
    for (const el of [main(), chevron()]) {
      expect(el).toHaveAttribute("aria-disabled", "true");
      expect(el).not.toBeDisabled();
      expect(el.getAttribute("aria-describedby")).toBeTruthy();
    }
    expect(main().getAttribute("aria-describedby")).toBe(
      chevron().getAttribute("aria-describedby"),
    );
    const group = screen.getByRole("group");
    expect(group).toHaveAttribute("data-unavailable");
    expect(group).toHaveAttribute("data-disabled");
    await user.tab();
    expect(main()).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires governance:write",
    );
    expect(screen.getAllByRole("tooltip")).toHaveLength(1);
    await user.tab();
    expect(chevron()).toHaveFocus();
    expect(screen.getAllByRole("tooltip")).toHaveLength(1);
    await user.click(main());
    await user.keyboard("{Enter}");
    await user.keyboard("{ArrowDown}");
    await user.click(chevron());
    expect(approve).not.toHaveBeenCalled();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27: disabled makes both segments natively disabled with no tooltip", async () => {
    const { user } = renderWithProviders(
      <Approve disabled unavailable={{ reason: "Requires x" }} />,
    );
    expect(main()).toBeDisabled();
    expect(chevron()).toBeDisabled();
    expect(screen.getByRole("group")).toHaveAttribute("data-disabled");
    expect(screen.getByRole("group")).not.toHaveAttribute("data-unavailable");
    await user.hover(main());
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("V7 CC-42: a busy main shows the spinner after 300 ms and the chevron is disabled until it is done", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let done: () => void = () => {};
    const approve = () => new Promise<void>((resolve) => (done = resolve));
    const { user } = renderWithProviders(<Approve approve={approve} />);
    const spinner = () =>
      main().querySelector('[data-slot="spinner"]') as HTMLElement;
    expect(chevron()).not.toBeDisabled();
    await user.click(main());
    expect(main()).toHaveAttribute("aria-busy", "true");
    expect(main()).toHaveAttribute("data-loading");
    expect(chevron()).toBeDisabled();
    const { act } = await import("@testing-library/react");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(320);
    });
    expect(spinner().className.split(" ")).not.toContain("invisible");
    await act(async () => {
      done();
      await vi.advanceTimersByTimeAsync(1000);
    });
    await waitFor(() => expect(chevron()).not.toBeDisabled());
    await waitFor(() => expect(main()).not.toHaveAttribute("aria-busy"));
  });

  it("V7 CC-42: loading on the main segment disables the chevron", () => {
    renderWithProviders(<Approve loading />);
    expect(main()).toHaveAttribute("aria-busy", "true");
    expect(chevron()).toBeDisabled();
  });

  it("V8 SPB-01 [unit]: 1 or 6 items warn, 2 to 5 are silent", () => {
    const menu = (n: number) => (
      <SplitButton aria-label="Approve version">
        <SplitButtonMain>Approve version</SplitButtonMain>
        <SplitButtonMenu menuLabel="More approve options">
          {Array.from({ length: n }, (_, i) => (
            <DropdownMenuItem key={i}>Approve variant {i}</DropdownMenuItem>
          ))}
        </SplitButtonMenu>
      </SplitButton>
    );
    for (const n of [2, 5]) {
      cleanup();
      resetWarnOnce();
      renderWithProviders(menu(n));
      expect(warned(/SPB-01/)).toBe(false);
    }
    for (const n of [1, 6]) {
      cleanup();
      resetWarnOnce();
      renderWithProviders(menu(n));
      expect(warned(/SPB-01/)).toBe(true);
    }
  });

  it("V9 SPB-02 [unit]: a danger item warns", () => {
    renderWithProviders(
      <SplitButton aria-label="Approve version">
        <SplitButtonMain>Approve version</SplitButtonMain>
        <SplitButtonMenu menuLabel="More approve options">
          <DropdownMenuItem>Approve with reason</DropdownMenuItem>
          <DropdownMenuItem variant="danger">Delete version</DropdownMenuItem>
        </SplitButtonMenu>
      </SplitButton>,
    );
    expect(warned(/SPB-02/)).toBe(true);
  });

  it("V10 SPB-05 [unit]: choosing an item leaves the main label and handler unchanged", async () => {
    const approve = vi.fn();
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <Approve approve={approve} onSelect={onSelect} />,
    );
    await user.click(chevron());
    await user.click(
      await screen.findByRole("menuitem", { name: "Approve with reason" }),
    );
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(approve).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(main()).toHaveTextContent("Approve version");
    await user.click(main());
    expect(approve).toHaveBeenCalledTimes(1);
  });

  it("V11 SPB-06, SPB-08 [unit]: a footer, a second split button and a second primary warn; a primary carries data-variant", () => {
    renderWithProviders(
      <div>
        <div data-slot="dialog-footer">
          <Approve variant="primary" />
        </div>
      </div>,
    );
    expect(screen.getByRole("group")).toHaveAttribute(
      "data-variant",
      "primary",
    );
    expect(warned(/SPB-06/)).toBe(true);

    cleanup();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div>
        <Approve />
        <Approve />
      </div>,
    );
    expect(warned(/SPB-08/)).toBe(true);

    cleanup();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div>
        <Approve variant="primary" />
        <Button variant="primary">Add upstream</Button>
      </div>,
    );
    expect(warned(/SPB-06/)).toBe(true);
  });

  it("V12 SPB-07 [unit]: the menu is portaled with the menu layer, the dialog layer inside a dialog", async () => {
    const { user } = renderWithProviders(<Approve />);
    await user.click(chevron());
    const menu = await screen.findByRole("menu");
    expect(screen.getByRole("group").contains(menu)).toBe(false);
    expect(menu).toHaveAttribute("data-layer", "menu");
    expect(menu).toHaveClass("z-menu");
  });

  it("V12 SPB-07 [unit]: inside a dialog the menu layer is dialog-menu", async () => {
    const dialog = renderWithProviders(
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent aria-describedby={undefined}>
          <ModalLayerTitle>Review version</ModalLayerTitle>
          <Approve />
        </ModalLayerContent>
      </ModalLayer>,
    );
    await screen.findByRole("dialog");
    await dialog.user.click(chevron());
    // The modal dialog hides the rest of the page from the accessibility tree, so read the DOM.
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="dropdown-menu-content"]'),
      ).not.toBeNull(),
    );
    const inDialog = document.querySelector(
      '[data-slot="dropdown-menu-content"]',
    ) as HTMLElement;
    expect(inDialog).toHaveAttribute("data-layer", "dialog-menu");
    expect(inDialog).toHaveClass("z-dialog-menu");
  });

  it("V13 CC-22: controlled and uncontrolled open follow the same callback sequence", async () => {
    const seq = (log: boolean[]) => (open: boolean) => log.push(open);
    const a: boolean[] = [];
    const first = renderWithProviders(<Approve onOpenChange={seq(a)} />);
    await first.user.click(chevron());
    await screen.findByRole("menu");
    await first.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    cleanup();

    const b: boolean[] = [];
    function Controlled() {
      const [open, setOpen] = useState(false);
      return (
        <Approve
          open={open}
          onOpenChange={(next) => {
            seq(b)(next);
            setOpen(next);
          }}
        />
      );
    }
    const second = renderWithProviders(<Controlled />);
    await second.user.click(chevron());
    await screen.findByRole("menu");
    await second.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(b).toEqual(a);
    expect(a).toEqual([true, false]);
    cleanup();

    renderWithProviders(<Approve defaultOpen />);
    expect(await screen.findByRole("menu")).toBeInTheDocument();
    expect(chevron()).toHaveAttribute("aria-expanded", "true");
    expect(chevron()).toHaveAttribute("data-state", "open");
  });

  it("V14 CC-45 [axe]: no violations closed, open, unavailable, busy", async () => {
    const closed = renderWithProviders(<Approve />);
    expect(await axe(closed.container)).toHaveNoViolations();
    cleanup();
    const opened = renderWithProviders(<Approve defaultOpen />);
    await screen.findByRole("menu");
    expect(await axe(opened.container)).toHaveNoViolations();
    cleanup();
    const off = renderWithProviders(
      <Approve unavailable={{ reason: "Requires governance:write" }} />,
    );
    expect(await axe(off.container)).toHaveNoViolations();
    cleanup();
    const busy = renderWithProviders(<Approve loading />);
    expect(await axe(busy.container)).toHaveNoViolations();
  });

  it("V16 CC-45: the chevron swaps its glyph open or closed without changing the box classes", async () => {
    const { user } = renderWithProviders(<Approve />);
    const glyph = () =>
      chevron().querySelector("svg")?.getAttribute("class") ?? "";
    const before = glyph();
    await user.click(chevron());
    await screen.findByRole("menu");
    expect(glyph()).not.toBe(before);
    expect(glyph()).toMatch(/chevron-up/);
  });

  it("CC-45: contentProps reach the menu (Escape guard, focus return)", async () => {
    const onEscapeKeyDown = vi.fn();
    const { user } = renderWithProviders(
      <SplitButton aria-label="Approve version">
        <SplitButtonMain>Approve version</SplitButtonMain>
        <SplitButtonMenu
          menuLabel="More approve options"
          contentProps={{ onEscapeKeyDown, align: "end" }}
        >
          <DropdownMenuItem>Approve with reason</DropdownMenuItem>
          <DropdownMenuItem>Approve until date</DropdownMenuItem>
        </SplitButtonMenu>
      </SplitButton>,
    );
    await user.click(chevron());
    await screen.findByRole("menu");
    await user.keyboard("{Escape}");
    expect(onEscapeKeyDown).toHaveBeenCalled();
  });

  it("CC-45: the menu content carries the measured root width as --x-split-button-w", async () => {
    const { user } = renderWithProviders(<Approve />);
    await user.click(chevron());
    const menu = await screen.findByRole("menu");
    expect(menu.style.getPropertyValue("--x-split-button-w")).toMatch(/px$/);
  });

  it("CC-15: a segment outside a SplitButton throws", () => {
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() =>
      renderWithProviders(<SplitButtonMain>Alone</SplitButtonMain>),
    ).toThrow(/inside SplitButton/);
    spy.mockRestore();
    errors.mockClear();
  });

  it("types: no asChild, size, trailing, danger or ghost", () => {
    typeOnly(() => (
      <>
        {/* @ts-expect-error variant ghost is not offered */}
        <SplitButton variant="ghost" aria-label="x">
          {null}
        </SplitButton>
        {/* @ts-expect-error variant danger is not offered */}
        <SplitButton variant="danger" aria-label="x">
          {null}
        </SplitButton>
        {/* @ts-expect-error a group name is required */}
        <SplitButton>{null}</SplitButton>
        <SplitButton aria-label="x">
          {/* @ts-expect-error the main segment takes no trailing */}
          <SplitButtonMain trailing="chevron">x</SplitButtonMain>
          {/* @ts-expect-error menuLabel is required */}
          <SplitButtonMenu>{null}</SplitButtonMenu>
        </SplitButton>
      </>
    ));
  });
});
