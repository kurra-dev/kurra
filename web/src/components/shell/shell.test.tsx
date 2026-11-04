import { createRef, type ReactNode } from "react";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { KeyboardShortcutSheet } from "@/components/keyboard-shortcut-sheet";
import { resetWarnOnce } from "@/hooks/dev";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Shell,
  SHELL_SHORTCUTS,
  resolveScopeLanding,
  useShell,
  type ShellProps,
  type ShellSectionData,
} from "./index";
import {
  fixtureAccount,
  fixtureScope,
  fixtureSections,
  fixtureSectionsNoCompliance,
} from "./shell.fixtures";
import { ShellProviders } from "./shell.states";

// jsdom applies no CSS, so the menu and the rail are both exposed: the one-Primary rule is a browser case (P1).
const axeShell = (el: Element) =>
  axe(el, { rules: { "landmark-unique": { enabled: false } } });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let ro: ReturnType<typeof mockResizeObserver>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

// The test runtime's jsdom has no usable localStorage: install a Map-backed one.
function installStorage(broken = false) {
  const map = new Map<string, string>();
  const fail = () => {
    throw new Error("blocked");
  };
  const store = {
    getItem: (k: string) => (broken ? fail() : (map.get(k) ?? null)),
    setItem: (k: string, v: string) => (broken ? fail() : void map.set(k, v)),
    removeItem: (k: string) => void map.delete(k),
    clear: () => map.clear(),
  };
  Object.defineProperty(window, "localStorage", {
    value: store,
    configurable: true,
  });
  return { store, map };
}

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  ro = mockResizeObserver();
  // jsdom has no container-name: the shell root reports its own.
  vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
    const base = realGetComputedStyle(el);
    return new Proxy(base, {
      get(target, prop) {
        const shell = el.getAttribute("data-slot") === "shell";
        if (prop === "containerName") return shell ? "x-shell" : "";
        if (prop === "containerType") return shell ? "inline-size" : "normal";
        const v = Reflect.get(target, prop);
        return typeof v === "function" ? v.bind(target) : v;
      },
    });
  });
  installStorage();
});
afterEach(async () => {
  // The overlay stack restores focus in a deferred task: flush it before the next case.
  vi.useRealTimers();
  await new Promise((resolve) => setTimeout(resolve, 0));
  // CC-45: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  cleanup();
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
  vi.useRealTimers();
  window.innerHeight = 768;
  // Radix leaves its focus guards behind when a modal unmounts open; they would take the next test's first Tab.
  document
    .querySelectorAll("[data-radix-focus-guard]")
    .forEach((n) => n.remove());
  document
    .querySelectorAll("[inert]")
    .forEach((n) => n.removeAttribute("inert"));
});
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const base: ShellProps = {
  sections: fixtureSections,
  searchHref: "#search",
  docsHref: "#docs",
  logo: <a href="#home" aria-label="Kurra home" />,
  scope: fixtureScope,
  account: fixtureAccount,
  current: "access.tokens",
  children: (
    <>
      <h1>Tokens</h1>
      <input type="search" aria-label="Filter" />
    </>
  ),
};

type Setup = {
  props?: Partial<ShellProps>;
  width?: number;
  fake?: boolean;
  extra?: ReactNode;
  locale?: string;
};
function renderShell({ props, width, fake, extra, locale }: Setup = {}) {
  const ui = (p?: Partial<ShellProps>) => (
    <ShellProviders>
      <Shell {...base} {...props} {...p} />
      {extra}
    </ShellProviders>
  );
  const result = renderWithProviders(ui(), { locale });
  const user = fake
    ? userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    : result.user;
  const root = () =>
    result.container.querySelector<HTMLElement>('[data-slot="shell"]')!;
  const resize = (w: number) => ro.fire(root(), { width: w });
  if (width !== undefined) resize(width);
  const menu = () =>
    result.container.querySelector<HTMLElement>('[data-slot="shell-menu"]')!;
  const rail = () =>
    result.container.querySelector<HTMLElement>('[data-slot="shell-rail"]')!;
  return {
    ...result,
    user,
    root,
    resize,
    menu,
    rail,
    rerenderShell: (p?: Partial<ShellProps>) => result.rerender(ui(p)),
  };
}

const sectionNames = ["Registry", "Access", "Compliance", "Organization"];

