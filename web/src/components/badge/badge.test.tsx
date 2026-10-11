import { createRef, type ReactElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  render as renderPlain,
  screen,
  waitFor,
} from "@testing-library/react";

// eslint-disable-next-line kurra/verdict-glyph-scope -- V7 feeds a verdict glyph to prove the warning
import { Icon, VerdictIcon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Badge, BadgeGroup, badgeVariants } from "./index";

// The badge reads its copy from the catalog, so every render needs the i18n provider.
const i18n = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: i18n });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  vi.useFakeTimers();
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const advance = (ms: number) => act(() => void vi.advanceTimersByTime(ms));
const typeOnly = (fn: () => unknown): void => void fn;
const badge = (c: HTMLElement) =>
  c.querySelector('[data-slot="badge"]') as HTMLElement;

describe("Badge", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the span, className last, style merged", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = render(
      <Badge ref={ref} className="ms-2 h-6" style={{ marginInlineStart: 3 }}>
        Mirror
      </Badge>,
    );
    expect(ref.current).toBe(badge(container));
    expect(ref.current?.tagName).toBe("SPAN");
    expect(ref.current?.className.split(" ").pop()).toBe("h-6");
    expect(ref.current?.className).not.toMatch(/\bh-5\b/);
    expect(ref.current?.style.marginInlineStart).toBe("3px");
  });

  it("V2 CC-20: data-variant mirrors the variant; outline uses the outline tokens", () => {
    const { container, rerender } = render(<Badge>Mirror</Badge>);
    expect(badge(container)).toHaveAttribute("data-variant", "neutral");
    rerender(<Badge variant="outline">Default</Badge>);
    expect(badge(container)).toHaveAttribute("data-variant", "outline");
    expect(badge(container).className).toContain("border-border-default");
  });

  it("V3 BDG-02 [axe]: no tabindex, href or role, not focusable; interactive props do not compile", async () => {
    vi.useRealTimers();
    const { container } = render(<Badge>Auditor</Badge>);
    const el = badge(container);
    expect(el).not.toHaveAttribute("tabindex");
    expect(el).not.toHaveAttribute("href");
    expect(el).not.toHaveAttribute("role");
    el.focus();
    expect(document.activeElement).not.toBe(el);
    expect(await axe(container)).toHaveNoViolations();
    typeOnly(() => [
      // @ts-expect-error a badge is never a button
      <Badge key="a" onClick={() => {}}>
        x
      </Badge>,
      // @ts-expect-error a badge is never a link
      <Badge key="b" href="/x">
        x
      </Badge>,
      // @ts-expect-error no role
      <Badge key="c" role="button">
        x
      </Badge>,
      // @ts-expect-error no tabIndex
      <Badge key="d" tabIndex={0}>
        x
      </Badge>,
      // @ts-expect-error no asChild
      <Badge key="e" asChild>
        x
      </Badge>,
      // @ts-expect-error no tone
      <Badge key="f" tone="green">
        x
      </Badge>,
      // @ts-expect-error no color
      <Badge key="g" color="green">
        x
      </Badge>,
    ]);
  });

  it("V4 BDG-03 [unit]: warns above three words; never truncates", () => {
    const { container } = render(<Badge>One two three</Badge>);
    expect(warns).not.toHaveBeenCalled();
    const cls = badge(container).className;
    expect(cls).toContain("whitespace-nowrap");
    expect(cls).not.toMatch(/\btruncate\b|text-ellipsis|overflow-hidden/);
    render(<Badge>One two three four</Badge>);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("BDG-03"));
  });

  it("V5 BDG-04 [unit]: BadgeGroup renders two badges plus overflow; warns without overflow", () => {
    const { container, rerender } = render(
      <BadgeGroup overflow={<span>+1</span>}>
        <Badge>Mirror</Badge>
        <Badge>Default</Badge>
        <Badge>Beta</Badge>
      </BadgeGroup>,
    );
    const group = container.querySelector(
      '[data-slot="badge-group"]',
    ) as HTMLElement;
    expect(group.querySelectorAll('[data-slot="badge"]')).toHaveLength(2);
    expect(group).toHaveTextContent("MirrorDefault+1");
    expect(screen.queryByText("Beta")).toBeNull();
    expect(warns).not.toHaveBeenCalled();
    rerender(
      <BadgeGroup>
        <Badge>Mirror</Badge>
        <Badge>Default</Badge>
        <Badge>Beta</Badge>
      </BadgeGroup>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("BDG-04"));
  });

  it("V6 CC-42 [unit]: loading shows nothing at 299 ms, the skeleton at 300, held 500 ms; box reserved", () => {
    const { container, rerender } = render(<Badge loading>Mirror</Badge>);
    advance(299);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(badge(container)).toHaveAttribute("aria-busy", "true");
    expect(badge(container)).toHaveAttribute("data-loading");
    expect(badge(container).className).toContain("min-w-12");
    advance(1);
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    expect(badge(container).className).toMatch(/\bw-12\b/);
    expect(badge(container).className).toMatch(/\bh-5\b/);
    expect(screen.getByText("Loading badge")).toHaveClass("sr-only");
    rerender(<Badge>Mirror</Badge>);
    advance(499);
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
    advance(1);
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(badge(container)).not.toHaveAttribute("aria-busy");
    expect(badge(container)).toHaveTextContent("Mirror");
  });

  it("V7 BDG-05 [unit]: warns when leading is a verdict glyph or the shield; a neutral icon is fine", () => {
    const { rerender } = render(
      <Badge leading={<Icon name="lock" size={12} />}>Enterprise</Badge>,
    );
    expect(warns).not.toHaveBeenCalled();
    rerender(
      <Badge leading={<VerdictIcon verdict="allowed" size={12} />}>
        Enterprise
      </Badge>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("BDG-05"));
    resetWarnOnce();
    warns.mockClear();
    rerender(
      <Badge leading={<Icon name="section-compliance" size={12} />}>
        Enterprise
      </Badge>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("BDG-05"));
  });

  it("V8 BDG-06 [axe]: after the name in DOM order it reads 'npmjs, Mirror'; axe clean", async () => {
    vi.useRealTimers();
    const { container } = render(
      <div>
        <span>npmjs</span>
        <BadgeGroup overflow={<span role="img" aria-label="2 more" />}>
          <Badge leading={<Icon name="lock" size={12} />}>Mirror</Badge>
          <Badge>Default</Badge>
        </BadgeGroup>
      </div>,
    );
    expect(container.textContent).toBe("npmjsMirrorDefault");
    expect(container.querySelector("svg")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 CC-36 CC-45: messages override the loading label; data-slot and neutral cva only", () => {
    const { container } = render(
      <Badge loading messages={{ loadingLabel: "Wird geladen" }}>
        Mirror
      </Badge>,
    );
    advance(300);
    expect(screen.getByText("Wird geladen")).toBeInTheDocument();
    expect(badge(container)).toBeInTheDocument();
  });

  it("V10 BDG-01 [lint]: the cva and source use no verdict or brand tokens", () => {
    const src =
      badgeVariants({ variant: "neutral" }) +
      badgeVariants({ variant: "outline" });
    expect(src).not.toMatch(/allow|quarantin|block|brand|danger|warn/);
    for (const f of ["badge.tsx", "badge.variants.ts"]) {
      const text = readFileSync(`src/components/badge/${f}`, "utf8");
      expect(text).not.toMatch(/-(allow|quarantine|block|brand)\b|bg-brand/);
    }
  });

  it("V12 CC-45: neutral carries the subtle-host outline treatment as a surface-subtle variant", () => {
    const cls = badgeVariants({ variant: "neutral" });
    expect(cls).toContain("surface-subtle:border-border-default");
    expect(cls).toContain("surface-subtle:bg-bg-surface");
  });

  it("V11 G-07: high contrast draws the border through pill-border on neutral", () => {
    expect(badgeVariants({ variant: "neutral" })).toContain("pill-border");
  });

  it("CC-36: the loading text comes from the catalog", async () => {
    vi.useRealTimers();
    const { container } = renderWithProviders(<Badge loading>Fixture</Badge>, {
      locale: "en-XA",
    });
    await waitFor(() =>
      expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull(),
    );
    expect(untranslatedText(container)).toEqual([]);
    expect(container.querySelector(".sr-only")).not.toBeNull();
  });
});
