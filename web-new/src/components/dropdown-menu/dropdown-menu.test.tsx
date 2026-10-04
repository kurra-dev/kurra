import fs from "node:fs";
import path from "node:path";
import { createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  configure,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Icon } from "../icon";
import { KbdProvider, type KbdBinding } from "../kbd";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";
import { resetFocusGate } from "../tooltip/focus-gate";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuGroupLabel,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuRowActionsTrigger,
  DropdownMenuSearch,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  dropdownMenuItemVariants,
  type DropdownMenuMessages,
} from "./index";

// Radix portals and axe are slow under a loaded full run.
vi.setConfig({ testTimeout: 15000 });

// The floating position settles after a frame or two; a loaded machine needs more than the 1 s default.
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
  // The overlay-stack's deferred focus restore (setTimeout 0) fires inside this test.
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
  // V17 [CC-45]: nothing is logged as an error.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
  document.documentElement.removeAttribute("style");
});

// ---- fixtures ---------------------------------------------------------------

const bindings: Record<string, KbdBinding> = {
  "menu.copy": { form: "key", key: { char: "c" } },
};
const registry = {
  resolve: (id: string) => bindings[id] ?? null,
  subscribe: () => () => {},
};

const rowName = "lodash-es 4.17.22";
const rowLabel = `Actions for ${rowName}`;

type RowProps = {
  onApprove?: (event: Event) => void;
  onDelete?: (event: Event) => void;
  onRevoke?: () => void;
  onOpenChange?: (open: boolean) => void;
  open?: boolean;
  defaultOpen?: boolean;
  messages?: Partial<DropdownMenuMessages>;
  extra?: ReactNode;
};

function RowMenu({ onApprove, onDelete, onRevoke, extra, ...root }: RowProps) {
  return (
    <KbdProvider registry={registry} platform="other">
      <button type="button">Before</button>
      <DropdownMenu {...root}>
        <DropdownMenuRowActionsTrigger rowName={rowName} />
        <DropdownMenuContent align="end" aria-label="Row actions">
          <DropdownMenuItem onSelect={onApprove}>
            Approve version
          </DropdownMenuItem>
          <DropdownMenuItem>Block version</DropdownMenuItem>
          <DropdownMenuItem>
            Copy digest
            <DropdownMenuShortcut shortcut="menu.copy" />
          </DropdownMenuItem>
          <DropdownMenuItem
            unavailable={{ reason: "Requires tokens:write" }}
            onSelect={onRevoke}
          >
            Revoke token
          </DropdownMenuItem>
          {extra}
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="danger" onSelect={onDelete}>
            Delete cached copy
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <button type="button">After</button>
    </KbdProvider>
  );
}

const rowTrigger = () => screen.getByRole("button", { name: rowLabel });
const menu = () => screen.queryByRole("menu");
const content = () =>
  document.querySelector<HTMLElement>('[data-slot="dropdown-menu-content"]');
const item = (name: string) => screen.getByRole("menuitem", { name });

async function waitOpen() {
  await waitFor(() => expect(content()).not.toBeNull());
  await waitFor(() => expect(content()?.style.visibility).toBe(""));
}
async function openWith(
  user: ReturnType<typeof userEvent.setup>,
  key?: string,
) {
  if (key === undefined) await user.click(rowTrigger());
  else {
    rowTrigger().focus();
    await user.keyboard(key);
  }
  await waitOpen();
}
const closed = () => waitFor(() => expect(content()).toBeNull());
const tick = () =>
  act(() => new Promise<void>((resolve) => setTimeout(resolve, 20)));

// ---- V1, V2: ref, className, style -------------------------------------------

describe("escape hatches", () => {
  it("V1 CC-12 [unit]: ref reaches the content div and the row trigger button", async () => {
    const contentRef = createRef<HTMLDivElement>();
    const triggerRef = createRef<HTMLButtonElement>();
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger rowName={rowName} ref={triggerRef} />
        <DropdownMenuContent ref={contentRef}>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(triggerRef.current).toBe(rowTrigger());
    expect(triggerRef.current).toBeInstanceOf(HTMLButtonElement);
    await user.click(rowTrigger());
    await waitOpen();
    expect(contentRef.current).toBe(content());
    expect(contentRef.current).toBeInstanceOf(HTMLDivElement);
  });

  it("V2 CC-13 CC-14 [unit]: className is last in the merge and style reaches the elements", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger
          rowName={rowName}
          className="bg-brand"
          style={{ color: "red" }}
        />
        <DropdownMenuContent className="min-w-64" style={{ minWidth: "300px" }}>
          <DropdownMenuItem className="px-6" style={{ color: "blue" }}>
            Approve version
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(rowTrigger().className.split(" ").pop()).toBe("bg-brand");
    expect(rowTrigger().className).not.toContain("bg-bg-surface");
    expect(rowTrigger().style.color).toBe("red");
    await user.click(rowTrigger());
    await waitOpen();
    expect(content()?.className).toContain("min-w-64");
    expect(content()?.className).not.toContain("min-w-44");
    expect(content()?.style.minWidth).toBe("300px");
    expect(item("Approve version").className).toContain("px-6");
    expect(item("Approve version").className).not.toContain("px-3");
    expect(item("Approve version").style.color).toBe("blue");
  });
});

// ---- V3: state ----------------------------------------------------------------

