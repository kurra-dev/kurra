import { createRef } from "react";
import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Button } from "@/components/button";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { ButtonGroup, buttonGroupVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V13 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});
const warned = (rule: string) =>
  warns.mock.calls.filter((c: unknown[]) => String(c[0]).includes(rule));

const two = [<Button key="a">Copy</Button>, <Button key="b">Download</Button>];

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error a name is required (BTG-03)
  <ButtonGroup>{two}</ButtonGroup>;
  // @ts-expect-error collapse is attached only
  <ButtonGroup aria-label="A" collapse={<span />}>
    {two}
  </ButtonGroup>;
  // @ts-expect-error no selection API (BTG-04)
  <ButtonGroup aria-label="A" value="x">
    {two}
  </ButtonGroup>;
  // @ts-expect-error no onValueChange (BTG-04)
  <ButtonGroup aria-label="A" onValueChange={() => {}}>
    {two}
  </ButtonGroup>;
  // @ts-expect-error no size (CC-32)
  <ButtonGroup aria-label="A" size="sm">
    {two}
  </ButtonGroup>;
  // @ts-expect-error no asChild (CC-15)
  <ButtonGroup aria-label="A" asChild>
    {two}
  </ButtonGroup>;
  // @ts-expect-error role is owned
  <ButtonGroup aria-label="A" role="toolbar">
    {two}
  </ButtonGroup>;
  // @ts-expect-error no orientation
  <ButtonGroup aria-label="A" orientation="vertical">
    {two}
  </ButtonGroup>;
  <ButtonGroup aria-labelledby="h" variant="attached" collapse={<span />}>
    {two}
  </ButtonGroup>;
}

