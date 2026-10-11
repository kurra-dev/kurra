import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import {
  Breadcrumbs,
  useBreadcrumbsMessages,
  collapseBreadcrumbs,
  type BreadcrumbItemData,
  type BreadcrumbsProps,
} from "./index";
import { splitMiddle } from "./breadcrumbs.model";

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
  expect(errors).not.toHaveBeenCalled(); // V11
  errors.mockRestore();
  warns.mockRestore();
  ro.restore();
  vi.restoreAllMocks();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const typeOnly = (fn: () => unknown): void => void fn;

const three: BreadcrumbItemData[] = [
  { id: "registry", label: "Registry", href: "/registry" },
  { id: "upstreams", label: "Upstreams", href: "/registry/upstreams" },
  { id: "npmjs", label: "npmjs", format: "identifier" },
];
const five: BreadcrumbItemData[] = [
  { id: "registry", label: "Registry", href: "/registry" },
  { id: "upstreams", label: "Upstreams", href: "/registry/upstreams" },
  { id: "packages", label: "Packages", href: "/registry/packages" },
  {
    id: "npmjs",
    label: "npmjs",
    href: "/registry/npmjs",
    format: "identifier",
  },
  { id: "credentials", label: "Credentials" },
];

function inVp(ui: BreadcrumbsProps) {
  const result = renderWithProviders(
    <div data-cname="vp">
      <Breadcrumbs {...ui} />
    </div>,
  );
  const vp = result.container.querySelector('[data-cname="vp"]') as Element;
  return { ...result, vp, resize: (width: number) => ro.fire(vp, { width }) };
}