describe("open state", () => {
  it("V3 CC-20 CC-22 [unit]: data-state and aria-expanded follow the open state", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    expect(rowTrigger()).toHaveAttribute("data-state", "closed");
    expect(rowTrigger()).toHaveAttribute("aria-expanded", "false");
    await user.click(rowTrigger());
    await waitOpen();
    expect(rowTrigger()).toHaveAttribute("data-state", "open");
    expect(rowTrigger()).toHaveAttribute("aria-expanded", "true");
    expect(rowTrigger()).toHaveAttribute("aria-haspopup", "menu");
    expect(rowTrigger()).toHaveAttribute("aria-controls", content()?.id);
    expect(content()).toHaveAttribute("data-state", "open");
    expect(content()).toHaveAttribute("data-orientation", "vertical");
  });

  it("V3 CC-22 [unit]: controlled and uncontrolled forms make the same calls", async () => {
    const uncontrolled = vi.fn();
    const first = renderWithProviders(<RowMenu onOpenChange={uncontrolled} />);
    await first.user.click(rowTrigger());
    await waitOpen();
    await first.user.keyboard("{Escape}");
    await closed();
    expect(uncontrolled.mock.calls).toEqual([[true], [false]]);
    first.unmount();

    const controlled = vi.fn();
    function Controlled() {
      const [open, setOpen] = useState(false);
      return (
        <RowMenu
          open={open}
          onOpenChange={(next) => {
            controlled(next);
            setOpen(next);
          }}
        />
      );
    }
    const second = renderWithProviders(<Controlled />);
    await second.user.click(rowTrigger());
    await waitOpen();
    await second.user.keyboard("{Escape}");
    await closed();
    expect(controlled.mock.calls).toEqual(uncontrolled.mock.calls);
  });

  it("V3 CC-22 [unit]: a controlled open that never changes stays closed", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <RowMenu open={false} onOpenChange={onOpenChange} />,
    );
    await user.click(rowTrigger());
    await tick();
    expect(content()).toBeNull();
    expect(onOpenChange).toHaveBeenCalledWith(true);
  });

  it("V3 CC-22 [unit]: defaultOpen opens uncontrolled", async () => {
    renderWithProviders(<RowMenu defaultOpen />);
    await waitOpen();
    expect(menu()).toBeInTheDocument();
  });
});

// ---- V4: dev warnings ---------------------------------------------------------

describe("dev warnings", () => {
  const names = (n: number) =>
    Array.from({ length: n }, (_, i) => `Item ${i + 1}`);
  const warned = (fragment: string) =>
    warns.mock.calls.some((call: unknown[]) =>
      String(call[0]).includes(fragment),
    );

  it("V4 MNU-02 [unit]: more than 12 items without a search field warns; with one it does not", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          {names(13).map((n) => (
            <DropdownMenuItem key={n}>{n}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(warned("12 or fewer")).toBe(true);
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuSearch aria-label="Filter" />
          {names(13).map((n) => (
            <DropdownMenuItem key={n}>{n}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(warned("12 or fewer")).toBe(false);
  });

  it("V4 MNU-02 [unit]: a row action menu of more than 7 items warns", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger rowName={rowName} />
        <DropdownMenuContent>
          {names(8).map((n) => (
            <DropdownMenuItem key={n}>{n}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(warned("7 or fewer")).toBe(true);
  });

  it("V4 MNU-09 [unit]: more than 3 groups warns", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          {[1, 2, 3, 4].map((g) => (
            <DropdownMenuGroup key={g}>
              <DropdownMenuItem>{`Group ${g}`}</DropdownMenuItem>
            </DropdownMenuGroup>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(warned("3 groups")).toBe(true);
  });

  it("V4 MNU-06 [unit]: a second submenu level is a dev error", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>Move</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuSub>
                <DropdownMenuSubTrigger>Deeper</DropdownMenuSubTrigger>
                <DropdownMenuSubContent>
                  <DropdownMenuItem>Leaf</DropdownMenuItem>
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(warned("no second submenu")).toBe(true);
  });
});

// ---- V5, V7: open, close, keys ------------------------------------------------

describe("open and close", () => {
  it("V5 MNU-03 [keyboard]: hover never opens the menu", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await user.hover(rowTrigger());
    await tick();
    expect(content()).toBeNull();
    fireEvent.pointerEnter(rowTrigger(), { pointerType: "mouse" });
    fireEvent.pointerMove(rowTrigger(), { pointerType: "mouse" });
    await tick();
    expect(content()).toBeNull();
  });

  it.each([
    ["click", undefined],
    ["Enter", "{Enter}"],
    ["Space", " "],
    ["ArrowDown", "{ArrowDown}"],
    ["ArrowUp", "{ArrowUp}"],
  ])("V5 MNU-03 [keyboard]: %s opens the menu", async (_name, key) => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, key);
    expect(menu()).toBeInTheDocument();
  });

  it("V5 MNU-03 [keyboard]: selecting an item closes the menu and focus returns to the trigger", async () => {
    const onApprove = vi.fn();
    const { user } = renderWithProviders(<RowMenu onApprove={onApprove} />);
    await openWith(user);
    await user.click(item("Approve version"));
    expect(onApprove).toHaveBeenCalledTimes(1);
    await closed();
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
  });

  it("V5 MNU-03 [keyboard]: Escape closes and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.keyboard("{Escape}");
    await closed();
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
  });

  it("V5 MNU-03 [keyboard]: an outside click on plain content closes and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.click(document.body);
    await closed();
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
  });

  it("V5 MNU-03 [keyboard]: an outside click on another control closes and leaves focus there", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.click(screen.getByRole("button", { name: "After" }));
    await closed();
    await tick();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });

  it("V5 MNU-03 [keyboard]: Tab closes and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.tab();
    await closed();
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
  });

  it("V5 MNU-03 [keyboard]: a press on the open trigger closes it once", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <RowMenu onOpenChange={onOpenChange} />,
    );
    await openWith(user);
    await user.click(rowTrigger());
    await closed();
    expect(onOpenChange.mock.calls).toEqual([[true], [false]]);
  });

  it("V5 CC-23 [unit]: preventDefault in onSelect keeps the menu open", async () => {
    const { user } = renderWithProviders(
      <RowMenu onApprove={(event) => event.preventDefault()} />,
    );
    await openWith(user);
    await user.click(item("Approve version"));
    await tick();
    expect(menu()).toBeInTheDocument();
  });
});

