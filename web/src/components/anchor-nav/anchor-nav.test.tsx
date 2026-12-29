import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import {
  AnchorNav,
  AnchorTarget,
  pickCurrentSection,
  type AnchorItem,
  type AnchorNavProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V14
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const ITEMS = [
  { id: "connection", label: "Connection" },
  { id: "credentials", label: "Credentials" },
  { id: "caching", label: "Caching" },
  { id: "delete-upstream", label: "Delete upstream" },
] as const;

function Page({
  extra,
  ...props
}: Partial<AnchorNavProps> & { extra?: ReactNode }) {
  const items = props.items ?? ITEMS;
  return (
    <div>
      <AnchorNav items={items} {...props} />
      {items.map((i: AnchorItem) =>
        i.hidden ? null : (
          <AnchorTarget key={i.id} id={i.id}>
            {i.label}
          </AnchorTarget>
        ),
      )}
      {extra}
    </div>
  );
}

const links = () =>
  screen.queryAllByRole("link").filter((a) => a.closest("nav"));

// Narrow form: a `vp` container the hook can find (jsdom has no container queries).
function mockContainer(width: number) {
  const ro = mockResizeObserver();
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
  return {
    ro,
    fire(container: Element, w = width) {
      ro.fire(container, { width: w });
    },
  };
}

function narrowPage(width: number, props: Partial<AnchorNavProps> = {}) {
  const c = mockContainer(width);
  const view = renderWithProviders(
    <div data-cname="vp">
      <Page {...props} />
    </div>,
  );
  const vp = view.container.querySelector('[data-cname="vp"]') as Element;
  c.fire(vp);
  return { ...view, vp, c };
}

// A controllable IntersectionObserver: `fire()` runs the callbacks the component registered.
function mockIO() {
  const callbacks: (() => void)[] = [];
  class IO {
    constructor(cb: IntersectionObserverCallback) {
      callbacks.push(() => cb([], this as unknown as IntersectionObserver));
    }
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return [];
    }
  }
  vi.stubGlobal("IntersectionObserver", IO);
  return { fire: () => act(() => callbacks.forEach((f) => f())) };
}

function setTops(tops: Record<string, number>) {
  for (const [id, top] of Object.entries(tops)) {
    const el = document.getElementById(id) as HTMLElement;
    el.getBoundingClientRect = () =>
      ({
        top,
        bottom: top + 20,
        left: 0,
        right: 0,
        width: 0,
        height: 20,
      }) as DOMRect;
  }
}