describe("Breadcrumbs", () => {
  it("V1 CC-12 CC-13 CC-14: ref on the nav, className last, style merged", () => {
    const ref = createRef<HTMLElement>();
    renderWithProviders(
      <Breadcrumbs
        ref={ref}
        items={three}
        className="mt-2"
        style={{ marginTop: 3 }}
        data-x="1"
      />,
    );
    const nav = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(ref.current).toBe(nav);
    expect(nav.tagName).toBe("NAV");
    expect(nav.className.split(" ").pop()).toBe("mt-2");
    expect(nav.style.marginTop).toBe("3px");
    expect(nav).toHaveAttribute("data-x", "1");
    expect(nav).toHaveAttribute("data-slot", "breadcrumbs");
  });

  it("V2 BRC-01: nav named Breadcrumb with an ol, links for ancestors, last item is not a link with aria-current", async () => {
    const { container } = renderWithProviders(<Breadcrumbs items={three} />);
    const nav = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(nav.querySelector("ol")).not.toBeNull();
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(screen.getByRole("link", { name: "Registry" })).toHaveAttribute(
      "href",
      "/registry",
    );
    expect(screen.getByRole("link", { name: "Upstreams" })).toBeInTheDocument();
    const current = nav.querySelector('[aria-current="page"]');
    expect(current).toHaveTextContent("npmjs");
    expect(current?.closest("a")).toBeNull();
    expect(nav.querySelectorAll('[aria-current="page"]')).toHaveLength(1);
    expect(current).toHaveAttribute("data-selected");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 BRC-02: separators are drawn by CSS and never exposed as text", () => {
    renderWithProviders(<Breadcrumbs items={three} />);
    expect(screen.queryByText("/")).toBeNull();
    const nav = screen.getByRole("navigation");
    expect(nav.textContent).not.toContain("/");
    const list = nav.querySelector("ol") as HTMLElement;
    const second = list.children[1] as HTMLElement;
    expect(second.className).toMatch(/before:content-/);
    expect((list.children[0] as HTMLElement).className).toMatch(/not-first/);
  });

  it("V4 BRC-03: fewer than two items render nothing and warn; two render; no scope props exist", () => {
    const { rerender } = renderWithProviders(
      <Breadcrumbs items={[three[0] as BreadcrumbItemData]} />,
    );
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(warned(/at least 2/)).toBe(true);
    rerender(<Breadcrumbs items={[]} />);
    expect(screen.queryByRole("navigation")).toBeNull();
    rerender(<Breadcrumbs items={three.slice(1)} />);
    expect(screen.getByRole("navigation")).toBeInTheDocument();
    typeOnly(() => {
      // @ts-expect-error no scope props (BRC-03)
      <Breadcrumbs items={three} showTenant />;
      // @ts-expect-error no separator prop (BRC-02)
      <Breadcrumbs items={three} separator=">" />;
      // @ts-expect-error no variant prop
      <Breadcrumbs items={three} variant="strong" />;
    });
  });

  it("V5 BRC-05: collapseBreadcrumbs keeps the first and the last two; maxItems clamps to 3", () => {
    const ids = (xs: readonly { id: string }[]) => xs.map((x) => x.id);
    const four = five.slice(1);
    const same = collapseBreadcrumbs(four, 4);
    expect(same.head).toHaveLength(4);
    expect(same.hidden).toHaveLength(0);
    const c5 = collapseBreadcrumbs(five, 4);
    expect(ids(c5.head)).toEqual(["registry"]);
    expect(ids(c5.hidden)).toEqual(["upstreams", "packages"]);
    expect(ids(c5.tail)).toEqual(["npmjs", "credentials"]);
    const clamped = collapseBreadcrumbs(four, 1);
    expect(ids(clamped.head)).toEqual(["upstreams"]);
    expect(ids(clamped.hidden)).toEqual(["packages"]);
    expect(collapseBreadcrumbs(three, 1).hidden).toHaveLength(0);
    expect(collapseBreadcrumbs(five.concat(five), 4).hidden).toHaveLength(7);
  });

  it("V5 BRC-05: the collapsed trail shows first, an ellipsis button, and the last two; the menu lists hidden ancestors as links", async () => {
    const { user } = renderWithProviders(<Breadcrumbs items={five} />);
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(4);
    const button = screen.getByRole("button", { name: "Show 2 more levels" });
    expect(button).toHaveAttribute("aria-haspopup", "menu");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveAttribute("data-slot", "breadcrumbs-collapse");
    expect(screen.queryByRole("menu")).toBeNull();
    button.focus();
    await user.keyboard("{Enter}");
    const menu = await screen.findByRole("menu");
    const links = within(menu).getAllByRole("menuitem");
    expect(links.map((l) => l.textContent)).toEqual(["Upstreams", "Packages"]);
    expect(links[0]).toHaveAttribute("href", "/registry/upstreams");
    expect(button).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    await waitFor(() => expect(button).toHaveFocus());
    await user.keyboard(" ");
    expect(await screen.findByRole("menu")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(button).toHaveFocus());
    await user.keyboard("{ArrowDown}");
    const again = await screen.findByRole("menu");
    await waitFor(() =>
      expect(within(again).getAllByRole("menuitem")[0]).toHaveFocus(),
    );
    await user.keyboard("{ArrowDown}");
    expect(within(again).getAllByRole("menuitem")[1]).toHaveFocus();
  });

  it("V5 BRC-05: maxItems changes when the middle collapses; one hidden level is singular", () => {
    renderWithProviders(<Breadcrumbs items={five.slice(0, 4)} maxItems={3} />);
    expect(
      screen.getByRole("button", { name: "Show 1 more level" }),
    ).toBeInTheDocument();
  });

  it("V6 BRC-08: Tab visits each link once in order; in the narrow tier only the parent link is tabbable and the others stay in the tree", async () => {
    const wide = inVp({ items: three });
    wide.resize(600);
    await wide.user.tab();
    expect(screen.getByRole("link", { name: "Registry" })).toHaveFocus();
    await wide.user.tab();
    expect(screen.getByRole("link", { name: "Upstreams" })).toHaveFocus();
    await wide.user.tab();
    expect(document.body).toHaveFocus();
    wide.unmount();

    const narrow = inVp({ items: three });
    narrow.resize(400);
    const trail = narrow.container.querySelector("ol") as HTMLElement;
    const inTrail = within(trail).getAllByRole("link");
    expect(inTrail).toHaveLength(2);
    inTrail.forEach((a) => expect(a).toHaveAttribute("tabindex", "-1"));
    await narrow.user.tab();
    const parent = narrow.container.querySelector(
      '[data-slot="breadcrumbs-parent"]',
    );
    expect(parent).toHaveFocus();
    await narrow.user.tab();
    expect(document.body).toHaveFocus();
  });

  it("V7 BRC-06: identifier adds mono, version adds mono and middle-truncation markup, a name exposes its full text", async () => {
    const { container, user } = renderWithProviders(
      <Breadcrumbs
        items={[
          { id: "a", label: "Compliance", href: "/c" },
          { id: "b", label: "npmjs", href: "/n", format: "identifier" },
          { id: "c", label: "lodash-es 4.17.22", format: "version" },
        ]}
      />,
    );
    expect(screen.getByRole("link", { name: "npmjs" }).className).toMatch(
      /\bfont-mono\b/,
    );
    expect(
      screen.getByRole("link", { name: "Compliance" }).className,
    ).not.toMatch(/\bfont-mono\b/);
    const mid = container.querySelector('[data-slot="breadcrumbs-middle"]');
    expect(mid?.className).toMatch(/\bfont-mono\b/);
    expect(mid?.children).toHaveLength(2);
    expect(mid?.children[0]?.textContent).toBe("lodash-es ");
    expect(mid?.children[1]?.textContent).toBe("4.17.22");
    expect(mid?.textContent).toBe("lodash-es 4.17.22");
    expect(splitMiddle("sha256:9f2c41d0a7b3e41a")).toEqual({
      head: "sha256:9f2c41d0a7",
      tail: "b3e41a",
    });
    expect(splitMiddle("short")).toEqual({ head: "short", tail: "" });
    // The truncated-name tooltip opens only while cut (jsdom has no layout, so cut it by hand).
    const link = screen.getByRole("link", { name: "npmjs" });
    Object.defineProperty(link, "scrollWidth", {
      value: 90,
      configurable: true,
    });
    Object.defineProperty(link, "clientWidth", {
      value: 40,
      configurable: true,
    });
    await user.hover(link);
    expect(await screen.findByRole("tooltip")).toHaveTextContent("npmjs");
  });

  it("V8 BRC-07: narrow tier shows a parent link to the second-to-last item and keeps the trail in the tree", () => {
    const { container, resize } = inVp({ items: five });
    resize(479);
    const parent = container.querySelector(
      '[data-slot="breadcrumbs-parent"]',
    ) as HTMLAnchorElement;
    expect(parent).toHaveAttribute("href", "/registry/npmjs");
    expect(parent).toHaveTextContent("npmjs");
    expect(parent).not.toHaveAttribute("aria-hidden");
    expect(screen.getAllByRole("listitem")).toHaveLength(4);
    expect(container.querySelector("ol")?.className).toMatch(
      /@max-cq-sm\/vp:sr-only/,
    );
    resize(480);
    expect(parent).toHaveAttribute("aria-hidden", "true");
    expect(parent).toHaveAttribute("tabindex", "-1");
  });

  it("V9 BRC-01: a loading last item shows a skeleton and aria-busy; ancestors render at once", () => {
    const { container } = renderWithProviders(
      <Breadcrumbs
        items={[
          { id: "a", label: "Access", href: "/access" },
          { id: "t", label: "Tokens", href: "/access/tokens" },
          { id: "x", label: "", status: "loading" },
        ]}
      />,
    );
    const nav = screen.getByRole("navigation");
    expect(nav).toHaveAttribute("aria-busy", "true");
    expect(nav).toHaveAttribute("data-loading");
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(screen.getByRole("link", { name: "Tokens" })).toBeInTheDocument();
    expect(
      container.querySelector('[aria-current="page"] [data-slot="skeleton"]'),
    ).not.toBeNull();
  });

  it("V10 CC-36: navLabel and showMoreLabel overrides", () => {
    renderWithProviders(
      <Breadcrumbs
        items={five}
        messages={{
          navLabel: "Fil d'Ariane",
          showMoreLabel: (n) => `Afficher ${String(n)} niveaux`,
        }}
      />,
    );
    expect(
      screen.getByRole("navigation", { name: "Fil d'Ariane" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Afficher 2 niveaux" }),
    ).toBeInTheDocument();
  });

  it("V9 CC-36 [unit]: the default parent link name carries the page name", () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <AppProviders>{children}</AppProviders>
    );
    const { result } = renderHook(() => useBreadcrumbsMessages(), { wrapper });
    expect(result.current.parentLinkName("Upstreams")).toBe(
      "Back to Upstreams",
    );
  });

  it("V9 CC-36 [unit]: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Breadcrumbs
        items={[
          { id: "a", label: "Registries", href: "/r" },
          { id: "b", label: "npm", href: "/r/npm" },
          { id: "c", label: "Packages", href: "/r/npm/p" },
          { id: "d", label: "lodash", href: "/r/npm/p/lodash" },
          { id: "e", label: "4.17.21" },
        ]}
        maxItems={3}
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("link");
    expect(
      untranslatedText(container, {
        allow: ["Registries", "npm", "Packages", "lodash", "4.17.21"],
      }),
    ).toEqual([]);
  });

  it("V10 aria-label prop overrides the landmark name", () => {
    renderWithProviders(<Breadcrumbs items={three} aria-label="Trail" />);
    expect(
      screen.getByRole("navigation", { name: "Trail" }),
    ).toBeInTheDocument();
  });

  it("V11 CC-45: dev warnings for a missing ancestor href and for use inside a dialog", () => {
    renderWithProviders(
      <Breadcrumbs
        items={[
          { id: "a", label: "Access" },
          { id: "b", label: "Tokens" },
        ]}
      />,
    );
    expect(warned(/needs an href/)).toBe(true);
    cleanup();
    resetWarnOnce();
    renderWithProviders(
      <div role="dialog" aria-label="Edit">
        <Breadcrumbs items={three} />
      </div>,
    );
    expect(warned(/dialog or drawer/)).toBe(true);
  });

  it("CC-15 renderLink receives href and className for ancestors, the parent link and menu items", async () => {
    const seen: string[] = [];
    const { container, user } = renderWithProviders(
      <Breadcrumbs
        items={five}
        renderLink={({ href, children, ...props }) => {
          seen.push(href);
          return (
            <a href={href} data-router="" {...props}>
              {children}
            </a>
          );
        }}
      />,
    );
    expect(container.querySelectorAll("a[data-router]").length).toBeGreaterThan(
      2,
    );
    expect(seen).toContain("/registry");
    await user.click(
      screen.getByRole("button", { name: "Show 2 more levels" }),
    );
    const menu = await screen.findByRole("menu");
    expect(within(menu).getAllByRole("menuitem")[0]).toHaveAttribute(
      "data-router",
    );
  });

  it("CC-45 controlled resize: narrow to wide flips the parent link out of the tab order", () => {
    const { container, resize } = inVp({ items: three });
    resize(300);
    const parent = container.querySelector('[data-slot="breadcrumbs-parent"]');
    expect(parent).not.toHaveAttribute("tabindex");
    act(() => resize(900));
    expect(parent).toHaveAttribute("tabindex", "-1");
  });

  it("CC-45 axe: collapsed trail with its menu open", async () => {
    const { container, user } = renderWithProviders(
      <Breadcrumbs items={five} />,
    );
    expect(await axe(container)).toHaveNoViolations();
    await user.click(
      screen.getByRole("button", { name: "Show 2 more levels" }),
    );
    await screen.findByRole("menu");
    expect(await axe(document.body)).toHaveNoViolations();
  });
});
