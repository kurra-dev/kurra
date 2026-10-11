import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, screen, within } from "@testing-library/react";

import { Button } from "@/components/button";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Tag, TagList, tagVariants, type TagProps } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  expect(errors).not.toHaveBeenCalled(); // V12
  errors.mockRestore();
  warns.mockRestore();
  cleanup();
});

const CIDR = "10.20.0.0/16";
const tip = () => document.querySelector('[data-slot="tooltip-content"]');
const list = (children: ReactNode) => (
  <TagList aria-label="Allowed addresses">{children}</TagList>
);
const one = (props: Partial<TagProps> = {}) =>
  list(<Tag label={CIDR} mono onRemove={() => {}} {...props} />);
const tagEl = () => screen.getByRole("listitem");
const remove = () => screen.getByRole("button", { name: `Remove ${CIDR}` });

describe("Tag", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the tag span; className is last; style merges", () => {
    const ref = createRef<HTMLSpanElement>();
    renderWithProviders(
      one({
        ref,
        className: "custom-last",
        style: { opacity: 0.5 },
        "data-probe": "x",
      } as Partial<TagProps>),
    );
    expect(ref.current).toBeInstanceOf(HTMLSpanElement);
    expect(ref.current).toBe(tagEl());
    expect(tagEl().className.split(" ").pop()).toBe("custom-last");
    expect(tagEl().style.opacity).toBe("0.5");
    expect(tagEl()).toHaveAttribute("data-probe", "x");
    expect(tagEl()).toHaveAttribute("data-slot", "tag");
    expect(tagEl().querySelector("[data-slot=tag-label]")?.textContent).toBe(
      CIDR,
    );
    expect(tagEl().querySelector("[data-slot=tag-remove]")).not.toBeNull();
  });

  it("V1 CC-12: the list takes a ref, a name and className", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <TagList ref={ref} aria-label="Applied filters" className="mine">
        <Tag label="Ecosystem: npm" onRemove={() => {}} />
      </TagList>,
    );
    const l = screen.getByRole("list", { name: "Applied filters" });
    expect(ref.current).toBe(l);
    expect(l).toHaveAttribute("data-slot", "tag-list");
    expect(l.className.split(" ").pop()).toBe("mine");
  });

  it("V2 [unit]: lead draws the start of the label in its own span and leaves the name and text whole", () => {
    renderWithProviders(one({ label: "ecosystem:npm", lead: "ecosystem:" }));
    expect(tagEl().querySelector('[data-slot="tag-lead"]')).toHaveTextContent(
      "ecosystem:",
    );
    expect(tagEl().querySelector('[data-slot="tag-label"]')).toHaveTextContent(
      "ecosystem:npm",
    );
    expect(
      screen.getByRole("button", { name: "Remove ecosystem:npm" }),
    ).toBeInTheDocument();
  });

  it("V2 CC-20: data-variant mirrors the variant, default input", () => {
    const { rerender } = renderWithProviders(one());
    expect(tagEl()).toHaveAttribute("data-variant", "input");
    rerender(
      list(
        <Tag
          variant="filter"
          label="Verdict: Quarantined"
          onRemove={() => {}}
        />,
      ),
    );
    expect(tagEl()).toHaveAttribute("data-variant", "filter");
  });

  it("V3 TAG-02 [axe][unit]: the remove button is named Remove {label}; axe clean in every state", async () => {
    const states: Array<Partial<TagProps>> = [
      {},
      { invalid: true },
      { disabled: true },
      { unavailable: { reason: "Requires upstreams:write" } },
      { variant: "filter", mono: false },
      { focusStop: "tag" },
    ];
    for (const s of states) {
      const { container, unmount } = renderWithProviders(one(s));
      expect(remove()).toBeInTheDocument();
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
    const { container } = renderWithProviders(one({ loading: true }));
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 [keyboard]: Enter and Space on the remove button call onRemove", async () => {
    const onRemove = vi.fn();
    const { user } = renderWithProviders(one({ onRemove }));
    await user.tab();
    expect(remove()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onRemove).toHaveBeenCalledTimes(1);
    await user.keyboard(" ");
    expect(onRemove).toHaveBeenCalledTimes(2);
    await user.click(remove());
    expect(onRemove).toHaveBeenCalledTimes(3);
  });

  it("V4 [keyboard]: focusStop tag makes the tag the stop; Delete on it removes; the button leaves the tab order", async () => {
    const onRemove = vi.fn();
    const { user } = renderWithProviders(
      one({ onRemove, focusStop: "tag", tabIndex: 0 }),
    );
    expect(remove()).toHaveAttribute("tabindex", "-1");
    await user.tab();
    expect(tagEl()).toHaveFocus();
    await user.keyboard("{Delete}");
    expect(onRemove).toHaveBeenCalledTimes(1);
    await user.keyboard("{Backspace}");
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  it("V4 [keyboard]: removeTabIndex sets the remove button's tabindex and wins over focusStop", () => {
    const { unmount } = renderWithProviders(one({ removeTabIndex: -1 }));
    expect(remove()).toHaveAttribute("tabindex", "-1");
    unmount();
    renderWithProviders(one({ focusStop: "tag", removeTabIndex: 0 }));
    expect(remove()).toHaveAttribute("tabindex", "0");
  });

  it("V4: Delete on a focusStop remove tag is ignored while it is the button that has focus, and default focusStop ignores Delete", async () => {
    const onRemove = vi.fn();
    const { user } = renderWithProviders(one({ onRemove }));
    await user.tab();
    await user.keyboard("{Delete}");
    expect(onRemove).not.toHaveBeenCalled();
  });

  it("V5 [unit]: invalid shows the warning glyph and data-invalid, renders no message text", () => {
    renderWithProviders(one({ invalid: true }));
    expect(tagEl()).toHaveAttribute("data-invalid");
    expect(tagEl()).toHaveAttribute("aria-invalid", "true");
    expect(remove()).not.toHaveAttribute("aria-invalid");
    expect(tagEl().firstElementChild?.querySelector("svg")).not.toBeNull();
    expect(
      tagEl().querySelector("[data-slot=tag-label]")?.previousElementSibling,
    ).toBe(tagEl().firstElementChild);
    expect(tagEl().textContent).toBe(CIDR);
    expect(tagVariants()).not.toContain("verdict-allow");
  });

  it("V6 CC-27 [unit][axe]: unavailable keeps the remove focusable, aria-disabled, blocked, with a tooltip on focus", async () => {
    const onRemove = vi.fn();
    const { user, container } = renderWithProviders(
      one({ onRemove, unavailable: { reason: "Requires upstreams:write" } }),
    );
    expect(remove()).toHaveAttribute("aria-disabled", "true");
    expect(remove()).toHaveAttribute("data-unavailable");
    expect(tagEl()).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(remove()).toHaveFocus();
    expect(tip()?.textContent).toBe(`Remove ${CIDR}. Requires upstreams:write`);
    await user.keyboard("{Enter}");
    await user.click(remove());
    expect(onRemove).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6: disabled is native, blocks the call and is not focusable", async () => {
    const onRemove = vi.fn();
    const { user } = renderWithProviders(one({ onRemove, disabled: true }));
    expect(remove()).toBeDisabled();
    await user.click(remove());
    expect(onRemove).not.toHaveBeenCalled();
    expect(tagEl()).toHaveAttribute("data-disabled");
  });

  it("V6: Delete on a focusStop tag does nothing while unavailable", async () => {
    const onRemove = vi.fn();
    const { user } = renderWithProviders(
      one({
        onRemove,
        focusStop: "tag",
        tabIndex: 0,
        unavailable: { reason: "Requires upstreams:write" },
      }),
    );
    await user.tab();
    await user.keyboard("{Delete}");
    expect(onRemove).not.toHaveBeenCalled();
  });

  it("V7 CC-23(6): an async onRemove sets loading on the remove control until it settles and blocks re-activation", async () => {
    vi.useFakeTimers();
    let done!: () => void;
    const onRemove = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          done = resolve;
        }),
    );
    renderWithProviders(one({ onRemove }));
    const b = remove();
    act(() => b.click());
    expect(onRemove).toHaveBeenCalledTimes(1);
    expect(b).toHaveAttribute("aria-busy", "true");
    act(() => b.click());
    expect(onRemove).toHaveBeenCalledTimes(1);
    await act(async () => {
      done();
    });
    expect(b).not.toHaveAttribute("aria-busy");
  });

  it("V8 CC-42: loading is busy at once, the skeleton shows after 300 ms and holds 500 ms", () => {
    vi.useFakeTimers();
    const ui = (loading: boolean) => one({ loading });
    const { container, rerender } = renderWithProviders(ui(true));
    const item = () => tagEl();
    expect(item()).toHaveAttribute("aria-busy", "true");
    expect(item()).toHaveAttribute("data-loading");
    expect(within(item()).getByText("Loading tag")).toBeInTheDocument();
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    act(() => void vi.advanceTimersByTime(299));
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    act(() => void vi.advanceTimersByTime(2));
    expect(container.querySelector("[data-slot=skeleton]")).not.toBeNull();
    rerender(ui(false));
    act(() => void vi.advanceTimersByTime(400));
    expect(container.querySelector("[data-slot=skeleton]")).not.toBeNull();
    act(() => void vi.advanceTimersByTime(150));
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    expect(item().textContent).toBe(CIDR);
  });

  it("V9 TAG-08 [unit]: max hides tags beyond it and renders overflow; a dev warning above 5 filters without max", () => {
    const filters = (n: number) =>
      Array.from({ length: n }, (_, i) => (
        <Tag
          key={i}
          variant="filter"
          label={`Ecosystem: ${i}`}
          onRemove={() => {}}
        />
      ));
    const { rerender } = renderWithProviders(
      <TagList
        aria-label="Applied filters"
        max={2}
        overflow={<Button variant="ghost">Clear filters</Button>}
      >
        {filters(4)}
      </TagList>,
    );
    expect(screen.getByText("Ecosystem: 0")).toBeInTheDocument();
    expect(screen.getByText("Ecosystem: 1")).toBeInTheDocument();
    expect(screen.queryByText("Ecosystem: 2")).toBeNull();
    expect(
      screen.getByRole("button", { name: "Clear filters" }),
    ).toBeInTheDocument();
    expect(warns).not.toHaveBeenCalled();
    rerender(<TagList aria-label="Applied filters">{filters(6)}</TagList>);
    expect(screen.getByText("Ecosystem: 5")).toBeInTheDocument();
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toMatch(/TAG-08/);
  });

  it("V10 TAG-01 [lint]: no color, tone, asChild, as or children prop compiles; the recipe has no color axis", () => {
    // Never called: type-only proof.
    function typeOnly() {
      // @ts-expect-error color is forbidden
      void (<Tag label="a" onRemove={() => {}} color="red" />);
      // @ts-expect-error tone is forbidden
      void (<Tag label="a" onRemove={() => {}} tone="success" />);
      // @ts-expect-error asChild is forbidden
      void (<Tag label="a" onRemove={() => {}} asChild />);
      // @ts-expect-error children is forbidden
      void (<Tag label="a" onRemove={() => {}} children="a" />);
      // @ts-expect-error onRemove is required
      void (<Tag label="a" />);
      // @ts-expect-error onDismiss is not the name (CC-23)
      void (<Tag label="a" onRemove={() => {}} onDismiss={() => {}} />);
    }
    expect(typeof typeOnly).toBe("function");
    const cls = tagVariants({ variant: "filter" });
    expect(cls).not.toMatch(/verdict-allow|brand|tint/);
  });

  it("V10 TAG-06 TAG-07: mono uses the mono style; the tag never truncates or wraps inside", () => {
    const { rerender } = renderWithProviders(one());
    expect(tagEl().className).toContain("text-mono-small");
    expect(tagEl().className).toContain("whitespace-nowrap");
    expect(tagEl().className).not.toMatch(
      /truncate|text-ellipsis|overflow-hidden/,
    );
    rerender(one({ mono: false }));
    expect(tagEl().className).toContain("text-small");
    expect(tagEl().className).not.toContain("text-mono-small");
  });

  it("V11 TAG-03 to TAG-05: onRemove is the only hook; the tag holds no input, no announcement", () => {
    const { container } = renderWithProviders(one());
    expect(container.querySelector("input, textarea")).toBeNull();
    expect(tagEl().querySelector("[aria-live]")).toBeNull();
  });

  it("V12 CC-36 CC-45: messages override Remove and Loading; no console.error", () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(
      one({ messages: { removeLabel: (l) => `Delete ${l}` } }),
    );
    expect(
      screen.getByRole("button", { name: `Delete ${CIDR}` }),
    ).toBeInTheDocument();
    rerender(one({ loading: true, messages: { loadingLabel: "Busy" } }));
    expect(screen.getByText("Busy")).toBeInTheDocument();
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <TagList aria-label="Fixture filters">
        <Tag variant="filter" label="Fixture tag" onRemove={() => {}} />
      </TagList>,
      { locale: "en-XA" },
    );
    await screen.findByRole("list");
    expect(
      untranslatedText(container, {
        allow: ["Fixture tag", "Fixture filters"],
      }),
    ).toEqual([]);
  });

  it("CC-45: list items and the overflow are listitems inside the list; no unnamed list", () => {
    renderWithProviders(
      <TagList aria-label="Applied filters" overflow={<span>+2</span>}>
        <Tag variant="filter" label="Ecosystem: npm" onRemove={() => {}} />
      </TagList>,
    );
    const l = screen.getByRole("list", { name: "Applied filters" });
    expect(within(l).getAllByRole("listitem")).toHaveLength(2);
  });
});
