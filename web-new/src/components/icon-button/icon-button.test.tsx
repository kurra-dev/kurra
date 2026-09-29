import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, screen } from "@testing-library/react";

import { DropdownMenu, DropdownMenuTrigger } from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { IconButton, iconButtonVariants, type IconButtonProps } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  expect(errors).not.toHaveBeenCalled(); // V15
  errors.mockRestore();
  warns.mockRestore();
  cleanup();
});

const typeOnly = (fn: () => unknown): void => void fn;
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const tip = () => document.querySelector('[data-slot="tooltip-content"]');
const glyph = <Icon name="copy" />;
const spinner = (el: HTMLElement) =>
  el.querySelector('[data-slot="spinner"]') as HTMLElement;

describe("IconButton", () => {
  it("V1 CC-12: the ref reaches the button", () => {
    const ref = createRef<HTMLButtonElement>();
    renderWithProviders(
      <IconButton ref={ref} aria-label="Copy digest">
        {glyph}
      </IconButton>,
    );
    expect(ref.current).toBeInstanceOf(HTMLButtonElement);
    expect(ref.current).toBe(
      screen.getByRole("button", { name: "Copy digest" }),
    );
  });

  it("V2 CC-13 CC-14: className is last and style is merged", () => {
    renderWithProviders(
      <IconButton
        aria-label="Copy digest"
        className="custom-last"
        style={{ opacity: 0.5 }}
        data-probe="x"
      >
        {glyph}
      </IconButton>,
    );
    const b = screen.getByRole("button");
    expect(b.className.split(" ").pop()).toBe("custom-last");
    expect(b.style.opacity).toBe("0.5");
    expect(b).toHaveAttribute("data-probe", "x");
    expect(b).toHaveAttribute("data-slot", "icon-button");
    expect(b).toHaveAttribute("type", "button");
  });

  it("V3 CC-20: data-variant mirrors the variant, default ghost", () => {
    const { rerender } = renderWithProviders(
      <IconButton aria-label="Copy digest">{glyph}</IconButton>,
    );
    expect(screen.getByRole("button")).toHaveAttribute("data-variant", "ghost");
    for (const v of ["secondary", "danger"] as const) {
      rerender(
        <IconButton variant={v} aria-haspopup="dialog" aria-label="Copy digest">
          {glyph}
        </IconButton>,
      );
      expect(screen.getByRole("button")).toHaveAttribute("data-variant", v);
    }
    expect(iconButtonVariants({ variant: "secondary" })).toContain(
      "border-border-control",
    );
    expect(iconButtonVariants()).toContain("size-control");
  });

  it("V4 CC-27 [unit][axe]: unavailable is focusable, blocked, and the tooltip shows the name then the reason", async () => {
    const onClick = vi.fn();
    const { user, container } = renderWithProviders(
      <IconButton
        aria-label="Delete upstream npmjs"
        unavailable={{ reason: "Requires upstreams:write" }}
        onClick={onClick}
      >
        {glyph}
      </IconButton>,
    );
    const b = screen.getByRole("button", { name: "Delete upstream npmjs" });
    expect(b).toHaveAttribute("aria-disabled", "true");
    expect(b).toHaveAttribute("data-unavailable");
    expect(b).toHaveAttribute("data-disabled");
    await user.tab();
    expect(b).toHaveFocus();
    expect(tip()?.textContent).toBe(
      "Delete upstream npmjs. Requires upstreams:write",
    );
    expect(b.getAttribute("aria-describedby")).toBeTruthy();
    await user.click(b);
    expect(onClick).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 ICB-01 [axe][keyboard]: the tooltip text equals the name on hover and on focus; Escape closes it, not the button", async () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(
      <IconButton aria-label="Copy digest">{glyph}</IconButton>,
    );
    const b = screen.getByRole("button", { name: "Copy digest" });
    fireEvent.pointerMove(b);
    act(() => void vi.advanceTimersByTime(500));
    expect(tip()?.textContent).toBe(b.getAttribute("aria-label"));
    fireEvent.keyDown(b, { key: "Escape" });
    act(() => void vi.advanceTimersByTime(50));
    expect(tip()).toBeNull();
    expect(b).toBeInTheDocument();
    rerender(<div />);
    vi.useRealTimers();
  });

  it("V5 ICB-01 [keyboard]: Tab is one stop, focus opens the tooltip with the name, Escape closes it and focus stays, Enter and Space activate", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <IconButton aria-label="Copy digest" onClick={onClick}>
        {glyph}
      </IconButton>,
    );
    await user.tab();
    const b = screen.getByRole("button", { name: "Copy digest" });
    expect(b).toHaveFocus();
    expect(tip()?.textContent).toBe("Copy digest");
    await user.keyboard("{Escape}");
    expect(tip()).toBeNull();
    expect(b).toHaveFocus();
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onClick).toHaveBeenCalledTimes(2);
    await user.tab();
    expect(b).not.toHaveFocus();
  });

  it("V5 ICB-01: aria-labelledby needs `tooltip`, and `tooltip` is forbidden with aria-label (types)", async () => {
    typeOnly(() => (
      <>
        {/* @ts-expect-error no name */}
        <IconButton>{glyph}</IconButton>
        {/* @ts-expect-error aria-labelledby without tooltip */}
        <IconButton aria-labelledby="x">{glyph}</IconButton>
        {/* @ts-expect-error tooltip with aria-label */}
        <IconButton aria-label="a" tooltip="b">
          {glyph}
        </IconButton>
      </>
    ));
    const { user } = renderWithProviders(
      <>
        <span id="lbl">Edit token name</span>
        <IconButton aria-labelledby="lbl" tooltip="Edit token name">
          {glyph}
        </IconButton>
      </>,
    );
    const b = screen.getByRole("button", { name: "Edit token name" });
    expect(b).not.toHaveAttribute("aria-label");
    await user.tab();
    expect(tip()?.textContent).toBe("Edit token name");
  });

  it("V5 ICB-01: the name is aria-label text, never the tooltip alone; the glyph is hidden", () => {
    renderWithProviders(
      <IconButton aria-label="Copy digest">{glyph}</IconButton>,
    );
    const b = screen.getByRole("button");
    expect(b).toHaveAttribute("aria-label", "Copy digest");
    expect(tip()).toBeNull();
    expect(b.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it("V6 CC-27: disabled is not focusable and has no tooltip", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <>
        <IconButton aria-label="Edit token name" disabled onClick={onClick}>
          {glyph}
        </IconButton>
        <button type="button">after</button>
      </>,
    );
    const b = screen.getByRole("button", { name: "Edit token name" });
    expect(b).toBeDisabled();
    expect(b).toHaveAttribute("data-disabled");
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
    await user.hover(b);
    expect(tip()).toBeNull();
    expect(warned(/never opens/)).toBe(false);
  });

  it("V7 CC-42: loading replaces the glyph after 300 ms, holds 500 ms, aria-busy at once, same box class", () => {
    vi.useFakeTimers();
    const ui = (loading: boolean) => (
      <IconButton aria-label="Refreshing" loading={loading}>
        <Icon name="spinner" />
      </IconButton>
    );
    const { rerender } = renderWithProviders(ui(false));
    const b = screen.getByRole("button", { name: "Refreshing" });
    const before = b.className;
    rerender(ui(true));
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(b).toHaveAttribute("data-loading");
    expect(b.className).toBe(before);
    const shown = () => !spinner(b).className.split(" ").includes("invisible");
    act(() => void vi.advanceTimersByTime(299));
    expect(shown()).toBe(false);
    act(() => void vi.advanceTimersByTime(1));
    expect(shown()).toBe(true);
    expect(b.querySelector('[data-slot="button-label"]')?.className).toContain(
      "opacity-0",
    );
    rerender(ui(false));
    act(() => void vi.advanceTimersByTime(499));
    expect(b).toHaveAttribute("aria-busy", "true");
    act(() => void vi.advanceTimersByTime(1));
    expect(b).not.toHaveAttribute("aria-busy");
  });

  it("V7 CC-42: a busy icon button stays focusable and ignores clicks", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <IconButton aria-label="Refreshing" loading onClick={onClick}>
        {glyph}
      </IconButton>,
    );
    await user.tab();
    const b = screen.getByRole("button", { name: "Refreshing" });
    expect(b).toHaveFocus();
    await user.click(b);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("V8 ICB-08 [unit][axe]: a new aria-label updates the tooltip; no aria-live and no value in the DOM", async () => {
    const ui = (label: string) => (
      <IconButton aria-label={label}>{glyph}</IconButton>
    );
    const { rerender, user, container } = renderWithProviders(
      ui("Copy digest"),
    );
    await user.tab();
    expect(tip()?.textContent).toBe("Copy digest");
    rerender(ui("Copied"));
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    expect(tip()?.textContent).toBe("Copied");
    const b = screen.getByRole("button");
    expect(b.querySelector("[aria-live]")).toBeNull();
    expect(b).not.toHaveAttribute("aria-live");
    for (const live of document.querySelectorAll("[aria-live]")) {
      expect(live.textContent).toBe(""); // the provider's regions stay silent
    }
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 ICB-05: the fifth sibling icon button warns once", () => {
    renderWithProviders(
      <div>
        {[1, 2, 3, 4].map((n) => (
          <IconButton key={n} aria-label={`Action ${n}`}>
            {glyph}
          </IconButton>
        ))}
      </div>,
    );
    expect(warned(/At most 4 icon buttons/)).toBe(false);
    cleanup();
    renderWithProviders(
      <div>
        {[1, 2, 3, 4, 5, 6].map((n) => (
          <IconButton key={n} aria-label={`Action ${n}`}>
            {glyph}
          </IconButton>
        ))}
      </div>,
    );
    expect(
      warns.mock.calls.filter((c: unknown[]) =>
        /At most 4 icon buttons/.test(String(c[0])),
      ),
    ).toHaveLength(1);
  });

  it("V10 ICB-07: danger without aria-haspopup=dialog warns; with it does not; click runs only the consumer's onClick", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <IconButton variant="danger" aria-label="Delete npmjs" onClick={onClick}>
        {glyph}
      </IconButton>,
    );
    expect(warned(/danger icon button opens a confirmation/)).toBe(true);
    await user.click(screen.getByRole("button", { name: "Delete npmjs" }));
    expect(onClick).toHaveBeenCalledTimes(1);
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <IconButton
        variant="danger"
        aria-haspopup="dialog"
        aria-label="Delete npmjs"
      >
        {glyph}
      </IconButton>,
    );
    expect(warned(/danger icon button/)).toBe(false);
  });

  it("V11 ICB-03: primary and solid variants do not compile", () => {
    typeOnly(() => (
      <>
        {/* @ts-expect-error no primary */}
        <IconButton variant="primary" aria-label="a">
          {glyph}
        </IconButton>
        {/* @ts-expect-error no solid variant */}
        <IconButton variant="danger-solid" aria-label="a">
          {glyph}
        </IconButton>
        {/* @ts-expect-error no size prop (ICB-02) */}
        <IconButton size="lg" aria-label="a">
          {glyph}
        </IconButton>
        {/* @ts-expect-error no leading */}
        <IconButton leading={glyph} aria-label="a">
          {glyph}
        </IconButton>
      </>
    ));
    expect(iconButtonVariants({ variant: "ghost" })).not.toContain("bg-brand");
    expect(iconButtonVariants({ variant: "secondary" })).not.toContain(
      "bg-brand",
    );
    expect(iconButtonVariants({ variant: "danger" })).not.toContain(
      "danger-solid",
    );
  });

  it("V12 CC-15: asChild on an anchor merges ref and props; the tooltip still opens", async () => {
    const ref = createRef<HTMLAnchorElement>();
    const { user } = renderWithProviders(
      <IconButton
        asChild
        aria-label="Open npmjs upstream docs"
        ref={ref as never}
      >
        <a href="https://docs.npmjs.com">
          <Icon name="external-link" />
        </a>
      </IconButton>,
    );
    const a = screen.getByRole("link", { name: "Open npmjs upstream docs" });
    expect(ref.current).toBe(a);
    expect(a).toHaveAttribute("data-slot", "icon-button");
    expect(a).toHaveAttribute("data-variant", "ghost");
    expect(a.className).toContain("size-control");
    await user.tab();
    expect(tip()?.textContent).toBe("Open npmjs upstream docs");
  });

  it("V12 CC-15: a Radix menu trigger receives haspopup and expanded through asChild", async () => {
    const { user } = renderWithProviders(
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <IconButton aria-label="More actions for npmjs">
            <Icon name="more" />
          </IconButton>
        </DropdownMenuTrigger>
      </DropdownMenu>,
    );
    const b = screen.getByRole("button", { name: "More actions for npmjs" });
    expect(b).toHaveAttribute("aria-haspopup", "menu");
    expect(b).toHaveAttribute("aria-expanded", "false");
    await user.click(b);
    expect(b).toHaveAttribute("aria-expanded", "true");
  });

  it("V13 ICB-02 ICB-06: the glyph size is the Icon size union (12, 16, 18, 20); text children warn", () => {
    /* eslint-disable kurra/icon-size */
    typeOnly(() => (
      <>
        {/* the lint rule kurra/icon-size also rejects it (V13 [lint]) */}
        {/* @ts-expect-error 14 is not in the size set */}
        <Icon name="copy" size={14} />
      </>
    ));
    /* eslint-enable kurra/icon-size */
    renderWithProviders(
      <IconButton aria-label="Close">
        <Icon name="close" size={12} />
      </IconButton>,
    );
    expect(warned(/holds one Icon/)).toBe(false);
    cleanup();
    renderWithProviders(<IconButton aria-label="Close">x</IconButton>);
    expect(warned(/holds one Icon/)).toBe(true);
  });

  it("V13 ICB-02: the coarse glyph size applies to 16px glyphs only; the box is size-control", () => {
    renderWithProviders(
      <IconButton aria-label="Copy digest">
        <Icon name="copy" size={18} />
      </IconButton>,
    );
    const b = screen.getByRole("button");
    expect(b.className).toContain("size-control");
    expect(b.className).toContain(
      "pointer-coarse:[&_svg[data-size='16']]:size-5",
    );
  });

  it("V14 CC-45 [axe]: default, secondary, danger, unavailable and busy have no violations", async () => {
    const cases: IconButtonProps[] = [
      { "aria-label": "Copy digest", children: glyph },
      { variant: "secondary", "aria-label": "More actions", children: glyph },
      {
        variant: "danger",
        "aria-haspopup": "dialog",
        "aria-label": "Delete npmjs",
        children: glyph,
      },
      {
        "aria-label": "Delete npmjs",
        unavailable: { reason: "Requires upstreams:write" },
        children: glyph,
      },
      { "aria-label": "Refreshing", loading: true, children: glyph },
    ];
    for (const props of cases) {
      const { container, unmount } = renderWithProviders(
        <IconButton {...props} />,
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("CC-45: async onClick pending and onError; disabled wins over unavailable", async () => {
    const onError = vi.fn();
    const { user } = renderWithProviders(
      <IconButton
        aria-label="Refresh"
        onError={onError}
        onClick={() => Promise.reject(new Error("boom"))}
      >
        {glyph}
      </IconButton>,
    );
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(onError).toHaveBeenCalledTimes(1);
    cleanup();
    renderWithProviders(
      <IconButton aria-label="Edit" disabled unavailable={{ reason: "no" }}>
        {glyph}
      </IconButton>,
    );
    const b = screen.getByRole("button", { name: "Edit" });
    expect(b).toBeDisabled();
    expect(b).not.toHaveAttribute("data-unavailable");
  });
});
