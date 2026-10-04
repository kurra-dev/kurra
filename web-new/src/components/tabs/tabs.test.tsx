import { createRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook, screen, waitFor, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";
import { mockResizeObserver } from "@/test/resize-observer";

import {
  Tabs,
  TabsContent,
  TabsLink,
  TabsList,
  TabsTrigger,
  partitionTabs,
  useTabsMessages,
  tabsVariants,
  type TabItem,
  type TabsPageProps,
  type TabsProps,
} from "./index";
import { hiddenCountFor } from "./tabs.model";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V17
  errors.mockRestore();
  warns.mockRestore();
});

const typeOnly = (fn: () => unknown): void => void fn;
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

const item = (id: string, extra: Partial<TabItem> = {}): TabItem => ({
  id,
  label: id[0]!.toUpperCase() + id.slice(1),
  href: `/registry/${id}`,
  ...extra,
});

const org: TabItem[] = [
  item("settings"),
  item("tenants", { count: 4 }),
  item("activity"),
  { id: "usage", label: "Usage & entitlements", href: "/org/usage" },
];

const page = (
  over: Partial<Omit<TabsPageProps, "aria-label" | "aria-labelledby">> = {},
) => (
  <Tabs
    aria-label="Registry"
    current="upstreams"
    items={[
      item("upstreams", { count: 12 }),
      item("credentials", { count: 9 }),
      item("access"),
    ]}
    {...over}
  />
);

function Panel({
  onValueChange,
  unavailable,
}: {
  onValueChange?: (v: string) => void;
  unavailable?: boolean;
}) {
  const [value, setValue] = useState("npm");
  return (
    <Tabs
      variant="panel"
      value={value}
      onValueChange={(v) => {
        setValue(v);
        onValueChange?.(v);
      }}
    >
      <TabsList aria-label="Install snippet">
        <TabsTrigger value="npm">npm</TabsTrigger>
        <TabsTrigger
          value="pnpm"
          unavailable={
            unavailable ? { reason: "Requires packages:read" } : undefined
          }
        >
          pnpm
        </TabsTrigger>
        <TabsTrigger value="yarn">yarn</TabsTrigger>
      </TabsList>
      <TabsContent value="npm">npm install</TabsContent>
      <TabsContent value="pnpm">pnpm add</TabsContent>
      <TabsContent value="yarn">yarn add</TabsContent>
    </Tabs>
  );
}