describe("keyboard map", () => {
  it("V7 MNU-03 [keyboard]: Enter, Space and ArrowDown focus the first item, ArrowUp the last", async () => {
    for (const [key, name] of [
      ["{Enter}", "Approve version"],
      [" ", "Approve version"],
      ["{ArrowDown}", "Approve version"],
      ["{ArrowUp}", "Delete cached copy"],
    ] as const) {
      const { user, unmount } = renderWithProviders(<RowMenu />);
      await openWith(user, key);
      await waitFor(() => expect(item(name)).toHaveFocus());
      unmount();
    }
  });

  it("V7 MNU-03 [keyboard]: arrows move and wrap, Home and End jump, unavailable items keep focus", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await waitFor(() => expect(item("Approve version")).toHaveFocus());
    await user.keyboard("{ArrowDown}");
    expect(item("Block version")).toHaveFocus();
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(item("Revoke token")).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(item("Delete cached copy")).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(item("Approve version")).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(item("Delete cached copy")).toHaveFocus();
    await user.keyboard("{Home}");
    expect(item("Approve version")).toHaveFocus();
    await user.keyboard("{End}");
    expect(item("Delete cached copy")).toHaveFocus();
  });

  it("V7 MNU-03 [keyboard]: type-ahead jumps to the matching item", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.keyboard("co");
    expect(item("Copy digest")).toHaveFocus();
  });

  it("V7 MNU-03 [keyboard]: Enter and Space activate the focused item", async () => {
    const onApprove = vi.fn();
    const { user } = renderWithProviders(<RowMenu onApprove={onApprove} />);
    await openWith(user, "{Enter}");
    await waitFor(() => expect(item("Approve version")).toHaveFocus());
    await user.keyboard("{Enter}");
    expect(onApprove).toHaveBeenCalledTimes(1);
    await closed();
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
    await user.keyboard(" ");
    await waitOpen();
    await waitFor(() => expect(item("Approve version")).toHaveFocus());
    await user.keyboard(" ");
    expect(onApprove).toHaveBeenCalledTimes(2);
  });

  it("V7 MNU-03 [keyboard]: a pointer open focuses the menu, not an item", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user);
    await waitFor(() => expect(content()).toHaveFocus());
  });
});

// ---- V6: unavailable, V11: row trigger ---------------------------------------

describe("unavailable", () => {
  it("V6 MNU-08 CC-27 [unit][axe]: an unavailable item is focusable, aria-disabled and blocks onSelect", async () => {
    const onRevoke = vi.fn();
    const { user } = renderWithProviders(<RowMenu onRevoke={onRevoke} />);
    await openWith(user, "{Enter}");
    const revoke = item("Revoke token");
    expect(revoke).toHaveAttribute("aria-disabled", "true");
    expect(revoke).toHaveAttribute("data-disabled");
    expect(revoke).toHaveAttribute("data-unavailable");
    await user.click(revoke);
    await user.keyboard("{Enter}");
    expect(onRevoke).not.toHaveBeenCalled();
    expect(menu()).toBeInTheDocument();
  });

  it("V6 MNU-08 [unit]: the reason shows in a tooltip on keyboard focus and on hover", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    await user.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}");
    expect(item("Revoke token")).toHaveFocus();
    const tip = await screen.findByRole("tooltip");
    expect(tip).toHaveTextContent("Requires tokens:write");
    expect(item("Revoke token")).toHaveAccessibleDescription(
      "Requires tokens:write",
    );
    await user.keyboard("{ArrowDown}");
    await waitFor(() => expect(screen.queryByRole("tooltip")).toBeNull());
  });

  it("V6 CC-27 [unit]: a natively disabled item is not focusable and does not select", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
          <DropdownMenuItem disabled onSelect={onSelect}>
            Off item
          </DropdownMenuItem>
          <DropdownMenuItem>Copy digest</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    await user.keyboard("{ArrowDown}");
    await user.keyboard("{ArrowDown}");
    expect(item("Off item")).not.toHaveFocus();
    expect(item("Copy digest")).toHaveFocus();
    expect(item("Off item")).toHaveAttribute("aria-disabled", "true");
    expect(item("Off item")).not.toHaveAttribute("data-unavailable");
    await user.click(item("Off item"));
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("V6 CC-27 [unit]: an unavailable row trigger blocks opening and explains why", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger
          rowName={rowName}
          unavailable={{ reason: "Requires versions:write" }}
        />
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(rowTrigger()).toHaveAttribute("aria-disabled", "true");
    await user.click(rowTrigger());
    rowTrigger().focus();
    await user.keyboard("{Enter}");
    await user.keyboard("{ArrowDown}");
    await tick();
    expect(content()).toBeNull();
    expect(rowTrigger()).toHaveFocus();
  });

  it("V6 MNU-08 [axe]: an open menu with an unavailable item has no axe violations", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user, "{Enter}");
    expect(await axe(content() as HTMLElement)).toHaveNoViolations();
  });
});

describe("row actions trigger", () => {
  it("V11 MNU-04 [axe]: named Actions for the row, visible without hover, tooltip on focus", async () => {
    const { container, user } = renderWithProviders(<RowMenu />);
    const trigger = screen.getByRole("button", {
      name: `Actions for ${rowName}`,
    });
    expect(trigger.className).not.toMatch(
      /opacity|invisible|group-hover|hidden/,
    );
    expect(trigger).toBeVisible();
    expect(await axe(container)).toHaveNoViolations();
    await user.tab();
    await user.tab();
    expect(trigger).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(rowLabel);
  });

  it("V11 MNU-04 [unit]: a plain trigger keeps its own name and is not hover-only", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button">View options</button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    const trigger = screen.getByRole("button", { name: "View options" });
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
    expect(trigger).toHaveAttribute("data-slot", "dropdown-menu-trigger");
  });
});

// ---- V8, V9: checkable items, danger -------------------------------------------