describe("shell", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the root div, className is last, style merges", () => {
    const ref = createRef<HTMLDivElement>();
    const { root } = renderShell({
      props: { ref, className: "x-custom", style: { minHeight: "7px" } },
    });
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(root());
    expect(root().className.split(" ").pop()).toBe("x-custom");
    expect(root().style.minHeight).toBe("7px");
    expect(root()).toHaveAttribute("data-state", "open");
  });

  it("CC-22 [unit] expanded, collapsed and open behave the same controlled and uncontrolled", async () => {
    const onExpandedChange = vi.fn();
    const first = renderShell({
      props: { defaultExpanded: ["access"], onExpandedChange, current: null },
    });
    const head = () =>
      within(first.menu()).getByRole("button", { name: /^Registry/ });
    expect(head()).toHaveAttribute("aria-expanded", "false");
    await first.user.click(head());
    expect(head()).toHaveAttribute("aria-expanded", "true");
    expect(onExpandedChange).toHaveBeenLastCalledWith(["registry", "access"]);
    first.unmount();

    const onChange = vi.fn();
    const second = renderShell({
      props: {
        expanded: ["access"],
        onExpandedChange: onChange,
        current: null,
      },
    });
    const controlled = within(second.menu()).getByRole("button", {
      name: /^Registry/,
    });
    await second.user.click(controlled);
    expect(onChange).toHaveBeenLastCalledWith(["registry", "access"]);
    // Controlled: the prop stays the truth until the parent changes it.
    expect(controlled).toHaveAttribute("aria-expanded", "false");
    second.rerenderShell({
      expanded: ["registry", "access"],
      onExpandedChange: onChange,
      current: null,
    });
    expect(controlled).toHaveAttribute("aria-expanded", "true");
  });

  it("V2 SHL-03 [unit] five entries in order, Search is a link, wrong order warns", () => {
    const { menu, rail } = renderShell();
    const heads = within(menu())
      .getAllByRole("button")
      .filter((b) => b.hasAttribute("aria-controls"));
    expect(heads.map((b) => b.textContent)).toEqual(sectionNames);
    const first = menu().querySelector("a,button")!;
    expect(first).toHaveAttribute("data-slot", "shell-search-link");
    expect(within(menu()).getByRole("link", { name: /^Search/ })).toBe(first);
    expect(within(rail()).getByRole("link", { name: "Search" })).toBeVisible();
    expect(warned(/order/)).toBe(false);
  });

  it("V2 SHL-03 [unit] a wrong order warns in development", () => {
    const reversed = [...fixtureSections].reverse();
    renderShell({ props: { sections: reversed } });
    expect(warned(/Registry, Access, Compliance, Organization/)).toBe(true);
  });

  it("V3 SHL-08 [unit] hidden sections and items are absent everywhere, no disabled entry", () => {
    const sections: ShellSectionData[] = fixtureSectionsNoCompliance.map((s) =>
      s.id === "access"
        ? {
            ...s,
            items: s.items.map((i) =>
              i.id === "access.roles" ? { ...i, hidden: true } : i,
            ),
          }
        : s.id === "organization"
          ? { ...s, items: s.items.map((i) => ({ ...i, hidden: true })) }
          : s,
    );
    const { menu, rail } = renderShell({
      props: { sections, current: "access.tokens" },
    });
    for (const nav of [menu(), rail()]) {
      expect(within(nav).queryByText("Compliance")).toBeNull();
      expect(
        within(nav).queryByRole("button", { name: "Compliance" }),
      ).toBeNull();
      expect(
        within(nav).queryByRole("button", { name: "Organization" }),
      ).toBeNull();
      expect(nav.querySelector('[aria-disabled="true"],[disabled]')).toBeNull();
    }
    expect(within(menu()).queryByText("Roles")).toBeNull();
    expect(within(menu()).getByText("Permissions")).toBeVisible();
  });

  it("V3 SHL-08 [unit] drawer and flyout omit hidden entries too", async () => {
    const { user, rail } = renderShell({
      props: { sections: fixtureSectionsNoCompliance, defaultOpen: true },
    });
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByText("Compliance")).toBeNull();
    await user.keyboard("{Escape}");
    expect(
      within(rail()).queryByRole("button", { name: /Compliance/ }),
    ).toBeNull();
  });

  it("V4 SHL-04 [axe] exactly one aria-current link, paper chip classes, no brand fill", () => {
    const { menu } = renderShell();
    const current = within(menu()).getAllByRole("link", { current: "page" });
    expect(current).toHaveLength(1);
    expect(current[0]).toHaveTextContent("Tokens");
    const cls = current[0]!.className;
    expect(cls).toContain("aria-[current=page]:bg-bg-surface");
    expect(cls).toContain("aria-[current=page]:[font-weight:600]");
    expect(cls).not.toMatch(/bg-brand|border-l|(^|\s)underline(\s|$)/);
    expect(current[0]).toHaveAttribute("data-selected");
  });

  it("V5 SHL-05 [unit] the current section opens whatever is stored, and again when current moves", () => {
    const { map } = installStorage();
    map.set("kurra:shell:p:expanded", JSON.stringify(["registry"]));
    const { menu, rerenderShell } = renderShell({
      props: { persistKey: "p", current: "access.tokens" },
    });
    const head = (name: string) =>
      within(menu()).getByRole("button", { name: new RegExp(`^${name}`) });
    expect(head("Access")).toHaveAttribute("aria-expanded", "true");
    expect(head("Registry")).toHaveAttribute("aria-expanded", "true");
    expect(head("Compliance")).toHaveAttribute("aria-expanded", "false");
    expect(head("Access").querySelector("[data-current]")).not.toBeNull();
    rerenderShell({ persistKey: "p", current: "governance" });
    expect(head("Compliance")).toHaveAttribute("aria-expanded", "true");
    expect(head("Compliance").querySelector("[data-current]")).not.toBeNull();
    expect(head("Access").querySelector("[data-current]")).toBeNull();
  });

  it("V6 SHL-06 [axe] attention is Governance only, named with plural, shown on a collapsed heading and the rail dot", async () => {
    const { menu, rail, user, rerenderShell } = renderShell({
      props: { current: "governance" },
    });
    expect(
      within(menu()).getByRole("link", { name: "Governance, 5 quarantined" }),
    ).toBeVisible();
    expect(
      within(rail()).getByRole("button", { name: "Compliance, 5 quarantined" }),
    ).toBeVisible();
    expect(
      rail().querySelector(
        '[data-slot="count-badge"][data-variant="attention"]',
      ),
    ).not.toBeNull();
    // Collapsed: the count moves to the heading.
    await user.click(
      within(menu()).getByRole("button", { name: /^Compliance/ }),
    );
    const head = within(menu()).getByRole("button", { name: /^Compliance/ });
    expect(head).toHaveAttribute("aria-expanded", "false");
    expect(head.querySelector('[data-variant="attention"]')).not.toBeNull();
    // The same name reads the same for a count of one.
    const one = fixtureSections.map((s) =>
      s.id === "compliance"
        ? {
            ...s,
            items: s.items.map((i) =>
              i.id === "governance" ? { ...i, attention: { count: 1 } } : i,
            ),
          }
        : s,
    );
    rerenderShell({ sections: one, current: "governance" });
    await user.click(
      within(menu()).getByRole("button", { name: /^Compliance/ }),
    );
    expect(
      within(menu()).getByRole("link", { name: "Governance, 1 quarantined" }),
    ).toBeVisible();
    // Another item with an attention count warns.
    const bad = fixtureSections.map((s) =>
      s.id === "access"
        ? {
            ...s,
            items: s.items.map((i) =>
              i.id === "access.tokens" ? { ...i, attention: { count: 2 } } : i,
            ),
          }
        : s,
    );
    rerenderShell({ sections: bad });
    expect(warned(/Only Governance/)).toBe(true);
  });

  it("V7 SHL-07 [unit] collapse state is remembered per key, blocked storage renders all expanded, Enter and Space toggle", async () => {
    const first = renderShell({ props: { persistKey: "person-1" } });
    let registry = within(first.menu()).getByRole("button", {
      name: /^Registry/,
    });
    expect(registry).toHaveAttribute("aria-expanded", "true");
    await first.user.click(registry);
    expect(registry).toHaveAttribute("aria-expanded", "false");
    first.unmount();

    const again = renderShell({ props: { persistKey: "person-1" } });
    registry = within(again.menu()).getByRole("button", { name: /^Registry/ });
    expect(registry).toHaveAttribute("aria-expanded", "false");
    again.unmount();
    const other = renderShell({ props: { persistKey: "person-2" } });
    expect(
      within(other.menu()).getByRole("button", { name: /^Registry/ }),
    ).toHaveAttribute("aria-expanded", "true");
    other.unmount();

    installStorage(true);
    const blocked = renderShell({ props: { persistKey: "person-1" } });
    for (const name of sectionNames) {
      expect(
        within(blocked.menu()).getByRole("button", {
          name: new RegExp(`^${name}`),
        }),
      ).toHaveAttribute("aria-expanded", "true");
    }
    const head = within(blocked.menu()).getByRole("button", {
      name: /^Registry/,
    });
    head.focus();
    await blocked.user.keyboard("{Enter}");
    expect(head).toHaveAttribute("aria-expanded", "false");
    await blocked.user.keyboard(" ");
    expect(head).toHaveAttribute("aria-expanded", "true");
  });

  it("V8 SHL-09 [axe] menu, rail and the open drawer are Primary navigations, headings are buttons with aria-expanded and aria-controls", async () => {
    const { container, menu, rail, user } = renderShell({
      props: { defaultOpen: true },
    });
    await screen.findByRole("dialog");
    // The open drawer is modal: the page (menu and rail) is inert behind it, so one Primary is exposed.
    expect(screen.getAllByRole("navigation", { name: "Primary" })).toHaveLength(
      1,
    );
    const navs = screen.getAllByRole("navigation", {
      name: "Primary",
      hidden: true,
    });
    expect(navs).toHaveLength(3);
    expect(navs).toContain(menu());
    expect(navs).toContain(rail());
    for (const head of within(menu())
      .getAllByRole("button", { hidden: true })
      .filter((b) => b.hasAttribute("aria-controls"))) {
      expect(head).toHaveAttribute("aria-expanded");
      expect(head.tagName).toBe("BUTTON");
    }
    expect(await axeShell(document.body)).toHaveNoViolations();
    await user.keyboard("{Escape}");
    expect(await axeShell(container)).toHaveNoViolations();
  });

  it("V9 SHL-10 [axe] the rail has the same five entries in order, named by section", () => {
    const { rail } = renderShell();
    const items = [...rail().querySelectorAll('[data-slot="shell-rail-item"]')];
    expect(items.map((i) => i.getAttribute("aria-label"))).toEqual([
      "Search",
      "Registry",
      "Access",
      "Compliance, 5 quarantined",
      "Organization",
    ]);
    expect(items[0]!.tagName).toBe("A");
    expect(items.slice(1).every((i) => i.tagName === "BUTTON")).toBe(true);
    for (const i of items.slice(1)) {
      expect(i).toHaveAttribute("aria-expanded", "false");
      expect(i).toHaveAttribute("aria-controls");
    }
  });

  it("V10 SHL-13 [unit] top bar order, Account and Billing live in the account menu only", async () => {
    const { container, user, menu, rail } = renderShell();
    const part = (s: string) => container.querySelector(s)!;
    const order = [
      part('[data-shell-part="menu-button"]'),
      part('[data-slot="shell-logo"]'),
      part('[data-slot="shell-scope"]'),
      part('[data-shell-part="search-trigger"]'),
      part('[data-shell-part="help"]'),
      part('[data-shell-part="account"]'),
    ];
    for (let i = 0; i < order.length - 1; i++) {
      expect(
        order[i]!.compareDocumentPosition(order[i + 1]!) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }
    expect(within(menu()).queryByText("Billing")).toBeNull();
    expect(within(rail()).queryByText("Billing")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Account menu" }));
    expect(
      await screen.findByRole("menuitem", { name: "Billing" }),
    ).toBeVisible();
    expect(screen.getByRole("menuitem", { name: "Account" })).toBeVisible();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  });

  describe("flyout", () => {
    const rail = () =>
      screen.getAllByRole("navigation", { name: "Primary" })[1]!;
    const item = () =>
      within(rail()).getByRole("button", { name: /^Compliance/ });
    const flyout = () =>
      screen.queryByRole("navigation", { name: "Compliance" });

    it("V11 SHL-11 [unit] opens after 100 ms of hover and closes 200 ms after the pointer left both", async () => {
      vi.useFakeTimers();
      renderShell({ width: 1000 });
      // jsdom has no PointerEvent: enter and leave are dispatched directly.
      const advance = (ms: number) =>
        act(async () => void vi.advanceTimersByTime(ms));
      fireEvent.pointerEnter(item());
      await advance(99);
      expect(flyout()).toBeNull();
      await advance(1);
      expect(flyout()).not.toBeNull();
      expect(item()).toHaveAttribute("aria-expanded", "true");
      fireEvent.pointerLeave(item());
      await advance(199);
      expect(flyout()).not.toBeNull();
      // Entering the flyout holds it open.
      fireEvent.pointerEnter(flyout()!);
      await advance(500);
      expect(flyout()).not.toBeNull();
      fireEvent.pointerLeave(flyout()!);
      await advance(200);
      expect(flyout()).toBeNull();
    });

    it("V11 SHL-11 [keyboard] Enter, Space and ArrowRight open it and focus the first link, Escape returns to the item", async () => {
      const { user } = renderShell({ width: 1000 });
      for (const key of ["{Enter}", " ", "{ArrowRight}"]) {
        item().focus();
        await user.keyboard(key);
        await waitFor(() => expect(flyout()).not.toBeNull());
        await waitFor(() =>
          expect(document.activeElement).toBe(
            within(flyout()!).getByRole("link", { name: /^Governance/ }),
          ),
        );
        await user.keyboard("{Escape}");
        await waitFor(() => expect(flyout()).toBeNull());
        expect(item()).toHaveFocus();
      }
    });

    it("V11 SHL-11 [keyboard] focus leaving the flyout closes it", async () => {
      const { user } = renderShell({ width: 1000 });
      item().focus();
      await user.keyboard("{Enter}");
      await waitFor(() => expect(flyout()).not.toBeNull());
      await user.tab();
      await user.tab();
      await user.tab();
      await user.tab();
      await waitFor(() => expect(flyout()).toBeNull());
    });

    it("V11 SHL-11 [unit] a tap opens it and a second tap closes it (coarse pointer)", async () => {
      renderShell({ width: 1000 });
      class TouchPointerEvent extends MouseEvent {
        pointerType: string;
        constructor(
          type: string,
          init: MouseEventInit & { pointerType?: string } = {},
        ) {
          super(type, init);
          this.pointerType = init.pointerType ?? "mouse";
        }
      }
      vi.stubGlobal("PointerEvent", TouchPointerEvent);
      const el = item();
      fireEvent.pointerDown(el, { pointerType: "touch" });
      fireEvent.click(el, { detail: 1 });
      await waitFor(() => expect(flyout()).not.toBeNull());
      fireEvent.pointerDown(el, { pointerType: "touch" });
      fireEvent.click(el, { detail: 1 });
      await waitFor(() => expect(flyout()).toBeNull());
    });
  });

  describe("drawer", () => {
    it("V12 SHL-12 [keyboard] opens from the menu button, Escape and link activation close it, focus returns to the menu button", async () => {
      const onOpenChange = vi.fn();
      const { user } = renderShell({ props: { onOpenChange } });
      const button = screen.getByRole("button", { name: "Open menu" });
      await user.click(button);
      const dialog = await screen.findByRole("dialog");
      expect(onOpenChange).toHaveBeenLastCalledWith(true);
      expect(
        within(dialog).getByRole("navigation", { name: "Primary" }),
      ).toBeVisible();
      expect(
        within(dialog).getByRole("button", { name: "Close menu" }),
      ).toBeVisible();
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(onOpenChange).toHaveBeenLastCalledWith(false);
      expect(button).toHaveFocus();

      await user.click(button);
      const again = await screen.findByRole("dialog");
      await user.click(within(again).getByRole("link", { name: "Members 24" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(onOpenChange).toHaveBeenLastCalledWith(false);
    });

    it("V12 SHL-12 [keyboard] a click on the scrim closes it, and crossing 768 closes it without a callback", async () => {
      const onOpenChange = vi.fn();
      const { user, resize } = renderShell({ props: { onOpenChange } });
      await user.click(screen.getByRole("button", { name: "Open menu" }));
      await screen.findByRole("dialog");
      onOpenChange.mockClear();
      resize(1000);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(onOpenChange).not.toHaveBeenCalled();
      resize(500);
      expect(screen.queryByRole("dialog")).toBeNull();
      await user.click(screen.getByRole("button", { name: "Open menu" }));
      await screen.findByRole("dialog");
      // A press is pointerdown, pointerup and click: the layer dismisses on the click that completes it.
      const scrim = document.querySelector(
        '[data-slot="overlay-stack-scrim"]',
      ) as Element;
      fireEvent.pointerDown(scrim);
      fireEvent.pointerUp(scrim);
      fireEvent.click(scrim);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    });

    it("V12 SHL-12 [unit] useShell reports the mode and the drawer, and throws outside Shell", () => {
      let seen: ReturnType<typeof useShell> | null = null;
      function Probe() {
        seen = useShell();
        return null;
      }
      const { resize } = renderShell({ props: { children: <Probe /> } });
      expect(seen!.mode).toBe("drawer");
      resize(1000);
      expect(seen!.mode).toBe("rail");
      resize(1400);
      expect(seen!.mode).toBe("full");
      act(() => seen!.setCollapsed(true));
      expect(seen!.mode).toBe("rail");
      expect(() => renderWithProviders(<Probe />)).toThrow(/within Shell/);
    });
  });

  it("V13 SHL-17 [keyboard] the skip link is the first tab stop and focuses the panel", async () => {
    const { user, container, menu } = renderShell();
    // The page moves focus to its heading once mounted; a fresh visit's first Tab starts from the document.
    await new Promise((r) => setTimeout(r, 0));
    document.body.focus();
    await user.tab();
    const skip = screen.getByRole("link", { name: "Skip to main content" });
    expect(skip).toHaveFocus();
    await user.keyboard("{Enter}");
    const main = screen.getByRole("main");
    expect(main).toHaveFocus();
    expect(skip.getAttribute("href")).toBe(`#${main.id}`);
    const bar = container.querySelector('[data-slot="shell-top-bar"]')!;
    expect(
      bar.compareDocumentPosition(menu()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      menu().compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("V14 [keyboard] arrows, Home and End move focus in the menu without changing tab order", async () => {
    const { user, menu } = renderShell();
    const search = within(menu()).getByRole("link", { name: /^Search/ });
    search.focus();
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(
      within(menu()).getByRole("button", { name: /^Registry/ }),
    );
    await user.keyboard("{End}");
    expect(document.activeElement).toBe(
      within(menu()).getByRole("button", { name: "Collapse menu" }),
    );
    await user.keyboard("{Home}");
    expect(document.activeElement).toBe(search);
    await user.keyboard("{ArrowUp}");
    expect(document.activeElement).toBe(search);
    expect(menu().querySelectorAll("[tabindex]")).toHaveLength(0);
  });

  it("V15 SHL-18 [keyboard] / focuses the panel search field, else navigates to Search, and is ignored in fields and behind a modal", async () => {
    const onNavigate = vi.fn();
    const first = renderShell({ props: { onNavigate } });
    const user = first.user;
    await user.keyboard("/");
    expect(screen.getByRole("searchbox", { name: "Filter" })).toHaveFocus();
    expect(onNavigate).not.toHaveBeenCalled();
    await user.keyboard("/");
    expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("/");
    screen.getByRole("searchbox").blur();
    first.unmount();

    const { unmount } = renderShell({
      props: { onNavigate, children: <h1>No field</h1> },
    });
    document.body.focus();
    await user.keyboard("/");
    expect(onNavigate).toHaveBeenCalledWith("#search");
    onNavigate.mockClear();
    unmount();

    renderShell({ props: { onNavigate, defaultOpen: true } });
    await screen.findByRole("dialog");
    await user.keyboard("/");
    expect(onNavigate).not.toHaveBeenCalled();
  });

  it("V16 SHL-18 [keyboard] g then a letter within 1500 ms navigates to the section landing", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onNavigate = vi.fn();
    const { user } = renderShell({ props: { onNavigate }, fake: true });
    await user.keyboard("gc");
    expect(onNavigate).toHaveBeenLastCalledWith("#compliance/governance");
    await user.keyboard("gr");
    expect(onNavigate).toHaveBeenLastCalledWith("#registry/upstreams");
    await user.keyboard("gs");
    expect(onNavigate).toHaveBeenLastCalledWith("#search");
    onNavigate.mockClear();
    await user.keyboard("g");
    act(() => void vi.advanceTimersByTime(1501));
    await user.keyboard("c");
    expect(onNavigate).not.toHaveBeenCalled();
    // In an editable field the chain is ignored.
    screen.getByRole("searchbox").focus();
    await user.keyboard("gc");
    expect(onNavigate).not.toHaveBeenCalled();
  });

  it("an unavailable item is a focusable, disabled, non-link entry with its reason, and chords skip it", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onNavigate = vi.fn();
    const sections = fixtureSections.map((s) =>
      s.id === "registry"
        ? {
            ...s,
            items: s.items.map((i, n) =>
              n === 0 ? { ...i, unavailable: "Not available yet" } : i,
            ),
          }
        : s,
    );
    const { user, menu } = renderShell({
      props: { sections, onNavigate },
      fake: true,
    });
    const entry = within(menu()).getByRole("link", { name: "Upstreams" });
    expect(entry).not.toHaveAttribute("href");
    expect(entry).toHaveAttribute("aria-disabled", "true");
    expect(entry).toHaveAttribute("tabindex", "0");
    expect(entry).not.toHaveAttribute("aria-current");
    for (let i = 0; i < 30 && document.activeElement !== entry; i++) {
      await user.tab();
    }
    expect(entry).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Not available yet",
    );
    await user.click(entry);
    await user.keyboard("{Enter}");
    expect(onNavigate).not.toHaveBeenCalled();
    // `g r` lands on the first Registry item that has a page.
    await user.keyboard("gr");
    expect(onNavigate).toHaveBeenLastCalledWith("#registry/credentials");
  });

  it("V17 [keyboard] [ toggles the collapse at 1280 and up only", async () => {
    const onCollapsedChange = vi.fn();
    const { user, resize, root } = renderShell({
      props: { onCollapsedChange },
      width: 1000,
    });
    await user.keyboard("[[");
    expect(onCollapsedChange).not.toHaveBeenCalled();
    resize(1400);
    await user.keyboard("[[");
    expect(onCollapsedChange).toHaveBeenLastCalledWith(true);
    expect(root()).toHaveAttribute("data-state", "closed");
    await user.keyboard("[[");
    expect(onCollapsedChange).toHaveBeenLastCalledWith(false);
    expect(root()).toHaveAttribute("data-state", "open");
  });

  it("V17b [unit] the footer collapse control shows the key as a kbd chip, named Collapse menu, never raw bracket text", () => {
    const { menu } = renderShell({ width: 1400 });
    const btn = within(menu()).getByRole("button", { name: "Collapse menu" });
    expect(btn).toHaveAttribute("aria-keyshortcuts", "[");
    expect(btn).not.toHaveTextContent("Collapse [");
    const chip = btn.querySelector('kbd[data-slot="kbd-key"]');
    expect(chip).toHaveTextContent("[");
    expect(btn).toHaveTextContent("Collapse");
  });

  it("V18 SHL-18 [unit] the shell never opens the palette from a key and does not consume Ctrl or Cmd K", async () => {
    const onOpenCommandPalette = vi.fn();
    const { user } = renderShell({ props: { onOpenCommandPalette } });
    await user.keyboard("/");
    await user.keyboard("{Control>}k{/Control}");
    const event = new KeyboardEvent("keydown", {
      key: "k",
      ctrlKey: true,
      cancelable: true,
      bubbles: true,
    });
    document.body.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(false);
    expect(onOpenCommandPalette).not.toHaveBeenCalled();
  });

  it("V19 SHL-14 [axe] the scope trigger names Organization and Tenant at every width", () => {
    const { resize } = renderShell();
    for (const w of [500, 1000, 1400]) {
      resize(w);
      expect(
        screen.getByRole("button", {
          name: "Organization Acme Corp, tenant platform-team",
        }),
      ).toBeVisible();
    }
  });

  describe("scope", () => {
    it("V20 SHL-16 [unit] choosing a Tenant calls onScopeChange with no dialog and announces once when the prop changes", async () => {
      const onScopeChange = vi.fn();
      const { user, rerenderShell } = renderShell({ props: { onScopeChange } });
      await user.click(
        screen.getByRole("button", { name: /^Organization Acme Corp/ }),
      );
      const popover = await screen.findByRole("dialog", {
        name: "Switch organization or tenant",
      });
      await user.click(
        within(popover).getByRole("option", { name: "data-eng" }),
      );
      expect(onScopeChange).toHaveBeenCalledTimes(1);
      expect(onScopeChange).toHaveBeenCalledWith({
        organizationId: "acme",
        tenantId: "data-eng",
      });
      expect(screen.queryByRole("alertdialog")).toBeNull();
      await waitFor(() =>
        expect(
          screen.queryByRole("dialog", {
            name: "Switch organization or tenant",
          }),
        ).toBeNull(),
      );
      rerenderShell({
        scope: {
          ...fixtureScope,
          tenant: { id: "data-eng", name: "data-eng" },
        },
      });
      await waitFor(() =>
        expect(screen.getAllByText("Switched to tenant data-eng")).toHaveLength(
          1,
        ),
      );
    });

    it("V20 SHL-16 [unit] resolveScopeLanding: kept, first of section, first of menu, null", () => {
      expect(resolveScopeLanding(fixtureSections, "access.tokens")).toBe(
        "access.tokens",
      );
      const trimmed = fixtureSections.map((s) =>
        s.id === "access"
          ? { ...s, items: s.items.filter((i) => i.id !== "access.tokens") }
          : s,
      );
      // The item is gone from a section that still exists: the section's first item.
      expect(resolveScopeLanding(trimmed, "access.tokens")).toBe(
        "access.members",
      );
      // Its section is hidden too: the first item of the menu.
      const hidden = trimmed.map((s) =>
        s.id === "access" ? { ...s, hidden: true } : s,
      );
      expect(resolveScopeLanding(hidden, "access.tokens")).toBe(
        "registry.upstreams",
      );
      expect(resolveScopeLanding(fixtureSections, null)).toBe(
        "registry.upstreams",
      );
      expect(resolveScopeLanding([], "access.tokens")).toBeNull();
    });

    it("V26 SHL-14 [unit] without organizations the popover lists Tenants only, with them an Organization list above", async () => {
      const first = renderShell({
        props: { scope: { ...fixtureScope, organizations: undefined } },
      });
      await first.user.click(
        screen.getByRole("button", { name: /^Organization Acme Corp/ }),
      );
      await screen.findByRole("dialog", {
        name: "Switch organization or tenant",
      });
      expect(screen.getAllByRole("listbox")).toHaveLength(1);
      expect(screen.getByRole("listbox", { name: "Tenants" })).toBeVisible();
      first.unmount();
      const both = renderShell();
      await both.user.click(
        screen.getByRole("button", { name: /^Organization Acme Corp/ }),
      );
      await screen.findByRole("dialog", {
        name: "Switch organization or tenant",
      });
      const lists = screen.getAllByRole("listbox");
      expect(lists).toHaveLength(2);
      expect(lists[0]).toHaveAccessibleName("Organization");
      expect(lists[1]).toHaveAccessibleName("Tenants");
    });
  });

  it("V21 SHL-20 [unit] an unknown count renders nothing, above 999 reads 999+ with the exact value in a tooltip", async () => {
    const sections = fixtureSections.map((s) =>
      s.id === "registry"
        ? {
            ...s,
            items: [
              { ...s.items[0]!, count: 1200 },
              { ...s.items[1]!, count: null },
              { ...s.items[2]!, count: undefined },
            ],
          }
        : s,
    );
    const { menu, user } = renderShell({ props: { sections, current: null } });
    const upstreams = within(menu()).getByRole("link", { name: /^Upstreams/ });
    expect(upstreams).toHaveTextContent("999+");
    expect(upstreams).toHaveTextContent("1,200");
    for (const name of ["Credentials", "Access"]) {
      const link = within(menu())
        .getAllByRole("link")
        .find((l) => l.textContent === name)!;
      expect(link.querySelector('[data-slot="count-badge"]')).toBeNull();
    }
    for (let i = 0; i < 30 && document.activeElement !== upstreams; i++) {
      await user.tab();
    }
    expect(upstreams).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("1,200");
  });

  it("V22 CC-36 [unit] messages override the skip link and the names", () => {
    renderShell({
      props: {
        messages: {
          skipLinkLabel: "Ir al contenido",
          menuButtonLabel: "Abrir menu",
          primaryNavLabel: "Principal",
          helpLabel: "Ayuda",
        },
      },
    });
    expect(
      screen.getByRole("link", { name: "Ir al contenido" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Abrir menu" }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("navigation", { name: "Principal" }).length,
    ).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Ayuda" })).toBeInTheDocument();
  });

  it("V22 CC-36 [unit] every word and accessible name comes from the catalog, with the scope popover and drawer open", async () => {
    const { container, user } = renderShell({
      locale: "en-XA",
      props: { defaultOpen: true },
    });
    await screen.findByRole("dialog");
    // Fixture data only: the menu labels, names and the logo's name come from the host app. "Search" is the
    // top bar field's own label, which the search field component owns.
    const allow = [
      /^(Registry|Access|Compliance|Organization|Upstreams|Credentials|Members|Tokens|Permissions|Roles)$/,
      /^(Governance|Security advisories|Policies|Settings|Tenants|Activity|Usage & entitlements)$/,
      /^(Acme Corp|Acme Labs|Ada Voss|Kurra home|Search|Filter)$/,
    ];
    expect(untranslatedText(document.body, { allow })).toEqual([]);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const trigger = container.querySelector<HTMLElement>(
      '[data-slot="shell-scope"]',
    )!;
    await user.click(trigger);
    await screen.findAllByRole("listbox");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("V23 CC-45 [axe] axe is clean with the drawer open", async () => {
    const { user } = renderShell({ props: { defaultOpen: true } });
    await screen.findByRole("dialog");
    expect(await axeShell(document.body)).toHaveNoViolations();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V23 CC-45 [axe] axe is clean with the flyout open", async () => {
    const flyout = renderShell({ width: 1000 });
    const item = within(flyout.rail()).getByRole("button", {
      name: /^Compliance/,
    });
    item.focus();
    await flyout.user.keyboard("{Enter}");
    await screen.findByRole("navigation", { name: "Compliance" });
    expect(await axeShell(document.body)).toHaveNoViolations();
  });

  it("V23 CC-45 [axe] axe is clean with a section collapsed", async () => {
    const collapsed = renderShell();
    await collapsed.user.click(
      within(collapsed.menu()).getByRole("button", { name: /^Registry/ }),
    );
    expect(await axeShell(collapsed.container)).toHaveNoViolations();
  });

  it("V24 SHL-18 R-35 [unit] the top-bar trigger names both chords and only calls open, the menu Search entry is a plain link", async () => {
    const onOpenCommandPalette = vi.fn();
    const { container, menu, user } = renderShell({
      props: { onOpenCommandPalette },
    });
    const trigger = container.querySelector(
      '[data-shell-part="search-trigger"]',
    )!;
    expect(trigger).toHaveAttribute("aria-keyshortcuts", "Control+K Meta+K");
    const link = within(menu()).getByRole("link", { name: /^Search/ });
    expect(link).not.toHaveAttribute("aria-keyshortcuts");
    expect(link.querySelector("kbd")).toBeNull();
    expect(menu().querySelector('input[type="search"]')).toBeNull();
    await user.click(trigger);
    expect(onOpenCommandPalette).toHaveBeenCalledTimes(1);
  });

  it("V25 R-23 [unit] data-short is written on the page container and the overlay root under 500px tall, nowhere else", () => {
    renderShell({ width: 1000 });
    const short = () => [...document.querySelectorAll("[data-short]")];
    expect(short()).toHaveLength(0);
    act(() => {
      window.innerHeight = 400;
      window.dispatchEvent(new Event("resize"));
    });
    const marked = short();
    expect(marked).toHaveLength(2);
    expect(marked.map((e) => e.getAttribute("data-slot"))).toEqual(
      expect.arrayContaining(["shell-panel", "overlay-stack-root"]),
    );
    act(() => {
      window.innerHeight = 800;
      window.dispatchEvent(new Event("resize"));
    });
    expect(short()).toHaveLength(0);
  });

  it("V26 SHL-13 SHL-18 [unit] Help without href opens the shortcut sheet, with href it is a link and ? still opens the sheet", async () => {
    const first = renderShell({ extra: <KeyboardShortcutSheet /> });
    const help = screen.getByRole("button", { name: "Help" });
    await first.user.click(help);
    expect(
      await screen.findByRole("dialog", { name: /keyboard shortcuts/i }),
    ).toBeVisible();
    await first.user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    first.unmount();

    const second = renderShell({
      props: { help: { href: "https://docs.example.com" } },
      extra: <KeyboardShortcutSheet />,
    });
    const link = screen.getByRole("link", { name: "Help" });
    expect(link).toHaveAttribute("href", "https://docs.example.com");
    document.body.focus();
    await second.user.keyboard("?");
    expect(
      await screen.findByRole("dialog", { name: /keyboard shortcuts/i }),
    ).toBeVisible();
  });

  it("SHELL_SHORTCUTS lists the shell's own keys for the shortcut sheet registry", () => {
    expect(SHELL_SHORTCUTS.map((s) => s.id)).toEqual([
      "focus-search",
      "go-registry",
      "go-access",
      "go-compliance",
      "go-organization",
      "go-search",
      "toggle-menu",
    ]);
  });
});
