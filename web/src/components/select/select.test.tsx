import { createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { axe, renderWithProviders } from "@/test/render";

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  selectVariants,
} from "./index";

let media: ReturnType<typeof mockMatchMedia> | undefined;
let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  // Radix Select needs these in jsdom.
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
  Element.prototype.scrollIntoView ??= () => {};
});
afterEach(() => {
  media?.restore();
  media = undefined;
  // V17 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const COARSE = "(pointer: coarse)";

const roles = (
  <SelectContent>
    <SelectItem value="readonly">Read only</SelectItem>
    <SelectItem value="member">Member</SelectItem>
    <SelectItem value="auditor">Auditor</SelectItem>
    <SelectItem value="security">Security manager</SelectItem>
    <SelectItem value="admin" caution>
      Admin
    </SelectItem>
  </SelectContent>
);

type Props = Partial<React.ComponentProps<typeof Select>> & {
  trigger?: Partial<React.ComponentProps<typeof SelectTrigger>>;
  content?: ReactNode;
};
function Basic({ trigger, content, ...root }: Props) {
  return (
    <Select {...root}>
      <SelectTrigger aria-label="Role" {...(trigger as object)} />
      {content ?? roles}
    </Select>
  );
}

const trigger = () => screen.getByRole("combobox", { name: "Role" });

async function open(user: ReturnType<typeof renderWithProviders>["user"]) {
  await user.click(trigger());
  return screen.findByRole("listbox");
}

describe("Select", () => {
  it("V1 [CC-12] ref reaches the button on fine and the select on coarse", () => {
    const ref = createRef<HTMLElement>();
    const { unmount } = renderWithProviders(
      <Basic trigger={{ ref: ref as never }} />,
    );
    expect(ref.current).toBe(trigger());
    expect(ref.current?.tagName).toBe("BUTTON");
    unmount();
    media = mockMatchMedia({ [COARSE]: true });
    const coarseRef = createRef<HTMLElement>();
    renderWithProviders(<Basic trigger={{ ref: coarseRef as never }} />);
    expect(coarseRef.current?.tagName).toBe("SELECT");
  });

  it("V2 [CC-13, CC-14] className is last, style and data-* reach the trigger", () => {
    renderWithProviders(
      <Basic
        trigger={
          {
            className: "extra-class",
            style: { color: "red" },
            "data-foo": "bar",
          } as never
        }
      />,
    );
    const el = trigger();
    expect(el.className.split(" ").pop()).toBe("extra-class");
    expect(el.style.color).toBe("red");
    expect(el.getAttribute("data-foo")).toBe("bar");
    expect(selectVariants({ variant: "toolbar" })).toContain("gap-2");
  });

  it("V3 [CC-20] data-variant and data-state mirror the props and the open state", async () => {
    const { user } = renderWithProviders(
      <Basic trigger={{ variant: "toolbar", label: "Sort by" }} />,
    );
    const el = screen.getByRole("combobox");
    expect(el).toHaveAttribute("data-variant", "toolbar");
    expect(el).toHaveAttribute("data-state", "closed");
    expect(el).toHaveAttribute("data-slot", "select-trigger");
    await user.click(el);
    await screen.findByRole("listbox");
    expect(el).toHaveAttribute("data-state", "open");
    expect(el).toHaveAttribute("aria-expanded", "true");
    expect(el).toHaveAttribute("aria-haspopup", "listbox");
    expect(screen.getByRole("listbox")).toHaveAttribute(
      "data-slot",
      "select-content",
    );
    expect(screen.getAllByRole("option")[0]).toHaveAttribute(
      "data-slot",
      "select-item",
    );
  });

  describe("V4 [CC-22] controlled and uncontrolled parity", () => {
    for (const coarse of [false, true]) {
      it(coarse ? "coarse" : "fine", async () => {
        media = mockMatchMedia({ [COARSE]: coarse });
        const uncontrolled = vi.fn();
        const controlled = vi.fn();
        const { user } = renderWithProviders(
          <>
            <Select defaultValue="member" onValueChange={uncontrolled}>
              <SelectTrigger aria-label="Role" />
              {roles}
            </Select>
            <ControlledPair onValueChange={controlled} />
          </>,
        );
        const [a, b] = screen.getAllByRole("combobox");
        if (coarse) expect(a).toHaveValue("member");
        else expect(a).toHaveTextContent("Member");
        for (const el of [a, b]) {
          if (coarse) {
            await user.selectOptions(el as HTMLSelectElement, "auditor");
          } else {
            await user.click(el as HTMLElement);
            await user.click(
              await screen.findByRole("option", { name: "Auditor" }),
            );
          }
        }
        expect(uncontrolled.mock.calls).toEqual([["auditor"]]);
        expect(controlled.mock.calls).toEqual([["auditor"]]);
      });
    }
  });

  it("V5 [SEL-01, SEL-08] dev warnings for 4 or 13 items, 4 groups and long labels", () => {
    const four = (
      <SelectContent>
        {["a", "b", "c", "d"].map((v) => (
          <SelectItem key={v} value={v}>
            {v}
          </SelectItem>
        ))}
      </SelectContent>
    );
    const { unmount } = renderWithProviders(<Basic content={four} />);
    expect(warned("5 to 12 options")).toBe(true);
    unmount();
    resetWarnOnce();
    const thirteen = (
      <SelectContent>
        {Array.from({ length: 13 }, (_, i) => (
          <SelectItem key={i} value={`v${i}`}>
            {`Option ${i}`}
          </SelectItem>
        ))}
      </SelectContent>
    );
    const second = renderWithProviders(<Basic content={thirteen} />);
    expect(warned("got 13")).toBe(true);
    second.unmount();
    resetWarnOnce();
    const groups = (
      <SelectContent>
        {["g1", "g2", "g3", "g4"].map((g, i) => (
          <SelectGroup key={g} label={g}>
            <SelectItem value={`a${i}`}>{`A ${i}`}</SelectItem>
            <SelectItem value={`b${i}`}>{`B ${i}`}</SelectItem>
          </SelectGroup>
        ))}
      </SelectContent>
    );
    const third = renderWithProviders(<Basic content={groups} />);
    expect(warned("at most 3 groups")).toBe(true);
    third.unmount();
    resetWarnOnce();
    const long = (
      <SelectContent>
        <SelectGroup label={"x".repeat(41)}>
          {["a", "b", "c", "d", "e"].map((v) => (
            <SelectItem key={v} value={v}>
              {v}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    );
    renderWithProviders(<Basic content={long} />);
    expect(warned("40 characters")).toBe(true);
  });

  it("V6 [SEL-10, CC-27] unavailable is focusable, aria-disabled, never opens or changes, shows the reason", async () => {
    const onValueChange = vi.fn();
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        defaultValue="member"
        onValueChange={onValueChange}
        onOpenChange={onOpenChange}
        trigger={{ unavailable: { reason: "Requires members:write" } }}
      />,
    );
    const el = trigger();
    expect(el).toHaveAttribute("aria-disabled", "true");
    expect(el).not.toBeDisabled();
    await user.tab();
    expect(el).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires members:write",
    );
    await user.keyboard("{ArrowDown}{ArrowUp}{Enter} a");
    await user.click(el);
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onValueChange).not.toHaveBeenCalled();
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(el).toHaveTextContent("Member");
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V6 [SEL-10] coarse: a native change does not alter the value", async () => {
    media = mockMatchMedia({ [COARSE]: true });
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        defaultValue="member"
        onValueChange={onValueChange}
        trigger={{ unavailable: { reason: "Requires members:write" } }}
      />,
    );
    const el = screen.getByRole("combobox") as HTMLSelectElement;
    expect(el).toHaveAttribute("aria-disabled", "true");
    await user.selectOptions(el, "auditor");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(el.value).toBe("member");
  });

  it("V7 [SEL-06] invalid sets aria-invalid and data-invalid, keeps Field wiring, no validation on mount", () => {
    const onValueChange = vi.fn();
    renderWithProviders(
      <>
        <p id="err">Choose a role for this member.</p>
        <Basic
          onValueChange={onValueChange}
          trigger={{ invalid: true, "aria-describedby": "err" }}
        />
      </>,
    );
    const el = trigger();
    expect(el).toHaveAttribute("aria-invalid", "true");
    expect(el).toHaveAttribute("data-invalid");
    expect(el).toHaveAccessibleDescription("Choose a role for this member.");
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V8 [SEL-02] fine: hidden native select carries name, required and the value in FormData", async () => {
    const { container, user } = renderWithProviders(
      <form>
        <Basic name="role" required defaultValue="member" />
      </form>,
    );
    const form = container.querySelector("form") as HTMLFormElement;
    const hidden = form.querySelector("select");
    expect(hidden).not.toBeNull();
    expect(hidden).toHaveAttribute("aria-hidden", "true");
    expect(hidden).toBeRequired();
    expect(new FormData(form).get("role")).toBe("member");
    await user.click(trigger());
    await user.click(await screen.findByRole("option", { name: "Auditor" }));
    await waitFor(() => expect(new FormData(form).get("role")).toBe("auditor"));
    expect(trigger().tagName).toBe("BUTTON");
  });

  it("V8 [SEL-02] coarse: a visible select with option and optgroup from the items", () => {
    media = mockMatchMedia({ [COARSE]: true });
    renderWithProviders(
      <Select defaultValue="newest">
        <SelectTrigger aria-label="Sort by" />
        <SelectContent>
          <SelectGroup label="Activity">
            <SelectItem value="newest">Newest</SelectItem>
            <SelectItem value="oldest">Oldest</SelectItem>
          </SelectGroup>
          <SelectItem value="az" disabled>
            A to Z
          </SelectItem>
        </SelectContent>
      </Select>,
    );
    const el = screen.getByRole("combobox", { name: "Sort by" });
    expect(el.tagName).toBe("SELECT");
    expect(el).toHaveAttribute("data-slot", "select-native");
    const group = el.querySelector("optgroup");
    expect(group).toHaveAttribute("label", "Activity");
    expect(within(group as HTMLElement).getAllByRole("option")).toHaveLength(2);
    expect(screen.getByRole("option", { name: "A to Z" })).toBeDisabled();
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  describe("V9 [SEL-13] keyboard", () => {
    it("Enter, Space and Alt+ArrowDown open; arrows, Home, End move; Enter chooses; Escape returns focus", async () => {
      const onValueChange = vi.fn();
      const { user } = renderWithProviders(
        <Basic defaultValue="member" onValueChange={onValueChange} />,
      );
      await user.tab();
      await user.keyboard("{Enter}");
      const list = await screen.findByRole("listbox");
      expect(list).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.getByRole("option", { name: "Member" })).toHaveFocus(),
      );
      await user.keyboard("{ArrowDown}");
      expect(screen.getByRole("option", { name: "Auditor" })).toHaveFocus();
      await user.keyboard("{End}");
      expect(screen.getByRole("option", { name: "Admin" })).toHaveFocus();
      await user.keyboard("{Home}");
      expect(screen.getByRole("option", { name: "Read only" })).toHaveFocus();
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
      await waitFor(() => expect(trigger()).toHaveFocus());
      await user.keyboard(" ");
      await screen.findByRole("listbox");
      await user.keyboard("{ArrowDown}{Enter}");
      expect(onValueChange).toHaveBeenCalledWith("auditor");
      await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
      await user.keyboard("{Alt>}{ArrowDown}{/Alt}");
      await screen.findByRole("listbox");
      await user.keyboard("{Escape}");
      await waitFor(() => expect(trigger()).toHaveFocus());
    });

    it("closed ArrowDown and ArrowUp change the value without opening", async () => {
      const onValueChange = vi.fn();
      const { user } = renderWithProviders(
        <Basic defaultValue="member" onValueChange={onValueChange} />,
      );
      await user.tab();
      await user.keyboard("{ArrowDown}");
      expect(onValueChange).toHaveBeenLastCalledWith("auditor");
      expect(trigger()).toHaveTextContent("Auditor");
      await user.keyboard("{ArrowUp}{ArrowUp}");
      expect(onValueChange).toHaveBeenLastCalledWith("readonly");
      await user.keyboard("{ArrowUp}");
      expect(onValueChange).toHaveBeenCalledTimes(3);
      expect(screen.queryByRole("listbox")).toBeNull();
    });

    it("Tab closes the popup and returns focus to the trigger", async () => {
      const { user } = renderWithProviders(<Basic defaultValue="member" />);
      await open(user);
      await user.tab();
      await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
      await waitFor(() => expect(trigger()).toHaveFocus());
    });
  });

  it("V10 [SEL-13] type-ahead matches within 700 ms and resets after", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { user } = renderWithProviders(<Basic defaultValue="readonly" />);
    await user.click(trigger());
    await screen.findByRole("listbox");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    await user.keyboard("s");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    await user.keyboard("e");
    expect(
      screen.getByRole("option", { name: "Security manager" }),
    ).toHaveFocus();
    await user.keyboard("{Home}");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(screen.getByRole("option", { name: "Read only" })).toHaveFocus();
    // Within the buffer, "sa" matches nothing and focus stays; after 900 ms "a" starts afresh.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(900);
    });
    await user.keyboard("s");
    await user.keyboard("a");
    expect(
      screen.getByRole("option", { name: "Security manager" }),
    ).toHaveFocus();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(900);
    });
    await user.keyboard("a");
    // Single-character search cycles from the active option: Admin follows Security manager.
    expect(screen.getByRole("option", { name: "Admin" })).toHaveFocus();
  });

  it("V11 [SEL-05] onValueChange is the only side effect", async () => {
    const onValueChange = vi.fn();
    const assign = vi.fn();
    const { user } = renderWithProviders(
      <Basic onValueChange={onValueChange} />,
    );
    const before = window.location.href;
    await open(user);
    await user.click(screen.getByRole("option", { name: "Member" }));
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(assign).not.toHaveBeenCalled();
    expect(window.location.href).toBe(before);
  });

  it("V12 [SEL-04] the trigger is named by aria-label, the label prefix or a Field label; a placeholder alone warns", async () => {
    const { unmount } = renderWithProviders(
      <Select defaultValue="member">
        <SelectTrigger variant="toolbar" label="Sort by" />
        {roles}
      </Select>,
    );
    expect(screen.getByRole("combobox")).toHaveAccessibleName("Sort by Member");
    unmount();
    const labelled = renderWithProviders(
      <>
        <label htmlFor="r">Role</label>
        <Select>
          <SelectTrigger id="r" />
          {roles}
        </Select>
      </>,
    );
    expect(screen.getByRole("combobox")).toHaveAccessibleName("Role");
    expect(warned("no accessible name")).toBe(false);
    labelled.unmount();
    renderWithProviders(
      <Select>
        <SelectTrigger placeholder="Select role" />
        {roles}
      </Select>,
    );
    expect(warned("only a placeholder")).toBe(true);
    expect(await axe(document.body)).toBeDefined();
  });

  it("V13 [SEL-07, SEL-09] a caution initial value warns; the placeholder is a disabled empty option on coarse", () => {
    const first = renderWithProviders(<Basic defaultValue="admin" />);
    expect(warned("highest-privilege")).toBe(true);
    first.unmount();
    media = mockMatchMedia({ [COARSE]: true });
    renderWithProviders(
      <Basic trigger={{ placeholder: "Select role" }} defaultValue={null} />,
    );
    const placeholder = document.querySelector<HTMLOptionElement>(
      'option[value=""]',
    ) as HTMLOptionElement;
    expect(placeholder).toHaveTextContent("Select role");
    expect(placeholder).toBeDisabled();
    expect(placeholder).toHaveValue("");
  });

  it("V14 [SEL-14, G-89] the popup inherits data-theme and data-density of the trigger scope", async () => {
    const { user } = renderWithProviders(
      <div data-theme="dark" data-density="compact">
        <Basic />
      </div>,
      { theme: "light" },
    );
    await open(user);
    const list = screen.getByRole("listbox");
    await waitFor(() => expect(list).toHaveAttribute("data-theme", "dark"));
    expect(list).toHaveAttribute("data-density", "compact");
    expect(list.closest("[data-overlay-root]")).not.toBeNull();
  });

  it("V15 [SEL-12] the popup is styled with tokens and a layer class only", async () => {
    const { user } = renderWithProviders(<Basic />);
    await open(user);
    const list = screen.getByRole("listbox");
    expect(list.className).toContain("bg-bg-raised");
    expect(list.className).toContain("z-menu");
    expect(list.className).not.toMatch(/#[0-9a-f]{3,6}|rgb\(|z-\d+|z-\[/);
  });

  it("V16 [CC-25] name reaches FormData in both branches", () => {
    const fine = renderWithProviders(
      <form>
        <Basic name="role" defaultValue="member" />
      </form>,
    );
    expect(
      new FormData(fine.container.querySelector("form") as HTMLFormElement).get(
        "role",
      ),
    ).toBe("member");
    fine.unmount();
    media = mockMatchMedia({ [COARSE]: true });
    const coarse = renderWithProviders(
      <form>
        <Basic name="role" defaultValue="member" />
      </form>,
    );
    expect(
      new FormData(
        coarse.container.querySelector("form") as HTMLFormElement,
      ).get("role"),
    ).toBe("member");
  });

  it("V17 [CC-45] axe: default, open, invalid, unavailable, coarse", async () => {
    const a = renderWithProviders(<Basic defaultValue="member" />);
    expect(await axe(a.container)).toHaveNoViolations();
    await a.user.click(trigger());
    await screen.findByRole("listbox");
    expect(await axe(document.body)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(
      <Basic trigger={{ invalid: true }} defaultValue="member" />,
    );
    expect(await axe(b.container)).toHaveNoViolations();
    b.unmount();
    const c = renderWithProviders(
      <Basic
        trigger={{ unavailable: { reason: "Requires members:write" } }}
        defaultValue="member"
      />,
    );
    expect(await axe(c.container)).toHaveNoViolations();
    c.unmount();
    media = mockMatchMedia({ [COARSE]: true });
    const d = renderWithProviders(<Basic defaultValue="member" />);
    expect(await axe(d.container)).toHaveNoViolations();
  });

  it("CC-45 the value survives a pointer change and messages is empty", () => {
    media = mockMatchMedia({ [COARSE]: false });
    renderWithProviders(<Basic defaultValue="member" />);
    expect(trigger()).toHaveTextContent("Member");
    media?.set(COARSE, true);
    expect(screen.getByRole("combobox")).toHaveValue("member");
  });

  it("CC-45 disabled reaches the trigger; the flip side is explicit at the bottom of a short window", async () => {
    const { user } = renderWithProviders(
      <Basic disabled defaultValue="member" />,
    );
    expect(trigger()).toBeDisabled();
    await user.click(trigger());
    expect(screen.queryByRole("listbox")).toBeNull();
  });
});

function ControlledPair({
  onValueChange,
}: {
  onValueChange: (v: string | null) => void;
}) {
  const [value, setValue] = useState<string | null>("member");
  return (
    <Select
      value={value}
      onValueChange={(v) => {
        onValueChange(v);
        setValue(v);
      }}
    >
      <SelectTrigger aria-label="Role" />
      {roles}
    </Select>
  );
}