describe("checkable items and danger", () => {
  function Checks() {
    const [dense, setDense] = useState(false);
    const [sort, setSort] = useState<string | null>("name");
    return (
      <DropdownMenu>
        <DropdownMenuTrigger>View options</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuGroup>
            <DropdownMenuGroupLabel>Density</DropdownMenuGroupLabel>
            <DropdownMenuCheckboxItem
              checked={dense}
              onCheckedChange={setDense}
              onSelect={(event) => event.preventDefault()}
            >
              Compact density
            </DropdownMenuCheckboxItem>
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuRadioGroup value={sort} onValueChange={setSort}>
            <DropdownMenuRadioItem value="name">
              Sort by name
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="updated">
              Sort by updated
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    );
  }

  it("V8 MNU-09 [unit]: checkable items expose aria-checked and data-state and reserve the check slot", async () => {
    const { user } = renderWithProviders(<Checks />);
    await user.click(screen.getByRole("button", { name: "View options" }));
    await waitOpen();
    const dense = screen.getByRole("menuitemcheckbox", {
      name: "Compact density",
    });
    expect(dense).toHaveAttribute("aria-checked", "false");
    expect(dense).toHaveAttribute("data-state", "unchecked");
    expect(dense.querySelector("svg")).toBeNull();
    expect(dense.firstElementChild?.className).toContain("size-4");
    await user.click(dense);
    expect(dense).toHaveAttribute("aria-checked", "true");
    expect(dense).toHaveAttribute("data-state", "checked");
    expect(dense.querySelector("svg")).not.toBeNull();
    const byName = screen.getByRole("menuitemradio", { name: "Sort by name" });
    const byUpdated = screen.getByRole("menuitemradio", {
      name: "Sort by updated",
    });
    expect(byName).toHaveAttribute("aria-checked", "true");
    expect(byUpdated).toHaveAttribute("aria-checked", "false");
    await user.click(byUpdated);
    await closed();
  });

  it("V8 CC-22 [unit]: a radio group calls onValueChange with the chosen value", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Sort</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuRadioGroup value={null} onValueChange={onValueChange}>
            <DropdownMenuRadioItem value="name">
              Sort by name
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await user.click(screen.getByRole("button", { name: "Sort" }));
    await waitOpen();
    await user.click(
      screen.getByRole("menuitemradio", { name: "Sort by name" }),
    );
    expect(onValueChange).toHaveBeenCalledWith("name");
  });

  it("V8 MNU-09 [unit]: a group is named by its label and a separator has its role", async () => {
    const { user } = renderWithProviders(<Checks />);
    await user.click(screen.getByRole("button", { name: "View options" }));
    await waitOpen();
    expect(screen.getByRole("group", { name: "Density" })).toBeInTheDocument();
    expect(screen.getAllByRole("separator")).toHaveLength(1);
  });

  it("V8 MNU-09 [unit]: mixing icons within a group warns", () => {
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuGroup>
            <DropdownMenuItem icon={<Icon name="copy" size={16} />}>
              Copy digest
            </DropdownMenuItem>
            <DropdownMenuItem>Approve version</DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(
      warns.mock.calls.some((c: unknown[]) => String(c[0]).includes("icon")),
    ).toBe(true);
  });

  it("V9 MNU-05 [unit][keyboard]: a danger item runs the consumer callback with no default action", async () => {
    const onDelete = vi.fn();
    const { user } = renderWithProviders(<RowMenu onDelete={onDelete} />);
    await openWith(user, "{ArrowUp}");
    const danger = item("Delete cached copy");
    expect(danger).toHaveAttribute("data-variant", "danger");
    expect(danger.className).toContain("text-verdict-block");
    expect(danger.querySelector("svg")).not.toBeNull();
    await user.keyboard("{Enter}");
    expect(onDelete).toHaveBeenCalledTimes(1);
  });

  it("V9 [unit][keyboard]: highlight subtle drops the brand bar, keeps the focus ring, and icons work on links too", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem highlight="subtle" icon={<Icon name="settings" />}>
            Profile settings
          </DropdownMenuItem>
          <DropdownMenuItem
            asChild
            highlight="subtle"
            icon={<Icon name="sun" />}
          >
            <a href="#theme">Theme</a>
          </DropdownMenuItem>
          <DropdownMenuItem>Plain</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    const profile = item("Profile settings");
    expect(profile).toHaveAttribute("data-highlight", "subtle");
    expect(profile.className).toContain("data-[highlighted]:before:opacity-0");
    expect(profile.className).toContain("data-[keyboard]:focus-ring-inset");
    expect(profile.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    const link = item("Theme");
    expect(link.tagName).toBe("A");
    expect(
      link.querySelector('[data-slot="dropdown-menu-item-icon"] svg'),
    ).not.toBeNull();
    expect(item("Plain")).toHaveAttribute("data-highlight", "default");
    expect(item("Plain").className).not.toContain("before:opacity-0");
  });

  it("V9 MNU-05 [unit]: more than one danger item, or one that is not last, warns", () => {
    const flat = (fragment: string) =>
      warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem variant="danger">
            Delete cached copy
          </DropdownMenuItem>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(flat("goes last")).toBe(true);
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="danger">
            Delete cached copy
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    expect(flat("goes last")).toBe(false);
    expect(flat("separator")).toBe(false);
  });

  it("V9 MNU-05 [unit]: the variants drive the danger classes", () => {
    expect(dropdownMenuItemVariants({ variant: "danger" })).toContain(
      "data-[highlighted]:bg-verdict-block-bg",
    );
    expect(dropdownMenuItemVariants()).toContain(
      "data-[highlighted]:bg-bg-subtle",
    );
  });
});

// ---- V10: submenu ---------------------------------------------------------------

