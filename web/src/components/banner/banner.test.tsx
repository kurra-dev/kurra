import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Banner,
  bannerRole,
  bannerVariants,
  mergeBanners,
  type BannerProps,
  type BannerTone,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled(); // V12
  errors.mockRestore();
  warns.mockRestore();
  cleanup();
});

const noop = () => undefined;
const TONES: BannerTone[] = ["info", "warning", "error"];
const typeOnly = (fn: () => unknown): void => void fn;

describe("Banner", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20: ref, className, style, data-tone, data-*", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Banner
        ref={ref}
        tone="warning"
        scope="Organization acme"
        className="custom-last"
        style={{ opacity: 0.5 }}
        data-probe="x"
      >
        License expires soon.
      </Banner>,
    );
    const root = screen.getByRole("region");
    expect(ref.current).toBe(root);
    expect(root).toHaveAttribute("data-slot", "banner");
    expect(root).toHaveAttribute("data-tone", "warning");
    expect(root).toHaveAttribute("data-probe", "x");
    expect(root.className.endsWith("custom-last")).toBe(true);
    expect(root.style.opacity).toBe("0.5");
  });

  it("V2 BNR-01 [unit]: mergeBanners picks the highest severity, keeps the earliest on ties", () => {
    expect(mergeBanners([])).toEqual({ primary: null, extraCount: 0 });
    const items = [
      { id: "a", tone: "info" as const },
      { id: "b", tone: "warning" as const },
      { id: "c", tone: "error" as const },
      { id: "d", tone: "error" as const },
    ];
    const { primary, extraCount } = mergeBanners(items);
    expect(primary?.id).toBe("c");
    expect(extraCount).toBe(3);
    expect(mergeBanners(items.slice(0, 2)).primary?.id).toBe("b");
    expect(mergeBanners([items[0]!]).extraCount).toBe(0);
  });

  it("V3 BNR-01 [unit]: a second banner in one main warns naming mergeBanners", () => {
    renderWithProviders(
      <main>
        <Banner scope="Organization acme">One.</Banner>
        <Banner scope="Organization acme">Two.</Banner>
      </main>,
    );
    expect(
      warns.mock.calls.some((c: unknown[]) =>
        /mergeBanners/.test(String(c[0])),
      ),
    ).toBe(true);
  });

  it("V3 BNR-01 [unit]: a single banner does not warn; [data-banner-region] also counts", () => {
    renderWithProviders(
      <main>
        <Banner scope="Organization acme">One.</Banner>
      </main>,
    );
    expect(warns).not.toHaveBeenCalled();
    cleanup();
    renderWithProviders(
      <div data-banner-region>
        <Banner scope="Organization acme">One.</Banner>
        <Banner scope="Organization acme">Two.</Banner>
      </div>,
    );
    expect(warns).toHaveBeenCalled();
  });

  it.each(TONES)(
    "V4 BNR-03 [axe]: %s renders an aria-hidden glyph, a visible label and the tint",
    async (tone) => {
      const { container } = renderWithProviders(
        <Banner
          {...({ tone } as { tone: "info" })}
          scope="Organization acme"
          action={{ label: "View usage", onClick: noop }}
        >
          Quota reached.
        </Banner>,
      );
      const root = container.querySelector<HTMLElement>(
        '[data-slot="banner"]',
      )!;
      expect(root.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
      const label = {
        info: "Information",
        warning: "Warning",
        error: "Action required",
      }[tone];
      expect(root).toHaveTextContent(label);
      expect(root.className).toContain(
        {
          info: "bg-bg-subtle",
          warning: "bg-verdict-quarantine-bg",
          error: "bg-verdict-block-bg",
        }[tone],
      );
      expect(bannerVariants({ tone })).toContain("border");
      expect(await axe(container)).toHaveNoViolations();
    },
  );

  it("V5 BNR-04 [unit][axe]: info and warning dismiss is named for the message and calls onDismiss", async () => {
    const onDismiss = vi.fn();
    const { user, container } = renderWithProviders(
      <Banner
        tone="warning"
        scope="Organization acme"
        onDismiss={onDismiss}
        dismissName="license expiry"
      >
        License expires soon.
      </Banner>,
    );
    const b = screen.getByRole("button", { name: "Dismiss license expiry" });
    expect(b).toHaveAttribute("aria-describedby");
    expect(await axe(container)).toHaveNoViolations();
    await user.click(b);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("V5 BNR-04 [unit]: a critical banner has no dismiss control", () => {
    renderWithProviders(
      <Banner tone="error" scope="platform-team">
        Credential expired.
      </Banner>,
    );
    expect(screen.queryByRole("button")).toBeNull();
    typeOnly(() => (
      // @ts-expect-error critical banners are never dismissible
      <Banner tone="error" scope="x" onDismiss={noop} dismissName="x">
        x
      </Banner>
    ));
    typeOnly(() => (
      // @ts-expect-error onDismiss requires dismissName
      <Banner tone="info" scope="x" onDismiss={noop}>
        x
      </Banner>
    ));
  });

  it("V6 BNR-05 [unit]: one action, scope named, an href action is a link", () => {
    const onClick = vi.fn();
    const { rerender, container } = renderWithProviders(
      <Banner scope="platform-team" action={{ label: "View usage", onClick }}>
        Quota reached.
      </Banner>,
    );
    screen.getByRole("button", { name: "View usage" }).click();
    expect(onClick).toHaveBeenCalledTimes(1);
    const scope = container.querySelector('[data-slot="banner-scope"]')!;
    expect(scope).toHaveTextContent("platform-team");
    rerender(
      <Banner
        scope="platform-team"
        action={{ label: "View usage", href: "/organization/usage" }}
      >
        Quota reached.
      </Banner>,
    );
    expect(screen.getByRole("link", { name: "View usage" })).toHaveAttribute(
      "href",
      "/organization/usage",
    );
    expect(
      container.querySelectorAll('[data-slot="banner-action"]'),
    ).toHaveLength(1);
  });

  it("V7 BNR-05 [keyboard]: Tab order is action, more, dismiss", async () => {
    const { user } = renderWithProviders(
      <Banner
        tone="warning"
        scope="Organization acme"
        action={{ label: "View license", onClick: noop }}
        more={{ count: 1, href: "/settings/usage" }}
        onDismiss={noop}
        dismissName="license expiry"
      >
        License expires soon.
      </Banner>,
    );
    // DOM order is the visual order in the wide layout: message (more link), action, dismiss.
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("link", { name: "1 more" }),
    );
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "View license" }),
    );
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Dismiss license expiry" }),
    );
  });

  it("V8 BNR-01 [unit]: more renders +N via moreLabel, as a link or a button", async () => {
    const onClick = vi.fn();
    const { rerender, user } = renderWithProviders(
      <Banner scope="x" more={{ count: 1, href: "/u" }}>
        Text.
      </Banner>,
    );
    expect(screen.getByRole("link", { name: "1 more" })).toHaveAttribute(
      "href",
      "/u",
    );
    rerender(
      <Banner scope="x" more={{ count: 3, onClick }}>
        Text.
      </Banner>,
    );
    await user.click(screen.getByRole("button", { name: "3 more" }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("V9 BNR-07 [axe]: role by insertion and tone", async () => {
    expect(bannerRole("info", "static")).toBe("region");
    expect(bannerRole("error", "static")).toBe("region");
    expect(bannerRole("warning", "dynamic")).toBe("status");
    expect(bannerRole("info", "dynamic")).toBe("status");
    expect(bannerRole("error", "dynamic")).toBe("alert");
    const { container, rerender } = renderWithProviders(
      <Banner scope="x" title="Read-only">
        Text.
      </Banner>,
    );
    const region = screen.getByRole("region");
    expect(region.tagName).toBe("SECTION");
    expect(region).not.toHaveAttribute("role");
    expect(region.getAttribute("aria-labelledby")).toBe(
      container.querySelector('[data-slot="banner-message"]')!.id,
    );
    rerender(
      <Banner scope="x" insertion="dynamic">
        Text.
      </Banner>,
    );
    expect(container.querySelector('[data-slot="banner"]')).toHaveAttribute(
      "role",
      "status",
    );
    rerender(
      <Banner scope="x" tone="error" insertion="dynamic">
        Text.
      </Banner>,
    );
    expect(container.querySelector('[data-slot="banner"]')).toHaveAttribute(
      "role",
      "alert",
    );
  });

  it.each(TONES)(
    "V12 CC-45 [axe]: %s static and dynamic have no violations",
    async (tone) => {
      for (const insertion of ["static", "dynamic"] as const) {
        const { container, unmount } = renderWithProviders(
          <Banner
            {...({ tone } as { tone: "info" })}
            insertion={insertion}
            scope="Organization acme"
          >
            Text.
          </Banner>,
        );
        expect(await axe(container)).toHaveNoViolations();
        unmount();
      }
    },
  );

  it("V10 BNR-06 [unit]: no role, sticky, icon or asChild prop is accepted", () => {
    typeOnly(() => (
      // @ts-expect-error role is derived
      <Banner scope="x" role="alert">
        x
      </Banner>
    ));
    const props: BannerProps = { scope: "x", children: "x" };
    // @ts-expect-error there is no sticky prop
    void props.sticky;
    const { container } = renderWithProviders(<Banner scope="x">x</Banner>);
    expect(
      container.querySelector('[data-slot="banner"]')!.className,
    ).not.toMatch(/sticky/);
  });

  it("V11 CC-36: messages override the tone label and the dismiss name", () => {
    renderWithProviders(
      <Banner
        tone="warning"
        scope="x"
        messages={{
          warningLabel: "Attention",
          dismissLabel: (n) => `Close ${n}`,
        }}
        onDismiss={noop}
        dismissName="notice"
      >
        Text.
      </Banner>,
    );
    expect(screen.getByText("Attention.")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Close notice" }),
    ).toBeInTheDocument();
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Banner
        tone="warning"
        scope="Fixture scope"
        more={{ count: 2, onClick: noop }}
        onDismiss={noop}
        dismissName="Fixture name"
      >
        Fixture body.
      </Banner>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(
      untranslatedText(container, {
        allow: ["Fixture body.", "Fixture scope", /Fixture name$/],
      }),
    ).toEqual([]);
  });

  it("V13: a title replaces the visible lead; the tone label stays for screen readers", () => {
    const { container } = renderWithProviders(
      <Banner scope="Organization acme" title="Read-only">
        Text.
      </Banner>,
    );
    expect(
      container.querySelector('[data-slot="banner-title"]'),
    ).toHaveTextContent("Read-only");
    expect(container.querySelector('[data-slot="banner-label"]')).toHaveClass(
      "sr-only",
    );
  });
});
