import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Link, linkVariants, type LinkProps } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V14
  errors.mockRestore();
  warns.mockRestore();
});

const typeOnly = (fn: () => unknown): void => void fn;
const link = (c: HTMLElement) =>
  c.querySelector('[data-slot="link"]') as HTMLAnchorElement;
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));

describe("Link", () => {
  it("V1 CC-12 CC-13 CC-14: ref on the a, className last, style merged", () => {
    const ref = createRef<HTMLAnchorElement>();
    const { container } = renderWithProviders(
      <Link
        ref={ref}
        href="/x"
        className="ms-2 underline-offset-4"
        style={{ marginInlineStart: 3 }}
      >
        Credentials
      </Link>,
    );
    expect(ref.current).toBe(link(container));
    expect(ref.current?.tagName).toBe("A");
    expect(ref.current?.className.split(" ").pop()).toBe("underline-offset-4");
    expect(ref.current?.className).not.toMatch(/\bunderline-offset-2\b/);
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(screen.getByRole("link", { name: "Credentials" })).toBe(ref.current);
  });

  it("V2 CC-20 LNK-01: data-variant mirrors the prop; underline at rest only for inline and standalone", () => {
    const cls = (variant: NonNullable<LinkProps["variant"]>) => {
      const { container, unmount } = renderWithProviders(
        <Link href="/x" variant={variant}>
          Registry
        </Link>,
      );
      const a = link(container);
      expect(a).toHaveAttribute("data-variant", variant);
      const list = a.className.split(" ");
      unmount();
      return list;
    };
    for (const v of ["inline", "standalone"] as const) {
      expect(cls(v)).toContain("underline");
      expect(cls(v)).toContain("link-underline");
    }
    for (const v of ["identity", "muted"] as const) {
      const list = cls(v);
      expect(list).toContain("no-underline");
      expect(list).not.toContain("underline");
      expect(list).toContain("hover:underline");
      expect(list).toContain("focus-visible:underline");
      expect(list).toContain("forced-colors:underline");
    }
    expect(cls("identity")).toContain("text-body-strong");
    expect(cls("identity")).toContain("text-fg-default");
    expect(cls("muted")).toContain("text-fg-muted");
    expect(linkVariants({ variant: "standalone" })).toContain("min-target");
  });

  it("V3 LNK-03 [axe]: external sets target, rel, an aria-hidden glyph and hidden text; target alone does the same", async () => {
    const { container, unmount } = renderWithProviders(
      <Link href="/x" external>
        GHSA advisory
      </Link>,
    );
    const a = link(container);
    expect(a).toHaveAttribute("target", "_blank");
    expect(a).toHaveAttribute("rel", "noopener noreferrer");
    const glyph = a.querySelector('[data-slot="link-external-icon"]');
    expect(glyph?.querySelector("svg")?.getAttribute("aria-hidden")).toBe(
      "true",
    );
    expect(glyph?.querySelector("svg")?.getAttribute("width")).toBe("12");
    expect(
      a.querySelector('[data-slot="link-external-text"]'),
    ).toHaveTextContent("opens in a new tab");
    expect(
      screen.getByRole("link", { name: "GHSA advisory opens in a new tab" }),
    ).toBe(a);
    expect(await axe(container)).toHaveNoViolations();
    unmount();

    const other = renderWithProviders(
      <Link href="/x" target="_blank">
        Docs
      </Link>,
    );
    const b = link(other.container);
    expect(b).toHaveAttribute("rel", "noopener noreferrer");
    expect(b.querySelector('[data-slot="link-external-icon"]')).not.toBeNull();
    expect(b.querySelector('[data-slot="link-external-text"]')).not.toBeNull();
  });

  it("V4 CC-27 LNK-09 [axe][keyboard]: unavailable is focusable, aria-disabled, blocks click, auxclick and Enter, tooltip on focus", async () => {
    const onClick = vi.fn();
    const onAuxClick = vi.fn();
    const { container, user } = renderWithProviders(
      <Link
        href="/roles"
        onClick={onClick}
        onAuxClick={onAuxClick}
        unavailable={{ reason: "Requires roles:read" }}
      >
        Manage roles
      </Link>,
    );
    const a = screen.getByRole("link", { name: "Manage roles" });
    expect(a).toHaveAttribute("aria-disabled", "true");
    expect(a).toHaveAttribute("href", "/roles");
    expect(a).toHaveAttribute("data-disabled");
    expect(a).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(a).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires roles:read",
    );
    const clicks: Event[] = [];
    a.addEventListener("click", (e) => clicks.push(e));
    await user.click(a);
    await user.keyboard("{Enter}");
    expect(clicks.length).toBe(2);
    expect(clicks.every((e) => e.defaultPrevented)).toBe(true);
    const aux = new MouseEvent("auxclick", {
      bubbles: true,
      cancelable: true,
      button: 1,
    });
    a.dispatchEvent(aux);
    expect(aux.defaultPrevented).toBe(true);
    expect(onClick).not.toHaveBeenCalled();
    expect(onAuxClick).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 [keyboard]: Tab focuses, Enter navigates, Space does not", async () => {
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <Link href="/registry" onClick={onClick}>
        Registry
      </Link>,
    );
    await user.tab();
    expect(screen.getByRole("link")).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onClick).toHaveBeenCalledTimes(1);
    await user.keyboard(" ");
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("V6 LNK-02 [unit]: warns for href=#, javascript: and an empty href", () => {
    for (const [i, href] of ["#", "javascript:void(0)", ""].entries()) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(
        <Link href={href}>Revoke token {i}</Link>,
      );
      expect(warned(/navigation|destination/)).toBe(true);
      unmount();
    }
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(<Link href="/ok">Credentials</Link>);
    expect(warns).not.toHaveBeenCalled();
  });

  it("V7 LNK-04 [unit]: warns for generic link text", () => {
    for (const t of ["here", "Click here", "more"]) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(<Link href="/x">{t}</Link>);
      expect(warned(/name the destination/)).toBe(true);
      unmount();
    }
  });

  it("V8 LNK-05 [unit]: mono sets text-mono and no font-* class", () => {
    const { container } = renderWithProviders(
      <Link href="/x" mono>
        lodash-es
      </Link>,
    );
    const list = link(container).className.split(" ");
    expect(list).toContain("text-mono");
    expect(list.some((c) => /^font-/.test(c))).toBe(false);
  });

  it("V9 LNK-07 [unit]: truncate adds the classes, the name is the full text, a non-string child warns", () => {
    const { container, unmount } = renderWithProviders(
      <Link href="/x" truncate>
        @kurra/a-very-long-package-name
      </Link>,
    );
    const list = link(container).className.split(" ");
    expect(list).toContain("truncate");
    expect(list).toContain("max-w-full");
    expect(
      screen.getByRole("link", { name: "@kurra/a-very-long-package-name" }),
    ).toBeTruthy();
    unmount();
    renderWithProviders(
      <Link href="/x" truncate>
        <b>Bold</b>
      </Link>,
    );
    expect(warned(/plain text/)).toBe(true);
  });

  it("V10 LNK-08 [unit]: link inside a button, and a button inside a link, warn", () => {
    const { unmount } = renderWithProviders(
      <button type="button">
        <Link href="/x">Inside</Link>
      </button>,
    );
    expect(warned(/nested interactive/)).toBe(true);
    unmount();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <Link href="/x">
        <button type="button">Inner</button>
      </Link>,
    );
    expect(warned(/nested interactive/)).toBe(true);
  });

  it("V11 CC-15 CC-17: asChild merges props onto a router link; external with asChild does not compile", () => {
    const Router = ({
      to,
      children,
      ...rest
    }: {
      to: string;
      children: ReactNode;
      className?: string;
    }) => (
      <a href={to} {...rest}>
        {children}
      </a>
    );
    const { container } = renderWithProviders(
      <Link asChild variant="muted">
        <Router to="/registry">Registry</Router>
      </Link>,
    );
    const a = link(container);
    expect(a).toHaveAttribute("href", "/registry");
    expect(a).toHaveAttribute("data-variant", "muted");
    expect(a.className).toContain("text-fg-muted");
    typeOnly(() => (
      // @ts-expect-error external is never with asChild
      <Link asChild external>
        <a href="/x">x</a>
      </Link>
    ));
    typeOnly(() => (
      // @ts-expect-error href is required without asChild
      <Link>x</Link>
    ));
    typeOnly(() => (
      // @ts-expect-error no size prop (CC-29)
      <Link href="/x" size="lg">
        x
      </Link>
    ));
    typeOnly(() => (
      // @ts-expect-error no disabled prop, use unavailable
      <Link href="/x" disabled>
        x
      </Link>
    ));
  });

  it("V12 CC-36: messages.opensInNewTab overrides the hidden text", () => {
    const { container } = renderWithProviders(
      <Link
        href="/x"
        external
        messages={{ opensInNewTab: "abre en otra pestana" }}
      >
        Docs
      </Link>,
    );
    expect(
      link(container).querySelector('[data-slot="link-external-text"]'),
    ).toHaveTextContent("abre en otra pestana");
  });

  it("V12 CC-36 [unit]: every word comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Link href="/x" external>
        Docs
      </Link>,
      { locale: "en-XA" },
    );
    await screen.findByRole("link");
    expect(untranslatedText(container, { allow: ["Docs"] })).toEqual([]);
  });

  it("V13 CC-45 [axe]: every variant, external and unavailable have no violations", async () => {
    const { container } = renderWithProviders(
      <div>
        <Link href="/a">Inline</Link>
        <Link href="/b" variant="standalone">
          Standalone
        </Link>
        <Link href="/c" variant="identity" mono>
          lodash-es
        </Link>
        <Link href="/d" variant="muted">
          Registry
        </Link>
        <Link href="/e" external>
          Docs
        </Link>
        <Link href="/f" unavailable={{ reason: "Requires roles:read" }}>
          Roles
        </Link>
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-45: data attributes and native props pass through; onClick composes on an available link", async () => {
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { container, user } = renderWithProviders(
      <Link href="/x" data-foo="1" aria-current="page" onClick={onClick}>
        Current
      </Link>,
    );
    expect(link(container)).toHaveAttribute("data-foo", "1");
    expect(link(container)).toHaveAttribute("aria-current", "page");
    await user.click(link(container));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});