describe("submenu", () => {
  function Sub({ items = 3 }: { items?: number }) {
    return (
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>Move to tenant</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuItem>platform-team</DropdownMenuItem>
              <DropdownMenuItem>build-agents</DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          {items > 2 ? <DropdownMenuItem>Copy digest</DropdownMenuItem> : null}
        </DropdownMenuContent>
      </DropdownMenu>
    );
  }
  const subTrigger = () =>
    screen.getByRole("menuitem", { name: "Move to tenant" });

  it("V10 MNU-06 [keyboard]: ArrowRight opens the sub, ArrowLeft closes it and focus returns to the trigger", async () => {
    const { user } = renderWithProviders(<Sub />);
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(subTrigger()).toHaveFocus();
    expect(subTrigger()).toHaveAttribute("aria-haspopup", "menu");
    await user.keyboard("{ArrowRight}");
    await screen.findByRole("menuitem", { name: "platform-team" });
    await waitFor(() =>
      expect(
        screen.getByRole("menuitem", { name: "platform-team" }),
      ).toHaveFocus(),
    );
    await user.keyboard("{ArrowLeft}");
    await waitFor(() =>
      expect(
        screen.queryByRole("menuitem", { name: "platform-team" }),
      ).toBeNull(),
    );
    expect(subTrigger()).toHaveFocus();
  });

  it("V10 MNU-06 [keyboard]: hover opens the sub after 150 ms, not at 100 ms", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    renderWithProviders(<Sub />);
    await user.click(screen.getByRole("button", { name: "Open" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    await user.hover(subTrigger());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(110);
    });
    expect(
      screen.queryByRole("menuitem", { name: "platform-team" }),
    ).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60);
    });
    expect(
      screen.getByRole("menuitem", { name: "platform-team" }),
    ).toBeInTheDocument();
  });

  it("V10 MNU-06 [keyboard]: leaving the trigger before 150 ms cancels the hover open", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    renderWithProviders(<Sub />);
    await user.click(screen.getByRole("button", { name: "Open" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    await user.hover(subTrigger());
    await user.unhover(subTrigger());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
    });
    expect(
      screen.queryByRole("menuitem", { name: "platform-team" }),
    ).toBeNull();
  });

  it("V10 MNU-06 [keyboard]: a click opens the sub at once", async () => {
    const { user } = renderWithProviders(<Sub />);
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    await user.click(subTrigger());
    expect(
      await screen.findByRole("menuitem", { name: "build-agents" }),
    ).toBeInTheDocument();
  });

  it("V10 CC-22 [unit]: the sub open state is controllable and onOpenChange reports requests", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuSub open={false} onOpenChange={onOpenChange}>
            <DropdownMenuSubTrigger>Move to tenant</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuItem>platform-team</DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    await user.keyboard("{ArrowDown}{ArrowRight}");
    await tick();
    expect(onOpenChange).toHaveBeenCalledWith(true);
    expect(
      screen.queryByRole("menuitem", { name: "platform-team" }),
    ).toBeNull();
  });
});

// ---- V12: portal, layer, one menu ---------------------------------------------

describe("portal and layer", () => {
  it("V12 MNU-07 [unit]: the menu is portaled into the overlay root at the menu layer", async () => {
    const { container, user } = renderWithProviders(
      <div style={{ overflow: "hidden" }}>
        <RowMenu />
      </div>,
    );
    await openWith(user);
    expect(container.contains(content())).toBe(false);
    const root = document.querySelector("[data-overlay-root]");
    expect(root?.contains(content())).toBe(true);
    expect(content()).toHaveAttribute("data-layer", "menu");
    expect(content()?.className).toContain("z-menu");
    expect(content()).toHaveAttribute("data-overlay-kind", "menu");
  });

  it("V12 MNU-07 [unit]: inside a dialog the layer class is dialog-menu", async () => {
    function InDialog() {
      return (
        <ModalLayer kind="dialog" defaultOpen>
          <ModalLayerContent aria-describedby={undefined}>
            <ModalLayerTitle>Upstream actions</ModalLayerTitle>
            <RowMenu />
          </ModalLayerContent>
        </ModalLayer>
      );
    }
    const { user } = renderWithProviders(<InDialog />);
    await screen.findByRole("dialog");
    await user.click(rowTrigger());
    await waitOpen();
    expect(content()).toHaveAttribute("data-layer", "dialog-menu");
    expect(content()?.className).toContain("z-dialog-menu");
    expect(content()?.className).not.toMatch(/(^|\s)z-menu(\s|$)/);
  });

  it("V12 MNU-07 [unit]: opening a second menu closes the first", async () => {
    const { user } = renderWithProviders(
      <>
        <DropdownMenu>
          <DropdownMenuTrigger>First menu</DropdownMenuTrigger>
          <DropdownMenuContent aria-label="First">
            <DropdownMenuItem>Approve version</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <DropdownMenu>
          <DropdownMenuTrigger>Second menu</DropdownMenuTrigger>
          <DropdownMenuContent aria-label="Second">
            <DropdownMenuItem>Block version</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </>,
    );
    await user.click(screen.getByRole("button", { name: "First menu" }));
    await waitFor(() =>
      expect(screen.getByRole("menu", { name: "First" })).toBeInTheDocument(),
    );
    await user.click(screen.getByRole("button", { name: "Second menu" }));
    await waitFor(() =>
      expect(screen.getByRole("menu", { name: "Second" })).toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(screen.queryByRole("menu", { name: "First" })).toBeNull(),
    );
    expect(
      document.querySelectorAll('[data-slot="dropdown-menu-content"]'),
    ).toHaveLength(1);
  });

  it("V12 MNU-07 [unit]: the portaled menu carries the theme and density of the trigger", async () => {
    const { user } = renderWithProviders(<RowMenu />, {
      theme: "dark",
      density: "compact",
    });
    await openWith(user);
    expect(content()).toHaveAttribute("data-theme", "dark");
    expect(content()).toHaveAttribute("data-density", "compact");
  });
});

