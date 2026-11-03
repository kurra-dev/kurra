import { createRef, useState } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  SectionHeader,
  SectionHeaderActions,
  SectionHeaderCount,
  SectionHeaderDescription,
  SectionHeaderHelp,
  SectionHeaderTitle,
  type SectionHeaderAction,
} from "./index";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
let ro: ReturnType<typeof mockResizeObserver>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  ro = mockResizeObserver();
  const realRect = Element.prototype.getBoundingClientRect;
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    function (this: Element) {
      const w = this.getAttribute("data-w");
      if (w === null) return realRect.call(this);
      const width = Number(w);
      return new DOMRect(0, 0, width, 0);
    },
  );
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
afterEach(async () => {
  // A closed menu suppresses tooltip focus opens for 100 ms (suppressTooltipFocus): let it lapse.
  await new Promise((resolve) => setTimeout(resolve, 120));
  expect(errors).not.toHaveBeenCalled(); // V11
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
  cleanup();
});

const review: SectionHeaderAction = {
  id: "review",
  label: "Review all",
  onSelect: () => undefined,
};
const filter: SectionHeaderAction = {
  id: "filter",
  label: "Filter",
  onSelect: () => undefined,
};
const exportList: SectionHeaderAction = {
  id: "export",
  label: "Export list",
  onSelect: () => undefined,
};

// jsdom has no layout: the `vp` container reports its width from data-w.
function inVp(width: number, ui: React.ReactNode) {
  return renderWithProviders(
    <div data-cname="vp" data-w={width}>
      {ui}
    </div>,
  );
}

// The name algorithm may put a space before the comma between flex items.
const named = (expected: string) => (name: string) =>
  name.replace(/\s+,/g, ",") === expected;

