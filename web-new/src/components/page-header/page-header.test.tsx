import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockResizeObserver } from "@/test/resize-observer";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Chip } from "../chip-scoped-label";
import { StickyScope } from "../sticky-regions";
import { VerdictPill } from "../verdict-pill";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderBadges,
  PageHeaderBreadcrumbs,
  PageHeaderDescription,
  PageHeaderLeading,
  PageHeaderTabs,
  PageHeaderTitle,
  type PageHeaderAction,
  type PageHeaderActionsProps,
  type PageHeaderProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let ro: ReturnType<typeof mockResizeObserver>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
  ro = mockResizeObserver();
  // jsdom has no container-name: report it from data-cname.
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
  expect(errors).not.toHaveBeenCalled(); // V15
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const typeOnly = (fn: () => unknown): void => void fn;
const noop = () => undefined;

const primary: PageHeaderAction = {
  id: "add",
  label: "Add credential",
  onSelect: noop,
};
const test: PageHeaderAction = {
  id: "test",
  label: "Test connection",
  onSelect: noop,
};
const edit: PageHeaderAction = {
  id: "edit",
  label: "Edit upstream",
  onSelect: noop,
};
const exportList = { id: "export", label: "Export list", onSelect: noop };
const del = {
  id: "delete",
  label: "Delete upstream",
  danger: true as const,
  onSelect: noop,
};

type Extra = Partial<PageHeaderProps> & {
  actions?: PageHeaderActionsProps;
};

function page({ actions, ...props }: Extra = {}) {
  return (
    <div data-cname="vp">
      <PageHeader
        {...({
          routeKey: "registry/upstreams/npmjs",
          ...props,
        } as PageHeaderProps)}
      >
        <PageHeaderBreadcrumbs
          items={[
            { id: "registry", label: "Registry", href: "/registry" },
            {
              id: "upstreams",
              label: "Upstreams",
              href: "/registry/upstreams",
            },
            { id: "npmjs", label: "npmjs" },
          ]}
        />
        <PageHeaderTitle>npmjs</PageHeaderTitle>
        <PageHeaderDescription>Pull-through cache.</PageHeaderDescription>
        <PageHeaderActions
          primary={primary}
          secondary={[test, edit]}
          overflow={[exportList, del]}
          {...actions}
        />
      </PageHeader>
    </div>
  );
}

function renderPage(extra: Extra = {}) {
  const result = renderWithProviders(page(extra));
  const vp = result.container.querySelector('[data-cname="vp"]') as Element;
  return { ...result, vp, resize: (width: number) => ro.fire(vp, { width }) };
}