// ---- V13: search -----------------------------------------------------------------

describe("search", () => {
  const ecosystems = [
    "npm",
    "PyPI",
    "Maven",
    "Go",
    "Cargo",
    "NuGet",
    "OCI (Docker)",
    "Helm",
    "Terraform",
    "apt",
    "Composer",
    "RPM",
    "Alpine (apk)",
    "RubyGems",
  ];
  function Searchable({
    onQueryChange,
  }: {
    onQueryChange?: (q: string) => void;
  }) {
    return (
      <DropdownMenu>
        <DropdownMenuTrigger>Filter</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuSearch
            aria-label="Filter ecosystems"
            onQueryChange={onQueryChange}
          />
          {ecosystems.map((e) => (
            <DropdownMenuItem key={e}>{e}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    );
  }

  it("V13 MNU-02 [unit]: focus starts in the search field and typing filters by textValue, case-insensitively", async () => {
    const onQueryChange = vi.fn();
    const { user } = renderWithProviders(
      <Searchable onQueryChange={onQueryChange} />,
    );
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitOpen();
    const input = screen.getByRole("searchbox", { name: "Filter ecosystems" });
    await waitFor(() => expect(input).toHaveFocus());
    expect(screen.getAllByRole("menuitem")).toHaveLength(14);
    await user.keyboard("PY");
    expect(onQueryChange).toHaveBeenLastCalledWith("PY");
    expect(screen.getAllByRole("menuitem")).toHaveLength(1);
    expect(input).toHaveFocus();
    expect(input).toHaveValue("PY");
  });

  it("V13 MNU-02 [unit]: typing does not trigger type-ahead", async () => {
    const { user } = renderWithProviders(<Searchable />);
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitOpen();
    const input = screen.getByRole("searchbox");
    await waitFor(() => expect(input).toHaveFocus());
    await user.keyboard("r");
    expect(input).toHaveFocus();
    expect(input).toHaveValue("r");
  });

  it("V13 MNU-02 [keyboard]: ArrowDown enters the items, ArrowUp from the first returns to the search field", async () => {
    const { user } = renderWithProviders(<Searchable />);
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitOpen();
    const input = screen.getByRole("searchbox");
    await waitFor(() => expect(input).toHaveFocus());
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "npm" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "PyPI" })).toHaveFocus();
    await user.keyboard("{ArrowUp}{ArrowUp}");
    expect(input).toHaveFocus();
  });

  it("V13 MNU-02 CC-41 [unit]: No results shows when nothing matches, and Space types into the field", async () => {
    const { user } = renderWithProviders(<Searchable />);
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitOpen();
    const input = screen.getByRole("searchbox");
    await waitFor(() => expect(input).toHaveFocus());
    await user.keyboard("zzz yy");
    expect(screen.queryAllByRole("menuitem")).toHaveLength(0);
    expect(screen.getByText("No results")).toBeInTheDocument();
    expect(input).toHaveValue("zzz yy");
    await user.clear(input);
    expect(screen.getAllByRole("menuitem")).toHaveLength(14);
    expect(screen.queryByText("No results")).toBeNull();
  });

  it("V13 CC-22 [unit]: the query is controllable and defaultQuery starts it", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu defaultOpen>
        <DropdownMenuTrigger>Filter</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuSearch aria-label="Filter" defaultQuery="go" />
          <DropdownMenuItem>Go</DropdownMenuItem>
          <DropdownMenuItem>npm</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await waitOpen();
    expect(screen.getAllByRole("menuitem")).toHaveLength(1);
    await user.clear(screen.getByRole("searchbox"));
    expect(screen.getAllByRole("menuitem")).toHaveLength(2);
  });

  it("V13 MNU-02 [unit]: the result count is announced through the live region", async () => {
    const { user } = renderWithProviders(<Searchable />);
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitOpen();
    await waitFor(() => expect(screen.getByRole("searchbox")).toHaveFocus());
    await user.keyboard("helm");
    await waitFor(() => {
      const live = Array.from(document.querySelectorAll("[aria-live]"))
        .map((el) => el.textContent)
        .join("|");
      expect(live).toContain("1 result");
    });
  });
});

// ---- V14: shortcut ----------------------------------------------------------------

describe("shortcut", () => {
  it("V14 MNU-10 [unit]: the hint is aria-hidden, carries the coarse hide class and stays out of the name", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user);
    const row = item("Copy digest");
    const shortcut = row.querySelector('[data-slot="dropdown-menu-shortcut"]');
    expect(shortcut).not.toBeNull();
    const chip = shortcut?.querySelector('[data-slot="kbd"]');
    expect(chip).toHaveAttribute("aria-hidden", "true");
    expect(chip?.className).toContain("pointer-coarse:hidden");
    expect(row).toHaveAccessibleName("Copy digest");
  });

  it("V14 KBD-11 [unit]: an unavailable item shows no hint", async () => {
    const { user } = renderWithProviders(
      <KbdProvider registry={registry} platform="other">
        <DropdownMenu defaultOpen>
          <DropdownMenuTrigger>Open</DropdownMenuTrigger>
          <DropdownMenuContent>
            <DropdownMenuItem unavailable={{ reason: "Requires tokens:write" }}>
              Copy digest
              <DropdownMenuShortcut shortcut="menu.copy" />
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </KbdProvider>,
    );
    await waitOpen();
    expect(user).toBeDefined();
    expect(document.querySelector('[data-slot="kbd"]')).toBeNull();
  });
});

// ---- V15: presentation --------------------------------------------------------------