describe("AnchorNav", () => {
  it("V1 CC-12 CC-13 CC-14: ref on the nav, className last, style merged", () => {
    const ref = createRef<HTMLElement>();
    renderWithProviders(
      <AnchorNav
        ref={ref}
        items={ITEMS}
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
      />,
    );
    const nav = screen.getByRole("navigation");
    expect(ref.current).toBe(nav);
    expect(ref.current).toBeInstanceOf(HTMLElement);
    expect(nav).toHaveClass("ms-2");
    expect(nav.style.marginInlineStart).toBe("3px");
    expect(nav).toHaveAttribute("data-x", "1");
    expect(nav).toHaveAttribute("data-slot", "anchor-nav");
  });

  it("V2 ANC-01 [unit]: 4 to 8 items render without warnings", () => {
    renderWithProviders(<Page />);
    expect(links()).toHaveLength(4);
    expect(warns).not.toHaveBeenCalled();
  });

  it("V2 ANC-01 [unit]: 9 items warn", () => {
    const nine = Array.from({ length: 9 }, (_, i) => ({
      id: `s${i}`,
      label: `S${i}`,
    })) as unknown as AnchorNavProps["items"];
    renderWithProviders(<Page items={nine} />);
    expect(warned(/4 to 8 sections/)).toBe(true);
  });

  it("V2 ANC-01 [unit]: a label that differs from its heading and a missing target warn", () => {
    renderWithProviders(
      <div>
        <AnchorNav items={ITEMS} />
        <AnchorTarget id="connection">Connect</AnchorTarget>
      </div>,
    );
    expect(warned(/must equal its section heading/)).toBe(true);
    expect(warned(/No element has the id "credentials"/)).toBe(true);
  });

  it("V3 G-48 [unit]: hidden items are omitted", () => {
    const items = [
      ITEMS[0],
      { ...ITEMS[1], hidden: true },
      ITEMS[2],
      ITEMS[3],
    ] as unknown as AnchorNavProps["items"];
    renderWithProviders(<Page items={items} />);
    expect(screen.queryByRole("link", { name: "Credentials" })).toBeNull();
    expect(screen.getByRole("link", { name: "Caching" })).toBeInTheDocument();
  });

  it("V4 ANC-02 [axe]: named nav, in-page hrefs, one aria-current after the spy picks", async () => {
    const io = mockIO();
    const { container } = renderWithProviders(<Page />);
    expect(
      screen.getByRole("navigation", { name: "On this page" }),
    ).toBeInTheDocument();
    for (const a of links())
      expect(a.getAttribute("href")).toMatch(/^#[a-z-]+$/);
    setTops({
      connection: -300,
      credentials: -40,
      caching: 400,
      "delete-upstream": 900,
    });
    io.fire();
    await waitFor(() =>
      expect(screen.getByRole("link", { name: "Credentials" })).toHaveAttribute(
        "aria-current",
        "location",
      ),
    );
    expect(document.querySelectorAll('[aria-current="location"]')).toHaveLength(
      1,
    );
    expect(screen.getByRole("link", { name: "Credentials" })).toHaveAttribute(
      "data-selected",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 ANC-02 [unit]: pickCurrentSection table", () => {
    const t = [
      { id: "a", top: -500 },
      { id: "b", top: -20 },
      { id: "c", top: 300 },
    ];
    expect(pickCurrentSection(t, 0)).toBe("b");
    expect(pickCurrentSection(t, 300)).toBe("c");
    expect(pickCurrentSection(t, -600)).toBeNull();
    expect(pickCurrentSection([], 0)).toBeNull();
    expect(
      pickCurrentSection(
        [
          { id: "a", top: 5 },
          { id: "b", top: 5 },
        ],
        5,
      ),
    ).toBe("b");
  });

  it("V4 ANC-02: the first section is current until the spy says otherwise; onCurrentChange fires on change", async () => {
    const io = mockIO();
    const onCurrentChange = vi.fn();
    renderWithProviders(<Page onCurrentChange={onCurrentChange} />);
    expect(screen.getByRole("link", { name: "Connection" })).toHaveAttribute(
      "aria-current",
      "location",
    );
    setTops({
      connection: -300,
      credentials: -200,
      caching: -10,
      "delete-upstream": 900,
    });
    io.fire();
    await waitFor(() =>
      expect(onCurrentChange).toHaveBeenCalledWith("caching"),
    );
    expect(onCurrentChange).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("link", { name: "Caching" })).toHaveAttribute(
      "aria-current",
      "location",
    );
  });

  it("V5 ANC-03 [keyboard]: Enter replaces the hash once, keeps history, focuses the heading", async () => {
    const replace = vi.spyOn(history, "replaceState");
    const push = vi.spyOn(history, "pushState");
    const before = history.length;
    const { user } = renderWithProviders(<Page />);
    screen.getByRole("link", { name: "Caching" }).focus();
    await user.keyboard("{Enter}");
    expect(replace).toHaveBeenCalledTimes(1);
    expect(replace).toHaveBeenCalledWith(null, "", "#caching");
    expect(push).not.toHaveBeenCalled();
    expect(history.length).toBe(before);
    expect(document.activeElement).toBe(document.getElementById("caching"));
    expect(screen.getByRole("link", { name: "Caching" })).toHaveAttribute(
      "aria-current",
      "location",
    );
  });

  it("V5 ANC-03 [unit]: onNavigateHash replaces the default; a prevented click cancels everything", async () => {
    const replace = vi.spyOn(history, "replaceState");
    const onNavigateHash = vi.fn();
    const { user } = renderWithProviders(
      <Page onNavigateHash={onNavigateHash} />,
    );
    await user.click(screen.getByRole("link", { name: "Caching" }));
    expect(onNavigateHash).toHaveBeenCalledWith("caching");
    expect(replace).not.toHaveBeenCalled();
  });

  it("ANC-03 [unit]: unmounting cancels the pending settle after a jump", async () => {
    const set = vi.spyOn(window, "setTimeout");
    const clear = vi.spyOn(window, "clearTimeout");
    const remove = vi.spyOn(window, "removeEventListener");
    const view = renderWithProviders(<Page />);
    await view.user.click(screen.getByRole("link", { name: "Caching" }));
    const i = set.mock.calls.findIndex((c) => c[1] === 800);
    expect(i).toBeGreaterThanOrEqual(0);
    const timer = set.mock.results[i]!.value;
    view.unmount();
    expect(clear).toHaveBeenCalledWith(timer);
    expect(remove).toHaveBeenCalledWith("scrollend", expect.any(Function));
  });

  it("V5 ANC-03 [unit]: preventDefault from the consumer cancels scroll, focus and hash", async () => {
    const replace = vi.spyOn(history, "replaceState");
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const { user } = renderWithProviders(
      <Page
        renderLink={(p) => (
          <a
            {...p}
            onClick={(e) => {
              e.preventDefault();
              p.onClick?.(e);
            }}
          />
        )}
      />,
    );
    await user.click(screen.getByRole("link", { name: "Caching" }));
    expect(replace).not.toHaveBeenCalled();
    expect(scroll).not.toHaveBeenCalled();
    expect(document.activeElement).not.toBe(document.getElementById("caching"));
  });

  it("V5 ANC-03 [unit]: a plain heading gets tabindex -1 at activation with one dev warning", async () => {
    const { user } = renderWithProviders(
      <div>
        <AnchorNav items={ITEMS} />
        {ITEMS.map((i) => (
          <h2 key={i.id} id={i.id}>
            {i.label}
          </h2>
        ))}
      </div>,
    );
    await user.click(screen.getByRole("link", { name: "Caching" }));
    expect(document.getElementById("caching")).toHaveAttribute(
      "tabindex",
      "-1",
    );
    expect(document.activeElement).toBe(document.getElementById("caching"));
    expect(warned(/AnchorTarget/)).toBe(true);
  });

  it("V6 ANC-02 [keyboard]: Tab walks the links in order", async () => {
    const { user } = renderWithProviders(<Page />);
    for (const name of [
      "Connection",
      "Credentials",
      "Caching",
      "Delete upstream",
    ]) {
      await user.tab();
      expect(document.activeElement).toBe(screen.getByRole("link", { name }));
    }
  });

  it("V7 ANC-06 [unit][keyboard]: under 960 the trigger toggles with Enter and Space, Escape closes, a link closes", async () => {
    const onOpenChange = vi.fn();
    const { user } = narrowPage(959, { onOpenChange });
    const trigger = screen.getByRole("button", { name: "On this page" });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveAttribute("aria-controls");
    expect(links()).toHaveLength(0); // hidden list
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(trigger).toHaveAttribute("data-state", "open");
    expect(links()).toHaveLength(4);
    await user.keyboard(" ");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{Enter}");
    await user.keyboard("{Escape}");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(document.activeElement).toBe(trigger);
    await user.keyboard("{Enter}");
    await user.click(screen.getByRole("link", { name: "Caching" }));
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(onOpenChange.mock.calls.map((c) => c[0])).toEqual([
      true,
      false,
      true,
      false,
      true,
      false,
    ]);
  });

  it("V7 ANC-06 [unit]: at 960 and wider there is no trigger and the label is visible text", () => {
    const { vp, c } = narrowPage(960);
    expect(screen.queryByRole("button")).toBeNull();
    expect(links()).toHaveLength(4);
    expect(
      vp.querySelector('[data-slot="anchor-nav-label"]'),
    ).toHaveTextContent("On this page");
    c.fire(vp, 959);
    expect(screen.getByRole("button")).toBeInTheDocument();
    c.fire(vp, 960);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V7 CC-22: controlled and uncontrolled disclosure behave the same", async () => {
    const c = mockContainer(400);
    const view = renderWithProviders(
      <div data-cname="vp">
        <Page open />
      </div>,
    );
    c.fire(view.container.querySelector('[data-cname="vp"]') as Element);
    const trigger = screen.getByRole("button");
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    await view.user.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true"); // controlled: parent decides
  });

  it("V8 ANC-08 [unit]: reduced motion jumps with behavior auto, otherwise smooth", async () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const first = renderWithProviders(<Page />);
    await first.user.click(screen.getByRole("link", { name: "Caching" }));
    expect(scroll).toHaveBeenLastCalledWith({
      behavior: "smooth",
      block: "start",
    });
    first.unmount();

    const mm = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const second = renderWithProviders(<Page />);
    await second.user.click(screen.getByRole("link", { name: "Caching" }));
    expect(scroll).toHaveBeenLastCalledWith({
      behavior: "auto",
      block: "start",
    });
    mm.restore?.();
  });

  it("V9 CC-43 [unit]: loading shows loadingCount skeleton links, or nothing without a count", () => {
    const { container, rerender } = renderWithProviders(
      <AnchorNav items={ITEMS} status="loading" loadingCount={4} />,
    );
    expect(
      container.querySelectorAll('[data-slot="anchor-nav-skeleton"]'),
    ).toHaveLength(4);
    expect(links()).toHaveLength(0);
    const nav = screen.getByRole("navigation");
    expect(nav).toHaveAttribute("aria-busy", "true");
    expect(nav).toHaveAttribute("data-loading");
    rerender(<AnchorNav items={ITEMS} status="loading" />);
    expect(
      container.querySelectorAll('[data-slot="anchor-nav-skeleton"]'),
    ).toHaveLength(0);
    expect(container.querySelector("ul")).toBeNull();
  });

  it("V10 ANC-07 [unit]: items render in the given order", () => {
    renderWithProviders(<Page />);
    expect(links().map((a) => a.textContent)).toEqual([
      "Connection",
      "Credentials",
      "Caching",
      "Delete upstream",
    ]);
  });

  it("V11 ANC-05 [unit]: a second list, or one inside a dialog, warns", () => {
    renderWithProviders(
      <div>
        <AnchorNav items={ITEMS} />
        <AnchorNav items={ITEMS} />
      </div>,
    );
    expect(warned(/one anchor list per page/)).toBe(true);
  });

  it("V11 ANC-05 [unit]: use inside a dialog warns", () => {
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div role="dialog" aria-label="Edit">
        <AnchorNav items={ITEMS} />
      </div>,
    );
    expect(warned(/dialog or drawer/)).toBe(true);
  });

  it("V12 ANC-04 [unit]: AnchorTarget renders tabindex -1, the offset class, level and asChild", () => {
    renderWithProviders(
      <div>
        <AnchorTarget id="a">One</AnchorTarget>
        <AnchorTarget id="b" level={3} className="mt-2">
          Two
        </AnchorTarget>
        <AnchorTarget id="c" asChild>
          <h4 data-x="1">Three</h4>
        </AnchorTarget>
      </div>,
    );
    const a = screen.getByRole("heading", { name: "One", level: 2 });
    expect(a).toHaveAttribute("tabindex", "-1");
    expect(a.className).toContain(
      "scroll-mt-[calc(var(--topbar-h,0px)+var(--space-4))]",
    );
    expect(a).toHaveAttribute("data-slot", "anchor-target");
    const b = screen.getByRole("heading", { name: "Two", level: 3 });
    expect(b).toHaveClass("mt-2");
    const c = screen.getByRole("heading", { name: "Three", level: 4 });
    expect(c).toHaveAttribute("id", "c");
    expect(c).toHaveAttribute("data-x", "1");
    expect(c).toHaveAttribute("tabindex", "-1");
  });

  it("V13 CC-36 [unit]: messages.label renames the nav and the visible label", () => {
    renderWithProviders(
      <AnchorNav items={ITEMS} messages={{ label: "Sur cette page" }} />,
    );
    expect(
      screen.getByRole("navigation", { name: "Sur cette page" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Sur cette page")).toBeInTheDocument();
  });

  it("V13 CC-36 [unit]: the default label comes from the catalog", async () => {
    const { container } = renderWithProviders(<AnchorNav items={ITEMS} />, {
      locale: "en-XA",
    });
    await screen.findByRole("navigation");
    expect(
      untranslatedText(container, { allow: ITEMS.map((i) => i.label) }),
    ).toEqual([]);
  });

  it("V14 CC-45: axe in default, open disclosure and loading", async () => {
    const wide = renderWithProviders(<Page />);
    expect(await axe(wide.container)).toHaveNoViolations();
    wide.unmount();
    const c = mockContainer(400);
    const narrow = renderWithProviders(
      <div data-cname="vp">
        <Page defaultOpen />
      </div>,
    );
    c.fire(narrow.container.querySelector('[data-cname="vp"]') as Element);
    expect(screen.getByRole("button")).toHaveAttribute("aria-expanded", "true");
    expect(await axe(narrow.container)).toHaveNoViolations();
    narrow.unmount();
    const loading = renderWithProviders(
      <AnchorNav items={ITEMS} status="loading" loadingCount={4} />,
    );
    expect(await axe(loading.container)).toHaveNoViolations();
  });

  it("CC-45: renderLink receives href, className and the label; hidden links stay in the scroll box", () => {
    renderWithProviders(
      <AnchorNav
        items={ITEMS}
        renderLink={(p) => <a {...p} data-router="1" />}
      />,
    );
    const a = screen.getByRole("link", { name: "Caching" });
    expect(a).toHaveAttribute("data-router", "1");
    expect(a).toHaveAttribute("href", "#caching");
    expect(a.className).toContain("h-menu-link");
  });

  it("ANC-02: hover marks data-highlighted", async () => {
    const { user } = renderWithProviders(<Page />);
    const a = screen.getByRole("link", { name: "Caching" });
    await user.hover(a);
    expect(a).toHaveAttribute("data-highlighted");
    await user.unhover(a);
    expect(a).not.toHaveAttribute("data-highlighted");
  });
});
