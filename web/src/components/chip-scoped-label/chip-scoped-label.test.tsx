import { createRef, type ReactElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  renderHook,
  screen,
  within,
} from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Chip, ChipGroup, useChipMessages, chipVariants } from "./index";

// The chips read their copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V12 no console.error
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const five = ["a:read", "b:read", "c:read", "d:read", "e:read"];
const group = (n: number, props = {}) => (
  <ChipGroup {...props}>
    {five.slice(0, n).map((s) => (
      <Chip key={s} mono>
        {s}
      </Chip>
    ))}
  </ChipGroup>
);
const triggers = (c: HTMLElement) =>
  [...c.querySelectorAll<HTMLButtonElement>('[data-slot="chip-overflow"]')].map(
    (b) => [b.dataset.limit, b.textContent],
  );

describe("Chip", () => {
  it("V1 CC-12 CC-13 CC-14 ref reaches the span; className and style", () => {
    const ref = createRef<HTMLSpanElement>();
    renderWithProviders(
      <Chip ref={ref} className="x-extra" style={{ color: "red" }} data-x="1">
        npm
      </Chip>,
    );
    expect(ref.current).toBeInstanceOf(HTMLSpanElement);
    expect(ref.current?.dataset.slot).toBe("chip");
    expect(ref.current?.className.split(" ").pop()).toBe("x-extra");
    expect(ref.current?.style.color).toBe("red");
    expect(ref.current?.dataset.x).toBe("1");
  });

  it("V2 CC-20 data-variant mirrors the variant", () => {
    const { container } = renderWithProviders(
      <>
        <Chip>a</Chip>
        <Chip variant="scoped" label="env">
          prod
        </Chip>
        <Chip variant="inherited" />
      </>,
    );
    const v = [...container.querySelectorAll("[data-slot=chip]")].map(
      (e) => (e as HTMLElement).dataset.variant,
    );
    expect(v).toEqual(["chip", "scoped", "inherited"]);
  });

  it("V3 CHP-05 not focusable, no role, axe clean in every variant", async () => {
    const { container } = renderWithProviders(
      <>
        <Chip>npm</Chip>
        <Chip variant="scoped" label="tenant">
          platform-team
        </Chip>
        <Chip variant="inherited" />
      </>,
    );
    for (const el of container.querySelectorAll("[data-slot=chip]")) {
      expect(el.hasAttribute("tabindex")).toBe(false);
      expect(el.hasAttribute("role")).toBe(false);
      expect(el.hasAttribute("href")).toBe(false);
    }
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 axe clean while loading, before and after the skeleton shows", async () => {
    const { container } = renderWithProviders(<Chip loading />);
    expect(await axe(container)).toHaveNoViolations();
    await act(async () => {
      await new Promise((r) => setTimeout(r, 350));
    });
    expect(container.querySelector("[data-slot=skeleton]")).not.toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 CHP-05 interaction props are refused by the types", () => {
    // Never called: type-only proof.
    function typeOnly() {
      // @ts-expect-error onClick is forbidden
      void (<Chip onClick={() => {}}>a</Chip>);
      // @ts-expect-error tabIndex is forbidden
      void (<Chip tabIndex={0}>a</Chip>);
      // @ts-expect-error role is forbidden
      void (<Chip role="button">a</Chip>);
      // @ts-expect-error a scoped chip needs a label
      void (<Chip variant="scoped">a</Chip>);
      // @ts-expect-error inherited takes no children
      void (<Chip variant="inherited">a</Chip>);
    }
    expect(typeof typeOnly).toBe("function");
  });

  it("V4 CHP-04 mono and scoped default use the mono style class", () => {
    const { container } = renderWithProviders(
      <>
        <Chip mono>upstreams:read</Chip>
        <Chip>npm</Chip>
        <Chip variant="scoped" label="env">
          prod
        </Chip>
        <Chip variant="scoped" label="env" mono={false}>
          prod
        </Chip>
      </>,
    );
    const c = [...container.querySelectorAll("[data-slot=chip]")];
    expect(c[0]?.className).toContain("text-mono-small");
    expect(c[1]?.className).toContain("text-small");
    expect(c[1]?.className).not.toContain("text-mono-small");
    expect(c[2]?.className).toContain("text-mono-small");
    expect(c[3]?.className).not.toContain("text-mono-small");
  });

  it("V5 entry 12 scoped label reads tenant: platform-team", () => {
    const { container } = renderWithProviders(
      <Chip variant="scoped" label="tenant">
        platform-team
      </Chip>,
    );
    expect(container.textContent).toBe("tenant: platform-team");
    expect(container.querySelector("[data-slot=chip-key]")).not.toBeNull();
    expect(container.querySelector("[data-slot=chip-value]")).not.toBeNull();
  });

  it("V6 CHP-07 inherited text comes from messages only", () => {
    const { container, rerender } = renderWithProviders(
      <Chip variant="inherited" />,
    );
    expect(container.textContent).toBe("Inherited from organization");
    rerender(
      <Chip variant="inherited" messages={{ inheritedLabel: "Von Org" }} />,
    );
    expect(container.textContent).toBe("Von Org");
  });

  it("V8 G-44 empty children render the en dash without chip chrome", () => {
    const { container } = renderWithProviders(<Chip>{""}</Chip>);
    const el = container.querySelector("[data-slot=chip]") as HTMLElement;
    expect(el.textContent).toBe("–");
    expect(el.className).not.toContain("border");
  });

  it("V9 CC-42 loading: busy at once, skeleton after 300 ms, held 500 ms", () => {
    vi.useFakeTimers();
    const { container, rerender } = renderWithProviders(<Chip loading />);
    const chip = () =>
      container.querySelector("[data-slot=chip]") as HTMLElement;
    expect(chip().getAttribute("aria-busy")).toBe("true");
    expect(chip().hasAttribute("data-loading")).toBe(true);
    expect(within(chip()).queryByText("Loading chip")).not.toBeNull();
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    act(() => void vi.advanceTimersByTime(299));
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    act(() => void vi.advanceTimersByTime(2));
    expect(container.querySelector("[data-slot=skeleton]")).not.toBeNull();
    // Hold: `loading` is only the pending flag; the chip content returns when it clears.
    rerender(<Chip>npm</Chip>);
    expect(chip().textContent).toBe("npm");
  });

  it("V10 CHP-08 warns above 32 characters or on spaces in a scoped value", () => {
    renderWithProviders(
      <Chip variant="scoped" label="env">
        {"x".repeat(33)}
      </Chip>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    resetWarnOnce();
    render(
      <Chip variant="scoped" label="env">
        two words
      </Chip>,
    );
    expect(warns).toHaveBeenCalledTimes(2);
    resetWarnOnce();
    render(
      <Chip variant="scoped" label="env">
        prod
      </Chip>,
    );
    expect(warns).toHaveBeenCalledTimes(2);
  });

  it("V11 CHP-01 the variants use neutral tokens only", () => {
    const all = [
      chipVariants({ variant: "chip" }),
      chipVariants({ variant: "scoped" }),
      chipVariants({ variant: "inherited" }),
    ].join(" ");
    const src = readFileSync(
      "src/components/chip-scoped-label/chip-scoped-label.variants.ts",
      "utf8",
    );
    for (const cls of `${all} ${src}`.match(/\b(?:bg|text|border)-[a-z-]+/g) ??
      []) {
      expect(cls).toMatch(
        /^(bg-bg-surface|bg-bg-subtle|bg-bg-inset|bg-transparent|border-border-default|border-border|border-r|border-0|text-fg-default|text-fg-muted|text-small|text-mono-small|bg-skeleton)/,
      );
    }
    expect(src).not.toMatch(/verdict|brand|#[0-9a-f]{3,6}\b/i);
  });

  it("V12 CC-36 messages override the defaults", () => {
    renderWithProviders(
      <Chip
        variant="scoped"
        label="tenant"
        messages={{ scopedSeparator: " = " }}
      >
        x
      </Chip>,
    );
    expect(document.body.textContent).toBe("tenant = x");
  });

  it("CC-36: the default copy reads in English", () => {
    const { result } = renderHook(() => useChipMessages(), { wrapper: i18n });
    expect(result.current.overflowLabel(4)).toBe("Show 4 more");
    expect(result.current.inheritedLabel).toBe("Inherited from organization");
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <ChipGroup aria-label="Fixture group">
        <Chip variant="inherited" />
        <Chip>Fixture a</Chip>
        <Chip>Fixture b</Chip>
        <Chip>Fixture c</Chip>
        <Chip>Fixture d</Chip>
        <Chip>Fixture e</Chip>
        <Chip loading>Fixture f</Chip>
      </ChipGroup>,
      { locale: "en-XA" },
    );
    await screen.findByRole("group");
    expect(
      untranslatedText(container, {
        allow: [/^Fixture [a-f]$/, "Fixture group"],
      }),
    ).toEqual([]);
  });
});

describe("ChipGroup", () => {
  it("V7 CHP-02 CHP-03 renders every chip and one trigger per limit", () => {
    const { container } = renderWithProviders(
      <ChipGroup>
        {Array.from({ length: 9 }, (_, i) => (
          <Chip key={i}>{`s${i}`}</Chip>
        ))}
      </ChipGroup>,
    );
    expect(container.querySelectorAll("[data-slot=chip]")).toHaveLength(9);
    expect(triggers(container)).toEqual([
      ["4", "+5"],
      ["3", "+6"],
      ["2", "+7"],
      ["1", "+8"],
    ]);
    expect(
      screen.getAllByRole("button", { hidden: true })[0],
    ).toHaveAccessibleName("Show 5 more");
  });

  it("V7 CHP-03 no trigger when everything fits a tier", () => {
    const { container } = renderWithProviders(group(3));
    expect(triggers(container)).toEqual([
      ["2", "+1"],
      ["1", "+2"],
    ]);
    expect(triggers(render(group(1)).container)).toEqual([]);
  });

  it("V7 CHP-02 the popover lists all chips and closes on Escape with focus restored", async () => {
    const { container, user } = renderWithProviders(group(5));
    const trigger = container.querySelector(
      '[data-limit="4"]',
    ) as HTMLButtonElement;
    expect(trigger.getAttribute("data-state")).toBe("closed");
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getAllByText(/:read$/)).toHaveLength(5);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(trigger).toHaveFocus();
  });

  it("V7 CHP-03 hides chips by index through container and density tiers", () => {
    const { container } = renderWithProviders(group(5));
    const cls = [...container.querySelectorAll("[data-slot=chip]")].map(
      (c) => c.className,
    );
    expect(cls[0]).not.toMatch(/hidden/);
    expect(cls[1]).toContain("@max-cq-xs/vp:hidden");
    expect(cls[2]).toContain("@max-cq-md/x-table:hidden");
    expect(cls[3]).toContain("compact:hidden");
    expect(cls[4]).toMatch(/(^| )hidden/);
  });

  it("V7 the group is a labelled group only when it has a name; overflowLabel is overridable", () => {
    const { container, unmount } = renderWithProviders(
      group(5, {
        "aria-label": "Scopes",
        overflowLabel: (n: number) => `Zeige ${n}`,
      }),
    );
    expect(screen.getByRole("group", { name: "Scopes" })).toBe(
      container.firstElementChild,
    );
    expect(container.querySelector('[data-limit="4"]')).toHaveAttribute(
      "aria-label",
      "Zeige 1",
    );
    unmount(); // one LiveRegionProvider at a time (LVR-01)
    expect(
      renderWithProviders(group(2)).container.firstElementChild?.hasAttribute(
        "role",
      ),
    ).toBe(false);
  });

  it("V3 axe clean with overflow", async () => {
    const { container } = renderWithProviders(
      group(5, { "aria-label": "Scopes" }),
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