describe("ButtonGroup", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the div; className last; style and native props pass", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <ButtonGroup
        ref={ref}
        aria-label="Log actions"
        className="justify-end"
        style={{ marginTop: 3 }}
        data-probe="x"
        id="g"
      >
        {two}
      </ButtonGroup>,
    );
    const group = screen.getByRole("group", { name: "Log actions" });
    expect(ref.current).toBe(group);
    expect(group.tagName).toBe("DIV");
    expect(group).toHaveClass("justify-end", "flex", "gap-2");
    expect(group.className.endsWith("justify-end")).toBe(true);
    expect(group.style.marginTop).toBe("3px");
    expect(group).toHaveAttribute("data-probe", "x");
    expect(group).toHaveAttribute("id", "g");
    expect(group).toHaveAttribute("data-slot", "button-group");
  });

  it("V2 CC-20 [unit] data-variant mirrors the prop and defaults to spaced; orientation is always horizontal", () => {
    const { rerender } = renderWithProviders(
      <ButtonGroup aria-label="A">{two}</ButtonGroup>,
    );
    const group = screen.getByRole("group");
    expect(group).toHaveAttribute("data-variant", "spaced");
    expect(group).toHaveAttribute("data-orientation", "horizontal");
    rerender(
      <ButtonGroup variant="attached" aria-label="A">
        {two}
      </ButtonGroup>,
    );
    expect(screen.getByRole("group")).toHaveAttribute(
      "data-variant",
      "attached",
    );
    expect(screen.getByRole("group")).toHaveAttribute(
      "data-orientation",
      "horizontal",
    );
  });

  it("V3 BTG-03 [axe] role group with the required name (aria-label and aria-labelledby)", async () => {
    const { container } = renderWithProviders(
      <>
        <ButtonGroup aria-label="Verdict actions for lodash-es 4.17.22">
          {two}
        </ButtonGroup>
        <h2 id="h">Log actions</h2>
        <ButtonGroup variant="attached" aria-labelledby="h">
          {two}
        </ButtonGroup>
      </>,
    );
    expect(
      screen.getByRole("group", {
        name: "Verdict actions for lodash-es 4.17.22",
      }),
    ).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Log actions" })).toBeVisible();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 BTG-01 [unit] attached with 1 or 4 children warns once; 2 and 3 are silent", () => {
    const { rerender } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="A">
        <Button>One</Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-01")).toHaveLength(1);
    rerender(
      <ButtonGroup variant="attached" aria-label="A">
        <Button>One</Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-01")).toHaveLength(1);

    resetWarnOnce();
    warns.mockClear();
    rerender(
      <ButtonGroup variant="attached" aria-label="A">
        <Button>A</Button>
        <Button>B</Button>
        <Button>C</Button>
        <Button>D</Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-01")).toHaveLength(1);

    resetWarnOnce();
    warns.mockClear();
    rerender(
      <ButtonGroup variant="attached" aria-label="A">
        {two}
      </ButtonGroup>,
    );
    rerender(
      <ButtonGroup variant="attached" aria-label="A">
        <Button>A</Button>
        <Button>B</Button>
        <Button>C</Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-0")).toHaveLength(0);
  });

  it("V4 BTG-01 [unit] a spaced group has no count limit", () => {
    renderWithProviders(
      <ButtonGroup aria-label="A">
        {[1, 2, 3, 4, 5].map((n) => (
          <Button key={n}>{`Action ${n}`}</Button>
        ))}
      </ButtonGroup>,
    );
    expect(warned("BTG-01")).toHaveLength(0);
  });

  it("V5 BTG-08 [keyboard] one tab stop per segment in DOM order; no tabindex other than 0; no toolbar role", async () => {
    const { user } = renderWithProviders(
      <>
        <Button>Before</Button>
        <ButtonGroup variant="attached" aria-label="Verdict actions">
          <Button>Approve version</Button>
          <Button>Quarantine version</Button>
          <Button>Block version</Button>
        </ButtonGroup>
      </>,
    );
    await user.tab();
    expect(screen.getByRole("button", { name: "Before" })).toHaveFocus();
    for (const name of [
      "Approve version",
      "Quarantine version",
      "Block version",
    ]) {
      await user.tab();
      expect(screen.getByRole("button", { name })).toHaveFocus();
    }
    const group = screen.getByRole("group");
    for (const el of group.querySelectorAll("[tabindex]")) {
      expect(el.getAttribute("tabindex")).toBe("0");
    }
    expect(screen.queryByRole("toolbar")).toBeNull();
    expect(group).not.toHaveAttribute("role", "toolbar");
  });

  it("V5 [keyboard] Enter and Space activate the focused segment", async () => {
    const onCopy = vi.fn();
    const { user } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Log actions">
        <Button onClick={onCopy}>Copy</Button>
        <Button>Download</Button>
      </ButtonGroup>,
    );
    await user.tab();
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onCopy).toHaveBeenCalledTimes(2);
  });

  it("V6 BTG-06 [keyboard] a focused or hovered segment is raised: relative, no numeric z-index", () => {
    const cls = buttonGroupVariants({ variant: "attached" });
    expect(cls).toContain(
      "[&>[data-slot=button]:is(:hover,:focus-visible)]:relative",
    );
    expect(cls).toMatch(/:z-sticky/);
    expect(cls).not.toMatch(/(^|\s|:)-?z-(\d+|\[)/);
    expect(cls).toContain("isolate");
  });

  it("V7 CC-27 [unit] a disabled segment keeps its own state; an unavailable segment stays focusable", async () => {
    const { user } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Actions">
        <Button disabled>Copy</Button>
        <Button unavailable={{ reason: "Requires governance:write" }}>
          Download
        </Button>
        <Button>Share</Button>
      </ButtonGroup>,
    );
    expect(screen.getByRole("button", { name: "Copy" })).toBeDisabled();
    const unavailable = screen.getByRole("button", { name: "Download" });
    expect(unavailable).toHaveAttribute("aria-disabled", "true");
    await user.tab();
    expect(unavailable).toHaveFocus();
    expect(screen.getByRole("button", { name: "Share" })).toBeEnabled();
  });

  it("V8 [unit] a loading segment shows the spinner; siblings the consumer disabled stay disabled; the group disables nothing", () => {
    const { rerender } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Log actions">
        <Button disabled>Copy</Button>
        <Button loading>Downloading</Button>
      </ButtonGroup>,
    );
    const busy = screen.getByRole("button", { name: /Downloading/ });
    expect(busy).toHaveAttribute("aria-busy", "true");
    expect(busy.querySelector('[data-slot="spinner"]')).not.toBeNull();
    expect(screen.getByRole("button", { name: "Copy" })).toBeDisabled();

    rerender(
      <ButtonGroup variant="attached" aria-label="Other actions">
        <Button>Copy</Button>
        <Button loading>Saving</Button>
      </ButtonGroup>,
    );
    expect(screen.getByRole("button", { name: "Copy" })).toBeEnabled();
  });

  it("V9 BTG-02 [unit] primary, danger-solid or a split button in an attached group warns", () => {
    for (const el of [
      <Button key="p" variant="primary">
        Approve version
      </Button>,
      <Button key="d" variant="danger-solid">
        Delete
      </Button>,
    ]) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(
        <ButtonGroup variant="attached" aria-label="A">
          <Button>Copy</Button>
          {el}
        </ButtonGroup>,
      );
      expect(warned("BTG-02")).toHaveLength(1);
      unmount();
    }
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <ButtonGroup variant="attached" aria-label="A">
        <Button>Copy</Button>
        <span data-slot="split-button">
          <Button>Share</Button>
        </span>
      </ButtonGroup>,
    );
    expect(warned("BTG-02")).toHaveLength(1);
  });

  it("V9 BTN-01 [unit] a spaced group with two primaries warns; one primary is fine", () => {
    const { unmount } = renderWithProviders(
      <ButtonGroup aria-label="Form actions">
        <Button>Cancel</Button>
        <Button variant="primary">Invite member</Button>
      </ButtonGroup>,
    );
    expect(warned("at most one primary")).toHaveLength(0);
    unmount();
    renderWithProviders(
      <ButtonGroup aria-label="Form actions">
        <Button variant="primary">Save changes</Button>
        <Button variant="primary">Invite member</Button>
      </ButtonGroup>,
    );
    expect(warned("at most one primary")).toHaveLength(1);
  });

  it("V10 BTG-04 [unit] a child with aria-pressed, aria-checked or role radio warns; the group has no selection state", () => {
    for (const child of [
      <Button key="a" aria-pressed="false">
        Wrap
      </Button>,
      <Button key="b" role="radio" aria-checked="false">
        Wrap
      </Button>,
    ]) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(
        <ButtonGroup aria-label="A">
          <Button>Copy</Button>
          {child}
        </ButtonGroup>,
      );
      expect(warned("BTG-04")).toHaveLength(1);
      unmount();
    }
    renderWithProviders(<ButtonGroup aria-label="B">{two}</ButtonGroup>);
    const group = screen.getByRole("group", { name: "B" });
    expect(group.querySelector("[aria-pressed], [aria-checked]")).toBeNull();
  });

  it("V11 BTG-07 [unit] danger Quarantine or Block in an attached group warns (BTG-02); secondary is silent", () => {
    const { rerender } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Verdict actions">
        <Button>Approve version</Button>
        <Button variant="danger" aria-haspopup="dialog">
          Block version
        </Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-02")).toHaveLength(1);
    resetWarnOnce();
    warns.mockClear();
    rerender(
      <ButtonGroup variant="attached" aria-label="Verdict actions 2">
        <Button>Approve version</Button>
        <Button>Quarantine version</Button>
        <Button>Block version</Button>
      </ButtonGroup>,
    );
    expect(warned("BTG-0")).toHaveLength(0);
  });

  it("V12 CC-45 [axe] attached, spaced and with collapse have no violations", async () => {
    const { container } = renderWithProviders(
      <>
        <ButtonGroup variant="attached" aria-label="Log actions">
          {two}
        </ButtonGroup>
        <ButtonGroup aria-label="Form actions">
          <Button>Cancel</Button>
          <Button variant="primary">Invite member</Button>
        </ButtonGroup>
        <ButtonGroup
          variant="attached"
          aria-label="Verdict actions"
          collapse={
            <Button trailing="chevron" aria-haspopup="menu">
              Verdict actions
            </Button>
          }
        >
          <Button>Approve version</Button>
          <Button>Quarantine version</Button>
        </ButtonGroup>
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("collapse renders next to the group in its own slot and the group hides under 480 (vp)", () => {
    renderWithProviders(
      <ButtonGroup
        variant="attached"
        aria-label="Verdict actions"
        collapse={<Button>Verdict actions menu</Button>}
      >
        {two}
      </ButtonGroup>,
    );
    const group = screen.getByRole("group");
    const slot = group.nextElementSibling as HTMLElement;
    expect(slot).toHaveAttribute("data-slot", "button-group-collapse");
    expect(slot).toHaveClass("@cq-sm/vp:hidden");
    expect(group).toHaveClass("@max-cq-sm/vp:hidden");
    expect(slot).toContainElement(
      screen.getByRole("button", { name: "Verdict actions menu" }),
    );
  });

  it("without collapse there is no slot and the group never hides", () => {
    renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Log actions">
        {two}
      </ButtonGroup>,
    );
    const group = screen.getByRole("group");
    expect(
      group.parentElement!.querySelector("[data-slot=button-group-collapse]"),
    ).toBeNull();
    expect(group.className).not.toContain("hidden");
  });

  it("attached geometry: shared edge overlap, outer corners only, secondary tokens through the button", () => {
    const cls = buttonGroupVariants({ variant: "attached" });
    expect(cls).toContain("inline-flex");
    expect(cls).toContain("[&>[data-slot=button]:not(:first-child)]:-ms-px");
    expect(cls).toContain("[&>[data-slot=button]]:rounded-none");
    expect(cls).toContain(
      "[&>[data-slot=button]:first-child]:rounded-s-control",
    );
    expect(cls).toContain(
      "[&>[data-slot=button]:last-child]:rounded-e-control",
    );
    const spaced = buttonGroupVariants({ variant: "spaced" });
    expect(spaced).toContain("gap-2");
    expect(spaced).toContain("@max-cq-xs/vp:flex-col");
    expect(spaced).toContain("@max-cq-xs/vp:[&>[data-slot=button]]:w-full");
  });

  it("V13 CC-45 [unit] no console.error across a full interaction", async () => {
    const { user } = renderWithProviders(
      <ButtonGroup variant="attached" aria-label="Log actions">
        {two}
      </ButtonGroup>,
    );
    await user.tab();
    await user.tab();
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(errors).not.toHaveBeenCalled();
  });
});