describe("PageHeader", () => {
  it("V1 CC-12 CC-13 CC-14: ref on the header, className last, style merged, native props", () => {
    const ref = createRef<HTMLElement>();
    renderWithProviders(
      <PageHeader
        routeKey="a"
        ref={ref}
        className="mt-2"
        style={{ marginTop: 3 }}
        data-x="1"
      >
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    const header = document.querySelector("header") as HTMLElement;
    expect(ref.current).toBe(header);
    expect(header.className.split(" ").pop()).toBe("mt-2");
    expect(header.style.marginTop).toBe("3px");
    expect(header).toHaveAttribute("data-x", "1");
    expect(header).toHaveAttribute("data-slot", "page-header");
    expect(header).not.toHaveAttribute("role");
    expect(header).not.toHaveAttribute("data-density");
  });

  it("V2 PGH-01 [unit][axe]: exactly one h1 with tabindex -1; a second title warns in development", async () => {
    const { container } = renderPage();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getByRole("heading", { level: 1 })).toHaveAttribute(
      "tabindex",
      "-1",
    );
    expect(warned(/exactly one h1/)).toBe(false);
    expect(await axe(container)).toHaveNoViolations();
    cleanup();
    renderWithProviders(
      <>
        <PageHeader routeKey="b">
          <PageHeaderTitle>First</PageHeaderTitle>
        </PageHeader>
        <PageHeader routeKey="c">
          <PageHeaderTitle>Second</PageHeaderTitle>
        </PageHeader>
      </>,
    );
    expect(warned(/exactly one h1/)).toBe(true);
  });

  it("V3 PGH-01 [unit]: a routeKey change moves focus to the h1, the first render does not", () => {
    const { rerender } = renderWithProviders(
      <PageHeader routeKey="access/tokens">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    const h1 = screen.getByRole("heading", { level: 1 });
    expect(h1).not.toHaveFocus();
    rerender(
      <PageHeader routeKey="access/tokens">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    expect(h1).not.toHaveFocus();
    rerender(
      <PageHeader routeKey="access/members">
        <PageHeaderTitle>Members</PageHeaderTitle>
      </PageHeader>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
  });

  it("V4 PGH-02 [unit]: 3 secondary actions fail to compile; at wide the header shows 4 visible controls at most", () => {
    typeOnly(() => (
      // @ts-expect-error a third secondary action is not allowed (PGH-02)
      <PageHeaderActions primary={primary} secondary={[test, edit, test]} />
    ));
    const { resize } = renderPage();
    resize(960);
    const actions = document.querySelector(
      '[data-slot="page-header-actions"]',
    ) as HTMLElement;
    expect(within(actions).getAllByRole("button")).toHaveLength(4);
    expect(
      within(actions).getByRole("button", { name: "Test connection" }),
    ).toBeInTheDocument();
    expect(
      within(actions).getByRole("button", { name: "More actions" }),
    ).toHaveAttribute("aria-haspopup", "menu");
  });

  it("V5 PGH-08 CC-27 [axe][keyboard]: an unavailable primary is visible, focusable, aria-disabled, not called, and explains why", async () => {
    const onSelect = vi.fn();
    const { user, container, resize } = renderPage({
      actions: {
        primary: {
          ...primary,
          onSelect,
          unavailable: { reason: "Requires upstreams:write" },
        },
      },
    });
    resize(960);
    const button = screen.getByRole("button", { name: "Add credential" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-unavailable");
    for (let i = 0; i < 8 && document.activeElement !== button; i += 1) {
      await user.tab();
    }
    expect(button).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    await user.click(button);
    await user.keyboard("{Enter}");
    expect(onSelect).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-43 [unit]: loading renders skeletons, disables actions, marks aria-busy, keeps the h1 text for screen readers", async () => {
    const { container, resize } = renderPage({ status: "loading" });
    resize(960);
    const header = document.querySelector("header") as HTMLElement;
    expect(header).toHaveAttribute("aria-busy", "true");
    expect(header).toHaveAttribute("data-loading");
    expect(header.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(
      header.querySelector('[data-slot="page-header-description"]'),
    ).toHaveAttribute("aria-hidden", "true");
    expect(screen.queryByText("Pull-through cache.")).toBeNull();
    for (const name of ["Add credential", "Test connection", "More actions"]) {
      expect(screen.getByRole("button", { name })).toBeDisabled();
    }
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
      "npmjs",
    );
    expect(
      screen.getByRole("navigation", { name: "Breadcrumb" }),
    ).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V7 CC-42 G-62 [unit]: a promise onSelect shows the spinner after 300 ms and holds it for 500 ms", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let done: () => void = noop;
    const onSelect = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          done = resolve;
        }),
    );
    const { user } = renderPage({
      actions: { primary: { ...primary, onSelect } },
    });
    const button = screen.getByRole("button", { name: "Add credential" });
    await user.click(button);
    expect(onSelect).toHaveBeenCalledTimes(1);
    const spinner = button.querySelector(
      '[data-slot="spinner"]',
    ) as HTMLElement;
    expect(spinner.className).toMatch(/invisible/);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(320);
    });
    expect(spinner.className).not.toMatch(/invisible/);
    expect(button).toHaveAccessibleName("Add credential");
    await act(async () => {
      done();
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(spinner.className).not.toMatch(/invisible/);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(700);
    });
    expect(spinner.className).toMatch(/invisible/);
    expect(button).not.toHaveAttribute("aria-busy");
  });

  it("V8 CC-43 [unit]: error hides the actions, replaces the description with an alert and Retry calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user, container } = renderPage({
      status: "error",
      error: { message: "Could not load this upstream.", onRetry },
    });
    expect(screen.queryByRole("button", { name: "Add credential" })).toBeNull();
    expect(screen.queryByText("Pull-through cache.")).toBeNull();
    const alert = within(
      document.querySelector("header") as HTMLElement,
    ).getByRole("alert");
    expect(alert).toHaveTextContent("Could not load this upstream.");
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("heading", { level: 1 })).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 PGH-08 [keyboard]: Tab visits crumbs, secondary, primary, overflow; Escape closes the menu and restores focus", async () => {
    const { user, resize } = renderPage();
    resize(960);
    const order: string[] = [];
    for (let i = 0; i < 7; i += 1) {
      await user.tab();
      const el = document.activeElement as HTMLElement;
      order.push(el.getAttribute("aria-label") ?? el.textContent ?? "");
    }
    expect(order.slice(0, 6)).toEqual([
      "Registry",
      "Upstreams",
      "Test connection",
      "Edit upstream",
      "Add credential",
      "More actions",
    ]);
    expect(screen.getByRole("heading", { level: 1 })).not.toHaveFocus();
    const more = screen.getByRole("button", { name: "More actions" });
    act(() => {
      more.focus();
    });
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("menu")).toBeInTheDocument();
    expect(more).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("menu")).toBeNull();
    });
    expect(more).toHaveFocus();
  });

  it("V10 PGH-06 [unit]: one verdict slot; four chips render three plus a +1 chip named by overflowChipLabel", () => {
    renderWithProviders(
      <PageHeader routeKey="a" variant="object">
        <PageHeaderTitle mono>lodash-es</PageHeaderTitle>
        <PageHeaderBadges
          verdict={<VerdictPill verdict="allowed" />}
          chips={["a", "b", "c", "d"].map((k) => (
            <Chip key={k}>{k}</Chip>
          ))}
        />
      </PageHeader>,
    );
    const badges = document.querySelector(
      '[data-slot="page-header-badges"]',
    ) as HTMLElement;
    expect(within(badges).getAllByText("Allowed")).toHaveLength(1);
    expect(within(badges).queryByText("d")).toBeNull();
    expect(within(badges).getByText("+1")).toBeInTheDocument();
    expect(within(badges).getByText("1 more")).toBeInTheDocument();
  });

  it("V11 PGH-07 [unit]: the primary needs a string label and a verb-plus-object name is shown as text", () => {
    typeOnly(() => (
      <PageHeaderActions
        // @ts-expect-error an icon-only primary has no label (PGH-07)
        primary={{ id: "docs", leading: <span />, onSelect: noop }}
      />
    ));
    typeOnly(() => (
      <PageHeaderActions
        // @ts-expect-error the label is a string, not a node (PGH-07)
        primary={{ id: "docs", label: <span />, onSelect: noop }}
      />
    ));
    renderPage();
    expect(
      screen.getByRole("button", { name: "Add credential" }),
    ).toHaveTextContent("Add credential");
  });

  it("V12 PGH-03 PGH-08 [unit]: a secondary appears once in the accessibility tree at each tier, as a button wide and a menu item narrow", async () => {
    const { user, resize } = renderPage();
    resize(960);
    expect(
      screen.getAllByRole("button", { name: "Test connection" }),
    ).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(
      screen.queryByRole("menuitem", { name: "Test connection" }),
    ).toBeNull();
    expect(
      screen.getByRole("menuitem", { name: "Export list" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("menu")).toBeNull();
    });
    resize(719);
    await waitFor(() => {
      expect(
        screen.queryByRole("button", { name: "Test connection" }),
      ).toBeNull();
    });
    expect(
      screen.getByRole("button", { name: "Add credential" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const menu = await screen.findByRole("menu");
    expect(
      within(menu).getAllByRole("menuitem", { name: "Test connection" }),
    ).toHaveLength(1);
    expect(
      within(menu).getAllByRole("menuitem", { name: "Edit upstream" }),
    ).toHaveLength(1);
    expect(
      within(menu).getByRole("menuitem", { name: "Delete upstream" }),
    ).toBeInTheDocument();
    expect(within(menu).getByRole("separator")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("menu")).toBeNull();
    });
  });

  it("V13 CC-20: data-variant mirrors the variant, list by default", () => {
    const { rerender } = renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    expect(document.querySelector("header")).toHaveAttribute(
      "data-variant",
      "list",
    );
    rerender(
      <PageHeader routeKey="a" variant="object">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    expect(document.querySelector("header")).toHaveAttribute(
      "data-variant",
      "object",
    );
  });

  it("V14 CC-36: messages override the More actions name, the chip name and the retry label", () => {
    renderPage({ messages: { moreActionsLabel: "Weitere Aktionen" } });
    expect(
      screen.getByRole("button", { name: "Weitere Aktionen" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "More actions" })).toBeNull();
    cleanup();
    renderPage({
      status: "error",
      error: { message: "x", onRetry: noop },
      messages: { retryLabel: "Erneut versuchen" },
    });
    expect(
      screen.getByRole("button", { name: "Erneut versuchen" }),
    ).toBeInTheDocument();
  });

  it("V16 PGH-01 [axe]: no violations in default, loading, unavailable and error", async () => {
    for (const extra of [
      {},
      { status: "loading" as const },
      {
        actions: {
          primary: {
            ...primary,
            unavailable: { reason: "Requires upstreams:write" },
          },
        },
      },
      { status: "error" as const, error: { message: "Could not load." } },
    ] satisfies Extra[]) {
      const { container, unmount } = renderPage(extra);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("V17 PGH-05 [unit]: the title is one nowrap line with an end ellipsis; mono titles are mono", () => {
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle mono>lodash-es 4.17.22</PageHeaderTitle>
      </PageHeader>,
    );
    const h1 = screen.getByRole("heading", { level: 1 });
    expect(h1.className).toMatch(/whitespace-nowrap/);
    expect(h1.className).toMatch(/text-ellipsis/);
    expect(h1.className).toMatch(/text-page-mono/);
    expect(h1).toHaveAttribute("data-mono");
  });

  it("V18 PGH-05 [unit]: the title tooltip opens only while the title is truncated and carries the full title", async () => {
    const title = "A very long organization wide usage and entitlements title";
    const { user } = renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle>{title}</PageHeaderTitle>
      </PageHeader>,
    );
    const h1 = screen.getByRole("heading", { level: 1 });
    await user.hover(h1);
    expect(screen.queryByRole("tooltip")).toBeNull();
    await user.unhover(h1);
    Object.defineProperty(h1, "scrollWidth", {
      configurable: true,
      value: 400,
    });
    Object.defineProperty(h1, "clientWidth", {
      configurable: true,
      value: 200,
    });
    await user.hover(h1);
    expect(await screen.findByRole("tooltip")).toHaveTextContent(title);
  });

  it("V19 CC-15: the title and the description accept asChild", () => {
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle asChild>
          <h1 data-custom="t">Tokens</h1>
        </PageHeaderTitle>
        <PageHeaderDescription asChild>
          <p data-custom="d">Credentials.</p>
        </PageHeaderDescription>
      </PageHeader>,
    );
    const h1 = screen.getByRole("heading", { level: 1 });
    expect(h1).toHaveAttribute("data-custom", "t");
    expect(h1).toHaveAttribute("data-slot", "page-header-title");
    expect(screen.getByText("Credentials.")).toHaveAttribute(
      "data-custom",
      "d",
    );
  });

  it("V20 PGH-03 [unit]: children are laid out by slot regardless of their order", () => {
    renderWithProviders(
      <PageHeader routeKey="a" variant="object">
        <PageHeaderTabs>Tabs</PageHeaderTabs>
        <PageHeaderActions primary={primary} />
        <PageHeaderDescription>Description</PageHeaderDescription>
        <PageHeaderTitle>Title</PageHeaderTitle>
        <PageHeaderLeading>tile</PageHeaderLeading>
        <PageHeaderBreadcrumbs
          items={[
            { id: "a", label: "Access", href: "/access" },
            { id: "b", label: "Tokens" },
          ]}
        />
      </PageHeader>,
    );
    const slots = [
      ...document.querySelectorAll(
        'header [data-slot^="page-header-"], header nav',
      ),
    ].map((el) => el.getAttribute("data-slot"));
    expect(slots).toEqual([
      "page-header-breadcrumbs",
      "page-header-leading",
      "page-header-title",
      "page-header-description",
      "page-header-actions",
      "page-header-tabs",
    ]);
  });

  it("V21 PGH-08 [unit]: an href action is a link, an overflow danger item is separated and last", async () => {
    const { user, resize } = renderPage({
      actions: {
        primary: { id: "docs", label: "Open docs", href: "/docs" },
        secondary: [],
        overflow: [
          { id: "x", label: "Copy install command", href: "/copy" },
          del,
        ],
      },
    });
    resize(960);
    expect(screen.getByRole("link", { name: "Open docs" })).toHaveAttribute(
      "href",
      "/docs",
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const items = await screen.findAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual([
      "Copy install command",
      "Delete upstream",
    ]);
    expect(screen.getByRole("separator")).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Copy install command" }),
    ).toHaveAttribute("href", "/copy");
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("menu")).toBeNull();
    });
  });

  it("V22 PGH-08 [unit]: choosing an overflow item calls its onSelect", async () => {
    const onSelect = vi.fn();
    const { user, resize } = renderPage({
      actions: { overflow: [{ ...exportList, onSelect }] },
    });
    resize(960);
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Export list" }),
    );
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it("V23 PGH-04 [unit]: breadcrumbs are the real component with at most 4 crumbs (an ellipsis menu beyond)", () => {
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderBreadcrumbs
          items={[
            { id: "1", label: "One", href: "/1" },
            { id: "2", label: "Two", href: "/2" },
            { id: "3", label: "Three", href: "/3" },
            { id: "4", label: "Four", href: "/4" },
            { id: "5", label: "Five" },
          ]}
        />
        <PageHeaderTitle>Five</PageHeaderTitle>
      </PageHeader>,
    );
    const nav = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(nav).toHaveAttribute("data-slot", "page-header-breadcrumbs");
    expect(
      within(nav).getByRole("button", { name: /Show \d more level/ }),
    ).toBeInTheDocument();
    expect(nav.querySelectorAll('[data-slot="breadcrumbs-item"]')).toHaveLength(
      4,
    );
  });

  it("V24 PGH-04 [unit]: under cq-sm the description clamps with a Show more toggle that expands and collapses it", async () => {
    const { user, resize } = renderPage();
    const description = screen.getByText("Pull-through cache.");
    resize(479);
    Object.defineProperty(description, "scrollHeight", {
      configurable: true,
      value: 60,
    });
    Object.defineProperty(description, "clientHeight", {
      configurable: true,
      value: 40,
    });
    await user.click(document.body);
    resize(478);
    const toggle = await screen.findByRole("button", { name: "Show more" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(description.className).toMatch(/line-clamp-2/);
    await user.click(toggle);
    expect(description.className).not.toMatch(/line-clamp-2/);
    expect(screen.getByRole("button", { name: "Show less" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await user.click(screen.getByRole("button", { name: "Show less" }));
    expect(description.className).toMatch(/line-clamp-2/);
  });

  it("V25 PGH-10 [unit]: the condensed header shows only after the full header scrolls out, with the title and the primary only, and never without a StickyScope", async () => {
    const callbacks: IntersectionObserverCallback[] = [];
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(cb: IntersectionObserverCallback) {
          callbacks.push(cb);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
        takeRecords() {
          return [];
        }
      },
    );
    const scrolled = (away: boolean) =>
      act(() => {
        for (const cb of callbacks) {
          cb(
            [
              {
                isIntersecting: !away,
                boundingClientRect: { bottom: away ? -10 : 40 },
              } as IntersectionObserverEntry,
            ],
            {} as IntersectionObserver,
          );
        }
      });
    const tree = (
      <StickyScope>
        {page({ actions: { primary: { ...primary, id: "p2" } } })}
      </StickyScope>
    );
    const { unmount } = renderWithProviders(tree);
    expect(
      document.querySelector('[data-slot="page-header-condensed"]'),
    ).toBeNull();
    scrolled(true);
    const bar = await waitFor(() => {
      const el = document.querySelector<HTMLElement>(
        '[data-slot="page-header-condensed"]',
      );
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(bar).toHaveAttribute("aria-label", "Page title and primary action");
    expect(within(bar).getByText("npmjs")).toBeInTheDocument();
    expect(within(bar).getAllByRole("button")).toHaveLength(1);
    expect(
      within(bar).getByRole("button", { name: "Add credential" }),
    ).toBeInTheDocument();
    scrolled(false);
    await waitFor(() => {
      expect(
        document.querySelector('[data-slot="page-header-condensed"]'),
      ).toBeNull();
    });
    unmount();
    cleanup();
    renderWithProviders(page());
    scrolled(true);
    await waitFor(() => {
      expect(
        document.querySelector<HTMLElement>(
          '[data-slot="page-header-condensed"]',
        )?.style.display,
      ).toBe("none");
    });
  });

  it("V26 PGH-10 [unit]: condensed={false} opts out of the condensed header", () => {
    renderWithProviders(
      <StickyScope>{page({ condensed: false })}</StickyScope>,
    );
    expect(
      document.querySelector('[data-slot="page-header-condensed"]'),
    ).toBeNull();
  });

  it("V27 PGH-02 [unit]: the actions container is named page-header-actions and forwards its ref, className and native props", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
        <PageHeaderActions
          ref={ref}
          primary={primary}
          className="mt-2"
          data-y="2"
        />
      </PageHeader>,
    );
    const actions = document.querySelector('[data-slot="page-header-actions"]');
    expect(ref.current).toBe(actions);
    expect((actions as HTMLElement).className.split(" ").pop()).toBe("mt-2");
    expect(actions).toHaveAttribute("data-y", "2");
  });

  it("V29 PGH-05 [unit]: a dev warning fires when the document title lacks the page title, and stays quiet when it has it", () => {
    document.title = "Tokens";
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    expect(warned(/document title/)).toBe(false);
    cleanup();
    document.title = "Kurra";
    renderWithProviders(
      <PageHeader routeKey="a">
        <PageHeaderTitle>Tokens</PageHeaderTitle>
      </PageHeader>,
    );
    expect(warned(/document title/)).toBe(true);
    document.title = "";
  });

  it("V29 CC-36 [unit]: every word and accessible name comes from the catalog", async () => {
    const fixtures = [
      "Registry",
      "Upstreams",
      "Pull-through cache.",
      "Add credential",
      "Test connection",
      "Edit upstream",
      "Export list",
      "Delete upstream",
      "Could not load this upstream.",
      // Owned by the breadcrumbs and inline alert components.
      "Breadcrumb",
      "Error:",
    ];
    const { container } = renderWithProviders(
      page({
        status: "error",
        error: { message: "Could not load this upstream.", onRetry: noop },
      }),
      { locale: "en-XA" },
    );
    await screen.findByRole("heading", { level: 1 });
    expect(untranslatedText(container, { allow: fixtures })).toEqual([]);
    cleanup();
    const ready = renderWithProviders(page(), { locale: "en-XA" });
    await screen.findByRole("heading", { level: 1 });
    expect(untranslatedText(ready.container, { allow: fixtures })).toEqual([]);
  });

  it("V28 CC-45 [unit]: rendering outside PageHeader throws a clear error", () => {
    expect(() =>
      renderWithProviders(<PageHeaderTitle>x</PageHeaderTitle>),
    ).toThrow(/inside PageHeader/);
    errors.mockClear();
  });
});