describe("presentation", () => {
  let media: ReturnType<typeof mockMatchMedia>;
  let ro: ReturnType<typeof mockResizeObserver>;
  const realGetComputedStyle = window.getComputedStyle.bind(window);
  beforeEach(() => {
    media = mockMatchMedia();
    ro = mockResizeObserver();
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
    media.restore();
    ro.restore();
  });

  function Five({ count = 5 }: { count?: number }) {
    return (
      <div data-cname="vp" data-testid="vp">
        <DropdownMenu>
          <DropdownMenuTrigger>Open</DropdownMenuTrigger>
          <DropdownMenuContent aria-label="Actions">
            {Array.from({ length: count }, (_, i) => (
              <DropdownMenuItem key={i}>{`Item ${i + 1}`}</DropdownMenuItem>
            ))}
            <DropdownMenuSeparator />
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    );
  }

  it("V15 MNU-11 [unit]: under 480 with 5 items the anchored-overlay sheet renders, with 4 items the popper form", async () => {
    const five = renderWithProviders(<Five count={5} />);
    ro.fire(screen.getByTestId("vp"), { width: 479 });
    await five.user.click(screen.getByRole("button", { name: "Open" }));
    const sheet = await screen.findByRole("dialog");
    expect(sheet).toHaveAttribute("data-slot", "dropdown-menu-content");
    expect(sheet.className).toContain("rounded-t-sheet");
    expect(sheet.querySelector('[role="menu"]')).not.toBeNull();
    expect(
      document.querySelector("[data-radix-popper-content-wrapper]"),
    ).toBeNull();
    five.unmount();
    cleanup();

    const four = renderWithProviders(<Five count={4} />);
    ro.fire(screen.getByTestId("vp"), { width: 479 });
    await four.user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(
      document.querySelector("[data-radix-popper-content-wrapper]"),
    ).not.toBeNull();
  });

  it("V15 MNU-11 [unit]: at 480 the popper form", async () => {
    const view = renderWithProviders(<Five count={5} />);
    // jsdom has no layout: give the remounted trigger's container the width the observer reports.
    vi.spyOn(screen.getByTestId("vp"), "getBoundingClientRect").mockReturnValue(
      {
        width: 480,
      } as DOMRect,
    );
    ro.fire(screen.getByTestId("vp"), { width: 480 });
    await view.user.click(screen.getByRole("button", { name: "Open" }));
    await waitOpen();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("V15 R-01 [unit]: a coarse pointer takes the sheet whatever the item count", async () => {
    media.set("(pointer: coarse)", true);
    const view = renderWithProviders(<Five count={2} />);
    await view.user.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(
      document.querySelector("[data-radix-popper-content-wrapper]"),
    ).toBeNull();
  });

  it("V15 MNU-11 [keyboard]: the sheet list reuses the item components and roves with arrows, Home and End", async () => {
    media.set("(pointer: coarse)", true);
    const view = renderWithProviders(<Five count={5} />);
    await view.user.click(screen.getByRole("button", { name: "Open" }));
    await screen.findByRole("dialog");
    const items = () => screen.getAllByRole("menuitem");
    expect(items()).toHaveLength(5);
    expect(items()[0]).toHaveAttribute("data-slot", "dropdown-menu-item");
    await view.user.keyboard("{ArrowDown}");
    expect(items()[0]).toHaveFocus();
    await view.user.keyboard("{ArrowDown}");
    expect(items()[1]).toHaveFocus();
    await view.user.keyboard("{End}");
    expect(items()[4]).toHaveFocus();
    await view.user.keyboard("{ArrowDown}");
    expect(items()[0]).toHaveFocus();
    await view.user.keyboard("{ArrowUp}");
    expect(items()[4]).toHaveFocus();
    await view.user.keyboard("{Home}");
    expect(items()[0]).toHaveFocus();
    expect(
      items().filter((el) => el.getAttribute("tabindex") === "0"),
    ).toHaveLength(1);
  });

  it("V15 MNU-03 [keyboard]: on the sheet, select closes and focus returns to the trigger; Escape closes", async () => {
    media.set("(pointer: coarse)", true);
    const onApprove = vi.fn();
    const view = renderWithProviders(<RowMenu onApprove={onApprove} />);
    await view.user.click(rowTrigger());
    await view.user.click(
      await screen.findByRole("menuitem", { name: "Approve version" }),
    );
    expect(onApprove).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
    await view.user.click(rowTrigger());
    await screen.findByRole("dialog");
    await view.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(rowTrigger()).toHaveFocus());
  });

  it("V15 MNU-08 [unit]: on the sheet an unavailable item keeps focus and blocks select", async () => {
    media.set("(pointer: coarse)", true);
    const onRevoke = vi.fn();
    const view = renderWithProviders(<RowMenu onRevoke={onRevoke} />);
    await view.user.click(rowTrigger());
    const revoke = await screen.findByRole("menuitem", {
      name: "Revoke token",
    });
    act(() => revoke.focus());
    expect(revoke).toHaveFocus();
    expect(revoke).toHaveAttribute("aria-disabled", "true");
    await view.user.keyboard("{Enter}");
    await view.user.click(revoke);
    expect(onRevoke).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("V15 MNU-06 [keyboard]: on the sheet a submenu drills in with a Back row; Back and ArrowLeft pop and focus returns to the sub trigger", async () => {
    media.set("(pointer: coarse)", true);
    const view = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent aria-label="Actions">
          <DropdownMenuItem>Approve version</DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>Move to tenant</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuItem>platform-team</DropdownMenuItem>
              <DropdownMenuItem>build-agents</DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await view.user.click(screen.getByRole("button", { name: "Open" }));
    const trigger = await screen.findByRole("menuitem", {
      name: "Move to tenant",
    });
    await view.user.click(trigger);
    const back = await screen.findByRole("button", { name: "Back" });
    await waitFor(() => expect(back).toHaveFocus());
    expect(
      screen.getByRole("menuitem", { name: "platform-team" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("menuitem", { name: "Approve version" }),
    ).toBeNull();
    await view.user.keyboard("{ArrowDown}");
    expect(
      screen.getByRole("menuitem", { name: "platform-team" }),
    ).toHaveFocus();
    await view.user.keyboard("{ArrowUp}");
    expect(screen.getByRole("button", { name: "Back" })).toHaveFocus();
    await view.user.click(screen.getByRole("button", { name: "Back" }));
    await waitFor(() =>
      expect(
        screen.getByRole("menuitem", { name: "Move to tenant" }),
      ).toHaveFocus(),
    );
    await view.user.keyboard("{ArrowRight}");
    await screen.findByRole("menuitem", { name: "build-agents" });
    await view.user.keyboard("{Escape}");
    await waitFor(() =>
      expect(
        screen.getByRole("menuitem", { name: "Move to tenant" }),
      ).toHaveFocus(),
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("V15 MNU-02 [unit]: the search filters on the sheet too", async () => {
    media.set("(pointer: coarse)", true);
    const view = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger>Filter</DropdownMenuTrigger>
        <DropdownMenuContent aria-label="Filter">
          <DropdownMenuSearch aria-label="Filter ecosystems" />
          <DropdownMenuItem>npm</DropdownMenuItem>
          <DropdownMenuItem>PyPI</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await view.user.click(screen.getByRole("button", { name: "Filter" }));
    const input = await screen.findByRole("searchbox");
    await waitFor(() => expect(input).toHaveFocus());
    await view.user.keyboard("py");
    expect(screen.getAllByRole("menuitem")).toHaveLength(1);
    await view.user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "PyPI" })).toHaveFocus();
  });

  it("V15 R-01 [unit]: the sheet is a named dialog with no axe violations", async () => {
    media.set("(pointer: coarse)", true);
    const view = renderWithProviders(<RowMenu />);
    await view.user.click(rowTrigger());
    const sheet = await screen.findByRole("dialog", { name: "Row actions" });
    expect(await axe(sheet)).toHaveNoViolations();
  });

  it("V15 R-01 [unit]: the shipped source has no !important", () => {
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

// ---- V16, V17 ----------------------------------------------------------------------

describe("messages and axe", () => {
  it("V16 CC-36 [unit]: messages override the row label, the No results copy and the Back label", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu
        messages={{
          rowActionsLabel: (n) => `Aktionen fuer ${n}`,
          noResults: "Keine Treffer",
        }}
      >
        <DropdownMenuRowActionsTrigger rowName="lodash-es" />
        <DropdownMenuContent>
          <DropdownMenuSearch aria-label="Filter" />
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    const trigger = screen.getByRole("button", {
      name: "Aktionen fuer lodash-es",
    });
    await user.click(trigger);
    await waitOpen();
    await waitFor(() => expect(screen.getByRole("searchbox")).toHaveFocus());
    await user.keyboard("zz");
    expect(screen.getByText("Keine Treffer")).toBeInTheDocument();
  });

  it("V16 CC-36 [unit]: the sheet Back label comes from messages", async () => {
    const media = mockMatchMedia({ "(pointer: coarse)": true });
    try {
      const { user } = renderWithProviders(
        <DropdownMenu messages={{ drillBackLabel: "Zurueck" }}>
          <DropdownMenuTrigger>Open</DropdownMenuTrigger>
          <DropdownMenuContent aria-label="Actions">
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>Move to tenant</DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuItem>platform-team</DropdownMenuItem>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
          </DropdownMenuContent>
        </DropdownMenu>,
      );
      await user.click(screen.getByRole("button", { name: "Open" }));
      await user.click(
        await screen.findByRole("menuitem", { name: "Move to tenant" }),
      );
      expect(
        await screen.findByRole("button", { name: "Zurueck" }),
      ).toBeInTheDocument();
    } finally {
      media.restore();
    }
  });

  it("V17 CC-45 [axe]: closed, open, checkable and unavailable states have no violations", async () => {
    const closedView = renderWithProviders(<RowMenu />);
    expect(await axe(closedView.container)).toHaveNoViolations();
    closedView.unmount();

    const open = renderWithProviders(<RowMenu defaultOpen />);
    await waitOpen();
    await tick();
    expect(await axe(open.container)).toHaveNoViolations();
    expect(await axe(content() as HTMLElement)).toHaveNoViolations();
    open.unmount();

    const checks = renderWithProviders(
      <DropdownMenu defaultOpen>
        <DropdownMenuTrigger>View options</DropdownMenuTrigger>
        <DropdownMenuContent aria-label="View options">
          <DropdownMenuCheckboxItem checked>
            Compact density
          </DropdownMenuCheckboxItem>
          <DropdownMenuCheckboxItem checked={false}>
            Show ecosystem glyphs
          </DropdownMenuCheckboxItem>
          <DropdownMenuSeparator />
          <DropdownMenuRadioGroup value="a">
            <DropdownMenuRadioItem value="a">
              Sort by name
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>,
    );
    await waitOpen();
    await tick();
    expect(await axe(content() as HTMLElement)).toHaveNoViolations();
    checks.unmount();
  });

  it("V17 CC-45 [unit]: within(content) queries work and no console.error was written", async () => {
    const { user } = renderWithProviders(<RowMenu />);
    await openWith(user);
    expect(
      within(content() as HTMLElement).getAllByRole("menuitem"),
    ).toHaveLength(5);
  });
});

describe("pseudo-locale", () => {
  it("V18 CC-36 [unit]: the row trigger name and the no results text come from the catalog", async () => {
    const view = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger rowName="lodash" />
        <DropdownMenuContent aria-label="Filter">
          <DropdownMenuSearch aria-label="Filter" />
          <DropdownMenuItem>npm</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>,
      { locale: "en-XA" },
    );
    const trigger = await screen.findByRole("button");
    await view.user.click(trigger);
    await waitOpen();
    await view.user.keyboard("zzz");
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="dropdown-menu-empty"]'),
      ).not.toBeNull(),
    );
    expect(
      untranslatedText(document.body, { allow: ["Filter", "lodash", "npm"] }),
    ).toEqual([]);
  });
});