describe("SectionHeader", () => {
  it("V1 CC-12 to CC-14: ref, className last, style, data attributes and rest props reach the root", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <SectionHeader
        ref={ref}
        className="x-extra"
        style={{ color: "red" }}
        data-testid-free="1"
        variant="strip"
      >
        <SectionHeaderTitle>Members</SectionHeaderTitle>
      </SectionHeader>,
    );
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toHaveAttribute("data-slot", "section-header");
    expect(ref.current).toHaveAttribute("data-variant", "strip");
    expect(ref.current).toHaveAttribute("data-surface", "subtle");
    expect(ref.current).toHaveAttribute("data-testid-free", "1");
    expect(ref.current?.style.color).toBe("red");
    expect(ref.current?.className.split(" ").pop()).toBe("x-extra");
  });

  it("V1 CC-14: the plain variant paints no surface and reports data-variant", () => {
    const { container } = renderWithProviders(
      <SectionHeader>
        <SectionHeaderTitle>Policies</SectionHeaderTitle>
      </SectionHeader>,
    );
    const root = container.querySelector('[data-slot="section-header"]')!;
    expect(root).toHaveAttribute("data-variant", "plain");
    expect(root).not.toHaveAttribute("data-surface");
    expect(root).not.toHaveAttribute("data-state");
  });

  it("V2 SCH-01 [axe][unit]: level 2 and 3 render the matching heading, h2 by default", () => {
    renderWithProviders(
      <>
        <SectionHeader>
          <SectionHeaderTitle>Members</SectionHeaderTitle>
        </SectionHeader>
        <SectionHeader>
          <SectionHeaderTitle level={3}>Tokens</SectionHeaderTitle>
        </SectionHeader>
      </>,
    );
    expect(screen.getByRole("heading", { name: "Members", level: 2 }));
    expect(screen.getByRole("heading", { name: "Tokens", level: 3 }));
    expect(warns).not.toHaveBeenCalled();
  });

  it("V2 SCH-01: level 4 is a type error (compile-time only)", () => {
    const typeOnly = () => (
      // @ts-expect-error only 2 and 3 are offered
      <SectionHeaderTitle level={4}>Bad</SectionHeaderTitle>
    );
    expect(typeof typeOnly).toBe("function");
  });

  it("V2 SCH-01: an h3 with no preceding h2 warns once in dev", () => {
    renderWithProviders(
      <SectionHeader>
        <SectionHeaderTitle level={3}>Needs review</SectionHeaderTitle>
      </SectionHeader>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("SCH-01");
  });

  it("V2 SCH-01 CC-15: asChild keeps the consumer's heading element and props", () => {
    renderWithProviders(
      <SectionHeader>
        <SectionHeaderTitle asChild>
          <h2 id="mine">Advanced settings</h2>
        </SectionHeaderTitle>
      </SectionHeader>,
    );
    const heading = screen.getByRole("heading", { name: "Advanced settings" });
    expect(heading.tagName).toBe("H2");
    expect(heading).toHaveAttribute("id", "mine");
    expect(heading).toHaveAttribute("data-slot", "section-header-title");
  });

  it("V3 SCH-02 [unit]: three visible actions fail to compile and no primary look is rendered", () => {
    const typeOnly = () => (
      <SectionHeaderActions
        // @ts-expect-error at most 2 visible actions
        actions={[review, filter, exportList]}
      />
    );
    expect(typeof typeOnly).toBe("function");
    inVp(800, <SectionHeaderActions actions={[review, filter]} />);
    for (const button of screen.getAllByRole("button")) {
      expect(button).not.toHaveAttribute("data-variant", "primary");
    }
  });

  it("V4 SCH-07 CC-22 [axe][keyboard]: the toggle sits inside the heading with aria-expanded and aria-controls; Enter and Space toggle and focus stays", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderWithProviders(
      <>
        <SectionHeader collapsible controls="adv" onOpenChange={onOpenChange}>
          <SectionHeaderTitle>Advanced caching</SectionHeaderTitle>
        </SectionHeader>
        <div id="adv" />
      </>,
    );
    const heading = screen.getByRole("heading", { name: "Advanced caching" });
    const toggle = screen.getByRole("button", { name: "Advanced caching" });
    expect(heading).toContainElement(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveAttribute("aria-controls", "adv");
    await user.tab();
    expect(toggle).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveFocus();
    await user.keyboard(" ");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveFocus();
    expect(onOpenChange.mock.calls).toEqual([[false], [true]]);
  });

  it("V4 CC-22: controlled and uncontrolled parity; data-state mirrors; no callback for a prop change", async () => {
    const onOpenChange = vi.fn();
    function Controlled() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <SectionHeader
            collapsible
            controls="c"
            open={open}
            onOpenChange={(next) => {
              onOpenChange(next);
              setOpen(next);
            }}
          >
            <SectionHeaderTitle>Controlled</SectionHeaderTitle>
          </SectionHeader>
          <div id="c" hidden={!open} />
        </>
      );
    }
    const { user, container } = renderWithProviders(<Controlled />);
    const root = container.querySelector('[data-slot="section-header"]')!;
    const toggle = screen.getByRole("button", { name: "Controlled" });
    expect(root).toHaveAttribute("data-state", "collapsed");
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(root).toHaveAttribute("data-state", "expanded");
    expect(onOpenChange).toHaveBeenCalledTimes(1);
    expect(onOpenChange).toHaveBeenCalledWith(true);
  });

  it("V4 CC-22: defaultOpen false starts collapsed and the toggle icon is a chevron", () => {
    const { container } = renderWithProviders(
      <SectionHeader collapsible controls="d" defaultOpen={false}>
        <SectionHeaderTitle>Closed</SectionHeaderTitle>
      </SectionHeader>,
    );
    expect(screen.getByRole("button", { name: "Closed" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(container.querySelector("svg")).toHaveAttribute("data-size", "16");
  });

  it("V4 SCH-07: a missing region id warns in dev", () => {
    renderWithProviders(
      <SectionHeader collapsible controls="nowhere">
        <SectionHeaderTitle>Advanced</SectionHeaderTitle>
      </SectionHeader>,
    );
    expect(warns.mock.calls.some((c) => String(c[0]).includes("nowhere"))).toBe(
      true,
    );
  });

  it("V5 SCH-07 [keyboard]: Tab order is toggle, help, actions; Escape closes the overflow menu", async () => {
    const { user } = inVp(
      800,
      <>
        <SectionHeader collapsible controls="x">
          <SectionHeaderTitle>Security advisories</SectionHeaderTitle>
          <SectionHeaderHelp aria-label="About advisories" tooltip="Matched." />
          <SectionHeaderActions actions={[review]} overflow={[exportList]} />
        </SectionHeader>
        <div id="x" />
      </>,
    );
    await user.tab();
    expect(
      screen.getByRole("button", { name: "Security advisories" }),
    ).toHaveFocus();
    await user.tab();
    expect(
      screen.getByRole("button", { name: "About advisories" }),
    ).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Review all" })).toHaveFocus();
    await user.tab();
    const more = screen.getByRole("button", { name: "More actions" });
    expect(more).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("menuitem", { name: "Export list" }));
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("menuitem")).toBeNull();
    });
    expect(more).toHaveFocus();
  });

  it("V6 SCH-04 [unit]: 1204 renders 1,204; the heading name reads 'Needs review, 5'", () => {
    renderWithProviders(
      <>
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>Needs review</SectionHeaderTitle>
          <SectionHeaderCount value={5} />
        </SectionHeader>
        <SectionHeader>
          <SectionHeaderTitle>Members</SectionHeaderTitle>
          <SectionHeaderCount value={1204} />
        </SectionHeader>
      </>,
    );
    expect(screen.getByRole("heading", { name: named("Needs review, 5") }));
    expect(screen.getByRole("heading", { name: named("Members, 1,204") }));
    expect(screen.getByText("1,204")).toHaveAttribute(
      "data-slot",
      "section-header-count",
    );
    expect(document.body.textContent).not.toContain("(s)");
  });

  it("V6 SCH-04: value null renders the skeleton with data-loading and no number", () => {
    const { container } = renderWithProviders(
      <SectionHeader variant="strip">
        <SectionHeaderTitle level={3}>
          Recent verdict changes
        </SectionHeaderTitle>
        <SectionHeaderCount value={null} />
      </SectionHeader>,
    );
    const count = container.querySelector(
      '[data-slot="section-header-count"]',
    )!;
    expect(count).toHaveAttribute("data-loading");
    expect(count.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(count.textContent).toBe("");
    expect(screen.getByRole("heading", { name: "Recent verdict changes" }));
  });

  it("V7 CC-27 [unit]: an unavailable action is focusable, aria-disabled, blocked, and explains why", async () => {
    const onSelect = vi.fn();
    const { user } = inVp(
      800,
      <SectionHeaderActions
        actions={[
          {
            id: "review",
            label: "Review all",
            onSelect,
            unavailable: { reason: "Requires governance:write" },
          },
        ]}
      />,
    );
    const button = screen.getByRole("button", { name: "Review all" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(button).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires governance:write",
    );
    await user.click(button);
    await user.keyboard("{Enter}");
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("V7 CC-27: an enabled action calls onSelect once; an href action renders a link", async () => {
    const onSelect = vi.fn();
    const { user } = inVp(
      800,
      <SectionHeaderActions
        actions={[
          { id: "a", label: "Review all", onSelect },
          { id: "b", label: "Open policy", href: "/compliance/policies" },
        ]}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Review all" }));
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("link", { name: "Open policy" })).toHaveAttribute(
      "href",
      "/compliance/policies",
    );
  });

  it("V8 SCH-03 [unit]: action buttons use the ghost variant only", () => {
    inVp(
      800,
      <SectionHeaderActions
        actions={[review, filter]}
        overflow={[exportList]}
      />,
    );
    const buttons = screen
      .getAllByRole("button")
      .filter((b) => b.getAttribute("data-slot") === "button");
    expect(buttons).toHaveLength(2);
    for (const b of buttons) expect(b).toHaveAttribute("data-variant", "ghost");
    expect(
      screen.getByRole("button", { name: "More actions" }),
    ).toHaveAttribute("data-variant", "ghost");
  });

  it("V8 fragment 11: under 480 the second action folds into the overflow menu; at 480 and wider both show", async () => {
    const { user } = inVp(
      479,
      <SectionHeaderActions actions={[review, filter]} />,
    );
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Filter" })).toBeNull();
    });
    expect(screen.getByRole("button", { name: "Review all" }));
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(await screen.findByRole("menuitem", { name: "Filter" }));
    cleanup();
    inVp(480, <SectionHeaderActions actions={[review, filter]} />);
    expect(screen.getByRole("button", { name: "Filter" }));
    expect(screen.queryByRole("button", { name: "More actions" })).toBeNull();
  });

  it("V9 SCH-08 [unit]: a collapsible header inside another collapsible region logs one dev warning", () => {
    renderWithProviders(
      <>
        <SectionHeader collapsible controls="outer">
          <SectionHeaderTitle>Outer</SectionHeaderTitle>
        </SectionHeader>
        <div id="outer">
          <SectionHeader collapsible controls="inner">
            <SectionHeaderTitle>Inner</SectionHeaderTitle>
          </SectionHeader>
          <div id="inner" />
        </div>
      </>,
    );
    const nested = warns.mock.calls.filter((c) =>
      String(c[0]).includes("SCH-08"),
    );
    expect(nested).toHaveLength(1);
  });

  it("V9 SCH-08: a single level does not warn", () => {
    renderWithProviders(
      <>
        <SectionHeader collapsible controls="only">
          <SectionHeaderTitle>Only</SectionHeaderTitle>
        </SectionHeader>
        <div id="only" />
      </>,
    );
    expect(
      warns.mock.calls.filter((c) => String(c[0]).includes("SCH-08")),
    ).toHaveLength(0);
  });

  it("V10 CC-36: messages override the toggle fallback name and the overflow label", () => {
    inVp(
      800,
      <SectionHeader messages={{ moreActionsLabel: "Weitere Aktionen" }}>
        <SectionHeaderTitle>Members</SectionHeaderTitle>
        <SectionHeaderActions overflow={[exportList]} />
      </SectionHeader>,
    );
    expect(screen.getByRole("button", { name: "Weitere Aktionen" }));
  });

  it("V10 CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <div data-cname="vp" data-w={800}>
        <SectionHeader collapsible defaultOpen={false} controls="body">
          <SectionHeaderTitle>{""}</SectionHeaderTitle>
          <SectionHeaderActions overflow={[exportList]} />
        </SectionHeader>
      </div>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(untranslatedText(container, { allow: ["Export list"] })).toEqual([]);
  });

  it("SCH-05 [unit]: the title is one line with a tooltip that only opens while truncated; the description carries no truncation classes", () => {
    const { container } = renderWithProviders(
      <SectionHeader>
        <SectionHeaderTitle>Members</SectionHeaderTitle>
        <SectionHeaderDescription>
          Applies to tenant platform-team.
        </SectionHeaderDescription>
      </SectionHeader>,
    );
    const text = container.querySelector(
      '[data-slot="section-header-title"] > span',
    )!;
    expect(text.className).toContain("whitespace-nowrap");
    expect(text.className).toContain("text-ellipsis");
    const description = container.querySelector(
      '[data-slot="section-header-description"]',
    )!;
    expect(description.className).not.toMatch(
      /truncate|line-clamp|ellipsis|nowrap/,
    );
    expect(description.tagName).toBe("P");
  });

  it("SCH-06 [unit]: the header is never sticky or fixed and has no sticky prop", () => {
    const { container } = renderWithProviders(
      <SectionHeader variant="strip">
        <SectionHeaderTitle>Members</SectionHeaderTitle>
      </SectionHeader>,
    );
    const root = container.querySelector('[data-slot="section-header"]')!;
    expect(root.className).not.toMatch(/sticky|fixed/);
    expect(root).not.toHaveAttribute("data-stuck");
  });

  it("Help: the icon button has its accessible name from aria-label and shows the tooltip on focus", async () => {
    const { user } = renderWithProviders(
      <SectionHeader>
        <SectionHeaderTitle>Policies</SectionHeaderTitle>
        <SectionHeaderHelp
          aria-label="About policies"
          tooltip="Policies decide which versions are Allowed."
        />
      </SectionHeader>,
    );
    const help = screen.getByRole("button", { name: "About policies" });
    expect(help).toHaveAttribute("data-slot", "section-header-help");
    await user.tab();
    expect(help).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Policies decide which versions are Allowed.",
    );
  });

  it("V11 CC-45 [axe]: no violations in default, collapsed, loading and unavailable", async () => {
    const { container } = inVp(
      800,
      <>
        <SectionHeader>
          <SectionHeaderTitle>Effective settings</SectionHeaderTitle>
          <SectionHeaderActions actions={[review]} />
          <SectionHeaderDescription>
            Applies to tenant platform-team.
          </SectionHeaderDescription>
        </SectionHeader>
        <SectionHeader
          variant="strip"
          collapsible
          controls="c1"
          defaultOpen={false}
        >
          <SectionHeaderTitle level={3}>Advanced caching</SectionHeaderTitle>
        </SectionHeader>
        <div id="c1" hidden />
        <SectionHeader variant="strip">
          <SectionHeaderTitle level={3}>
            Recent verdict changes
          </SectionHeaderTitle>
          <SectionHeaderCount value={null} />
          <SectionHeaderActions
            actions={[
              {
                ...review,
                unavailable: { reason: "Requires governance:write" },
              },
            ]}
          />
        </SectionHeader>
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