describe("Tabs", () => {
  it("V1 CC-12 CC-13 CC-14: ref on the nav or div, className last, style merged", () => {
    const navRef = createRef<HTMLElement>();
    const { container, unmount } = renderWithProviders(
      page({ ref: navRef, className: "mt-2", style: { marginInlineStart: 3 } }),
    );
    const nav = container.querySelector('[data-slot="tabs"]') as HTMLElement;
    expect(navRef.current).toBe(nav);
    expect(nav.tagName).toBe("NAV");
    expect(nav.className.split(" ").pop()).toBe("mt-2");
    expect(nav.style.marginInlineStart).toBe("3px");
    unmount();

    const divRef = createRef<HTMLDivElement>();
    const r = renderWithProviders(
      <Tabs
        variant="panel"
        ref={divRef}
        value="a"
        onValueChange={() => {}}
        className="mt-2"
        style={{ marginInlineStart: 3 }}
      >
        <TabsList aria-label="Panel">
          <TabsTrigger value="a">A</TabsTrigger>
        </TabsList>
        <TabsContent value="a">a</TabsContent>
      </Tabs>,
    );
    const div = r.container.querySelector('[data-slot="tabs"]') as HTMLElement;
    expect(divRef.current).toBe(div);
    expect(div.tagName).toBe("DIV");
    expect(div.className.split(" ").pop()).toBe("mt-2");
    expect(div.style.marginInlineStart).toBe("3px");
  });

  it("V2 CC-20 CC-22: data-variant mirrors the variant; the panel is controlled-only", async () => {
    const { container, user, unmount } = renderWithProviders(page());
    expect(container.querySelector('[data-slot="tabs"]')).toHaveAttribute(
      "data-variant",
      "page",
    );
    unmount();
    const onValueChange = vi.fn();
    const r = renderWithProviders(
      <Tabs variant="panel" value="npm" onValueChange={onValueChange}>
        <TabsList aria-label="Install snippet">
          <TabsTrigger value="npm">npm</TabsTrigger>
          <TabsTrigger value="pnpm">pnpm</TabsTrigger>
        </TabsList>
        <TabsContent value="npm">a</TabsContent>
        <TabsContent value="pnpm">b</TabsContent>
      </Tabs>,
    );
    expect(r.container.querySelector('[data-slot="tabs"]')).toHaveAttribute(
      "data-variant",
      "panel",
    );
    await r.user.click(screen.getByRole("tab", { name: "pnpm" }));
    expect(onValueChange).toHaveBeenCalledWith("pnpm");
    // Controlled: the prop did not change, so npm stays selected.
    expect(screen.getByRole("tab", { name: "npm" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    typeOnly(() => {
      const withDefault: TabsProps = {
        variant: "panel",
        value: "a",
        onValueChange: () => {},
        // @ts-expect-error controlled-only: no defaultValue
        defaultValue: "a",
      };
      // @ts-expect-error value is required
      const noValue: TabsProps = { variant: "panel", onValueChange: () => {} };
      return [withDefault, noValue];
    });
    void user;
  });

  it("V3 TAB-02 [axe]: exactly one aria-current, weight 600 on it, no role=tab on page tabs", async () => {
    const { container } = renderWithProviders(page());
    expect(screen.getAllByRole("link", { current: "page" })).toHaveLength(1);
    expect(screen.queryByRole("tab")).toBeNull();
    const cur = screen.getByRole("link", { current: "page" });
    expect(cur.className).toContain("aria-[current=page]:text-body-strong");
    expect(cur).toHaveAttribute("data-selected");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 TAB-02: the panel variant has exactly one selected tab", () => {
    renderWithProviders(<Panel />);
    const selected = screen
      .getAllByRole("tab")
      .filter((t) => t.getAttribute("aria-selected") === "true");
    expect(selected).toHaveLength(1);
    expect(selected[0]).toHaveAttribute("data-state", "active");
  });

  it("V4 TAB-03 [unit]: 8 items warn, 7 do not, all render", () => {
    const seven = ["a", "b", "c", "d", "e", "f", "g"].map((id) => item(id));
    const { unmount } = renderWithProviders(
      <Tabs aria-label="Seven" items={seven} current="a" />,
    );
    expect(warned(/at most 7/)).toBe(false);
    expect(screen.getAllByRole("link")).toHaveLength(7);
    unmount();
    renderWithProviders(
      <Tabs aria-label="Eight" items={[...seven, item("h")]} current="a" />,
    );
    expect(warned(/at most 7/)).toBe(true);
    expect(screen.getAllByRole("link")).toHaveLength(8);
  });

  it("V4 TAB-04 [unit]: a label over 3 words or 24 characters warns; the console labels do not", () => {
    const first = renderWithProviders(
      <Tabs
        aria-label="Console"
        current="a"
        items={[
          item("a", { label: "Security advisories" }),
          item("b", { label: "Usage & entitlements" }),
        ]}
      />,
    );
    expect(warned(/over 3 words/)).toBe(false);
    first.unmount();
    renderWithProviders(
      <Tabs
        aria-label="Long"
        current="a"
        items={[item("a", { label: "Registry upstream credentials list" })]}
      />,
    );
    expect(warned(/over 3 words/)).toBe(true);
  });

  it("V5 TAB-04 TAB-05 [unit]: partitionTabs keeps order, swaps the active tab in, clamps", () => {
    const ids = ["a", "b", "c", "d"];
    expect(partitionTabs(ids, "a", 0)).toEqual({ visible: ids, overflow: [] });
    expect(partitionTabs(ids, "a", 1)).toEqual({
      visible: ["a", "b", "c"],
      overflow: ["d"],
    });
    expect(partitionTabs(ids, "a", 2)).toEqual({
      visible: ["a", "b"],
      overflow: ["c", "d"],
    });
    // The active tab in the overflow swaps with the last visible tab.
    expect(partitionTabs(ids, "d", 1)).toEqual({
      visible: ["a", "b", "d"],
      overflow: ["c"],
    });
    expect(partitionTabs(ids, "c", 2)).toEqual({
      visible: ["a", "c"],
      overflow: ["b", "d"],
    });
    // The first two never move: hidden clamps to length - 2, and to 0 for two or fewer.
    expect(partitionTabs(ids, null, 9).visible).toEqual(["a", "b"]);
    expect(partitionTabs(["a", "b", "c"], null, 2).visible).toEqual(["a", "b"]);
    expect(partitionTabs(["a", "b"], "b", 2)).toEqual({
      visible: ["a", "b"],
      overflow: [],
    });
    expect(partitionTabs([], null, 2)).toEqual({ visible: [], overflow: [] });
    // The thresholds: under 360 two, under 480 one.
    expect(hiddenCountFor(479, 4)).toBe(1);
    expect(hiddenCountFor(480, 4)).toBe(0);
    expect(hiddenCountFor(359, 4)).toBe(2);
    expect(hiddenCountFor(360, 4)).toBe(1);
    expect(hiddenCountFor(300, 3)).toBe(1);
    expect(hiddenCountFor(null, 4)).toBe(0);
  });

  it("V5 TAB-04 TAB-05: the container width moves whole tabs into More and swaps the current one in", () => {
    const ro = mockResizeObserver();
    const { container, rerender } = renderWithProviders(
      <Tabs aria-label="Organization" items={org} current="tenants" />,
    );
    const nav = container.querySelector('[data-slot="tabs"]') as HTMLElement;
    expect(nav).not.toHaveAttribute("data-overflowing");
    ro.fire(nav, { width: 479 });
    expect(nav).toHaveAttribute("data-overflowing");
    expect(screen.getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Settings",
      "Tenants4",
      "Activity",
    ]);
    ro.fire(nav, { width: 359 });
    expect(screen.getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Settings",
      "Tenants4",
    ]);
    expect(screen.getByRole("button", { name: "More, 2 tabs" })).toBeVisible();
    rerender(<Tabs aria-label="Organization" items={org} current="usage" />);
    expect(screen.getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Settings",
      "Usage & entitlements",
    ]);
    ro.fire(nav, { width: 480 });
    expect(nav).not.toHaveAttribute("data-overflowing");
    expect(screen.queryByRole("button", { name: /More/ })).toBeNull();
    ro.restore();
  });

  it("V6 TAB-09 [unit][axe]: an unavailable page tab is focusable, blocked, and explains itself", async () => {
    const onClick = vi.fn();
    const { container, user } = renderWithProviders(
      <Tabs
        aria-label="Access"
        current="members"
        items={[
          item("members"),
          item("roles", { unavailable: { reason: "Requires roles:read" } }),
        ]}
      />,
    );
    const roles = screen.getByRole("link", { name: "Roles" });
    expect(roles).toHaveAttribute("aria-disabled", "true");
    expect(roles).toHaveAttribute("data-unavailable");
    expect(roles).toHaveAttribute("data-disabled");
    roles.addEventListener("click", onClick);
    await user.tab();
    await user.tab();
    expect(roles).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires roles:read",
    );
    expect(roles.getAttribute("aria-describedby")).toBeTruthy();
    const ev = new MouseEvent("click", { bubbles: true, cancelable: true });
    roles.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 TAB-09 TAB-12: the consumer's onClick runs first on an unavailable link, then default is prevented", async () => {
    const order: string[] = [];
    const { user } = renderWithProviders(
      <TabsLink
        href="/x"
        unavailable={{ reason: "Requires x" }}
        onClick={() => order.push("consumer")}
      >
        Roles
      </TabsLink>,
    );
    const roles = screen.getByRole("link", { name: "Roles" });
    // The document listener runs after React's root listener, so it sees the final state.
    const seen = (e: Event) => order.push(String(e.defaultPrevented));
    document.addEventListener("click", seen);
    await user.click(roles);
    document.removeEventListener("click", seen);
    expect(order).toEqual(["consumer", "true"]);
  });

  it("V6 TAB-09 [unit]: panel, ArrowRight focuses an unavailable tab but does not activate it", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Panel unavailable onValueChange={onValueChange} />,
    );
    await user.tab();
    expect(screen.getByRole("tab", { name: "npm" })).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    const pnpm = screen.getByRole("tab", { name: "pnpm" });
    expect(pnpm).toHaveFocus();
    expect(pnpm).toHaveAttribute("aria-disabled", "true");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(screen.getByRole("tab", { name: "npm" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await user.click(pnpm);
    expect(onValueChange).not.toHaveBeenCalled();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "yarn" })).toHaveFocus();
    expect(onValueChange).toHaveBeenCalledWith("yarn");
  });

  it("V7 TAB-09 [unit]: a locked tab shows the lock before the label, stays reachable, name says locked", async () => {
    const { container, user } = renderWithProviders(
      <Tabs
        aria-label="Organization"
        current="settings"
        items={[
          item("settings"),
          {
            id: "usage",
            label: "Usage & entitlements",
            href: "/u",
            locked: {},
          },
        ]}
      />,
    );
    const usage = screen.getByRole("link", {
      name: "Usage & entitlements, locked",
    });
    const first = usage.firstElementChild as Element;
    expect(first.tagName.toLowerCase()).toBe("svg");
    expect(usage).not.toHaveAttribute("aria-disabled");
    const onClick = vi.fn((e: Event) => e.preventDefault());
    usage.addEventListener("click", onClick);
    await user.click(usage);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 TAB-07 TAB-08 [axe]: the count is in the name; 0 and null omit it; attention names the review", async () => {
    const { container } = renderWithProviders(
      <Tabs
        aria-label="Access"
        current="tokens"
        items={[
          item("members", { count: 0 }),
          item("tokens", { count: 8 }),
          item("roles", { count: null }),
          item("permissions"),
          item("governance", { count: 5, attention: true }),
        ]}
      />,
    );
    expect(screen.getByRole("link", { name: "Tokens, 8" })).toBeVisible();
    for (const name of ["Members", "Roles", "Permissions"]) {
      const a = screen.getByRole("link", { name });
      expect(a.querySelector('[data-slot="count-badge"]')).toBeNull();
    }
    expect(
      screen.getByRole("link", { name: "Governance, 5 need attention" }),
    ).toBeVisible();
    expect(warned(/Governance tab only/)).toBe(false);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 TAB-08: attention on any other tab is a dev warning", () => {
    renderWithProviders(
      <Tabs
        aria-label="Access"
        current="tokens"
        items={[item("tokens", { count: 8, attention: true })]}
      />,
    );
    expect(warned(/Governance tab only/)).toBe(true);
  });

  it("V9 TAB-11 [unit]: loading shows a skeleton beside the label; hrefs are rendered verbatim", () => {
    const { container } = renderWithProviders(
      <Tabs
        aria-label="Registry"
        current="upstreams"
        items={[
          item("upstreams", {
            count: "loading",
            href: "/t/acme/registry/upstreams?x=1",
          }),
          item("access", { href: "/t/acme/registry/access" }),
        ]}
      />,
    );
    const a = screen.getByRole("link", { name: "Upstreams" });
    expect(a).toHaveAttribute("href", "/t/acme/registry/upstreams?x=1");
    expect(screen.getByRole("link", { name: "Access" })).toHaveAttribute(
      "href",
      "/t/acme/registry/access",
    );
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
  });

  it("V10 TAB-02 [keyboard]: every link is a tab stop, in order, and Enter activates", async () => {
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <Tabs
        aria-label="Registry"
        current="upstreams"
        items={[item("upstreams"), item("credentials"), item("access")]}
        renderLink={({ href, ...rest }) => (
          <a href={href} {...rest} onClick={onClick} />
        )}
      />,
    );
    await user.tab();
    expect(screen.getByRole("link", { name: "Upstreams" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("link", { name: "Credentials" })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onClick).toHaveBeenCalledTimes(1);
    await user.tab();
    expect(screen.getByRole("link", { name: "Access" })).toHaveFocus();
  });

  it("V11 TAB-12 [keyboard]: panel arrows move and activate, Home and End, one tab stop, panel reachable", async () => {
    const { user } = renderWithProviders(
      <>
        <Panel />
        <button type="button">after</button>
      </>,
    );
    const tabs = screen.getAllByRole("tab");
    await user.tab();
    expect(tabs[0]).toHaveFocus();
    expect(tabs.map((t) => t.getAttribute("tabindex"))).toEqual([
      "0",
      "-1",
      "-1",
    ]);
    await user.keyboard("{ArrowRight}");
    expect(tabs[1]).toHaveFocus();
    expect(tabs[1]).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{End}");
    expect(tabs[2]).toHaveFocus();
    expect(tabs[2]).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{ArrowRight}");
    expect(tabs[0]).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(tabs[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(tabs[0]).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("tabpanel")).toHaveFocus();
    expect(screen.getByRole("tabpanel")).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tabpanel")).toHaveAccessibleName("npm");
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
  });

  it("V12 TAB-06 [keyboard]: More is named, opens with Enter, Space and ArrowDown, Escape restores focus, items are links", async () => {
    const ro = mockResizeObserver();
    const { container, user } = renderWithProviders(
      <Tabs aria-label="Organization" items={org} current="tenants" />,
    );
    ro.fire(container.querySelector('[data-slot="tabs"]') as HTMLElement, {
      width: 359,
    });
    const more = screen.getByRole("button", { name: "More, 2 tabs" });
    expect(more).toHaveAttribute("aria-haspopup", "menu");
    expect(more).toHaveAttribute("aria-expanded", "false");
    for (const key of ["{Enter}", " ", "{ArrowDown}"]) {
      more.focus();
      await user.keyboard(key);
      const menu = await screen.findByRole("menu");
      expect(more).toHaveAttribute("aria-expanded", "true");
      const items = within(menu).getAllByRole("menuitem");
      expect(items.map((i) => i.textContent)).toEqual([
        "Activity",
        "Usage & entitlements",
      ]);
      expect(items[0]).toHaveAttribute("href", "/registry/activity");
      expect(items[0]!.tagName).toBe("A");
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
      await waitFor(() => expect(more).toHaveFocus());
    }
    ro.restore();
  });

  it("V13 TAB-10 [unit]: a Tabs inside a TabsContent warns", () => {
    renderWithProviders(
      <Tabs variant="panel" value="a" onValueChange={() => {}}>
        <TabsList aria-label="Outer">
          <TabsTrigger value="a">A</TabsTrigger>
        </TabsList>
        <TabsContent value="a">{page()}</TabsContent>
      </Tabs>,
    );
    expect(warned(/inside a tab panel/)).toBe(true);
  });

  it("V13: a TabsContent without a trigger warns", () => {
    renderWithProviders(
      <Tabs variant="panel" value="a" onValueChange={() => {}}>
        <TabsList aria-label="Outer">
          <TabsTrigger value="a">A</TabsTrigger>
        </TabsList>
        <TabsContent value="a">a</TabsContent>
        <TabsContent value="zzz">z</TabsContent>
      </Tabs>,
    );
    expect(warned(/no matching TabsTrigger/)).toBe(true);
  });

  it("V14 TAB-01 [unit]: the bar and tabs use token classes only", () => {
    const { container } = renderWithProviders(page());
    const inner = container.querySelector(
      '[data-slot="tabs-inner"]',
    ) as HTMLElement;
    expect(inner.className).toContain("h-tabbar");
    expect(inner.className).toContain("border-border-default");
    expect(inner.className).toContain("border-b");
    const a = screen.getAllByRole("link")[0]!;
    expect(a.className).toContain("text-body-medium");
    expect(a.className).toContain("border-b-2");
    expect(a.className).toContain("focus-ring-inset");
    expect(a.className).not.toMatch(/#[0-9a-f]{3,6}|rgb\(/i);
    expect(tabsVariants({ variant: "panel" })).toContain("h-tabbar");
    expect(container.querySelector('[data-slot="tabs"]')?.className).toContain(
      "@container/x-tabs",
    );
  });

  it("V15 CC-15 CC-17 [unit]: TabsLink asChild keeps the ref, aria-current and data attributes on the child", () => {
    const ref = createRef<HTMLAnchorElement>();
    renderWithProviders(
      <nav aria-label="Manual">
        <TabsLink asChild current unavailable={{ reason: "Requires x" }}>
          <a ref={ref} href="/x" data-x="1">
            Overview
          </a>
        </TabsLink>
      </nav>,
    );
    const a = screen.getByRole("link", { name: "Overview" });
    expect(ref.current).toBe(a);
    expect(a).toHaveAttribute("aria-current", "page");
    expect(a).toHaveAttribute("data-selected");
    expect(a).toHaveAttribute("data-slot", "tabs-link");
    expect(a).toHaveAttribute("data-x", "1");
    expect(a).toHaveAttribute("data-unavailable");
  });

  it("V15 CC-15: TabsTrigger asChild renders the consumer's element", () => {
    renderWithProviders(
      <Tabs variant="panel" value="a" onValueChange={() => {}}>
        <TabsList aria-label="Panel">
          <TabsTrigger value="a" asChild>
            <button type="button" data-x="1">
              A
            </button>
          </TabsTrigger>
        </TabsList>
        <TabsContent value="a">a</TabsContent>
      </Tabs>,
    );
    const t = screen.getByRole("tab", { name: "A" });
    expect(t).toHaveAttribute("data-x", "1");
    expect(t).toHaveAttribute("data-slot", "tabs-trigger");
  });

  it("V16 CC-36 [unit]: messages override the More name and the count names", () => {
    const ro = mockResizeObserver();
    const { container } = renderWithProviders(
      <Tabs
        aria-label="Organization"
        items={org}
        current="tenants"
        messages={{
          moreLabel: (n) => `Mehr, ${n}`,
          tabName: (label, n) => `${label} (${n})`,
        }}
      />,
    );
    ro.fire(container.querySelector('[data-slot="tabs"]') as HTMLElement, {
      width: 359,
    });
    expect(screen.getByRole("button", { name: "Mehr, 2" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Tenants (4)" })).toBeVisible();
    ro.restore();
  });

  it("V16 CC-36 [unit]: the default names are plural aware", () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <AppProviders>{children}</AppProviders>
    );
    const { result } = renderHook(() => useTabsMessages(), { wrapper });
    const m = result.current;
    expect(m.moreLabel(1)).toBe("More, 1 tab");
    expect(m.moreLabel(2)).toBe("More, 2 tabs");
    expect(m.attentionName("Governance", 1)).toBe(
      "Governance, 1 needs attention",
    );
    expect(m.attentionName("Governance", 5)).toBe(
      "Governance, 5 need attention",
    );
  });

  it("V16 CC-36 [unit]: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Tabs
        aria-label="Tenant"
        current="a"
        items={[
          { id: "a", label: "Settings", href: "/a", count: 3 },
          {
            id: "governance",
            label: "Governance",
            href: "/b",
            count: 5,
            attention: true,
          },
          { id: "c", label: "Audit", href: "/c", locked: {} },
        ]}
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("link");
    expect(
      untranslatedText(container, {
        allow: [
          "Tenant",
          /^(Settings|Governance|Audit)(, \d+)?$/,
          // Drawn by the count badge, which has its own copy.
          "need review",
        ],
      }),
    ).toEqual([]);
  });

  it("V17 CC-45 [axe]: no violations by default, with More open, unavailable and locked", async () => {
    const ro = mockResizeObserver();
    const { container, user } = renderWithProviders(
      <Tabs
        aria-label="Organization"
        current="settings"
        items={[
          item("settings"),
          item("tenants", { count: 4 }),
          item("activity", {
            unavailable: { reason: "Requires activity:read" },
          }),
          {
            id: "usage",
            label: "Usage & entitlements",
            href: "/u",
            locked: {},
          },
        ]}
      />,
    );
    expect(await axe(container)).toHaveNoViolations();
    ro.fire(container.querySelector('[data-slot="tabs"]') as HTMLElement, {
      width: 359,
    });
    await user.click(screen.getByRole("button", { name: "More, 2 tabs" }));
    await screen.findByRole("menu");
    expect(await axe(document.body)).toHaveNoViolations();
    ro.restore();
  });

  it("V17 CC-45: the panel variant has no axe violations", async () => {
    const { container } = renderWithProviders(<Panel unavailable />);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-45 orientation: the panel list and the page root expose horizontal", () => {
    const { container } = renderWithProviders(
      <>
        {page()}
        <Panel />
      </>,
    );
    expect(container.querySelector('nav[data-slot="tabs"]')).toHaveAttribute(
      "data-orientation",
      "horizontal",
    );
    expect(screen.getByRole("tablist")).toHaveAttribute(
      "aria-orientation",
      "horizontal",
    );
  });

  it("CC-45: hidden items leave the DOM, the tab order and the overflow count", () => {
    renderWithProviders(
      <Tabs
        aria-label="Access"
        current="members"
        items={[item("members"), item("roles", { hidden: true })]}
      />,
    );
    expect(screen.queryByRole("link", { name: "Roles" })).toBeNull();
    expect(screen.getAllByRole("link")).toHaveLength(1);
  });
});
