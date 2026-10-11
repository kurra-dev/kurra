import { createRef, useState } from "react";
import { act, cleanup, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { IconButton } from "@/components/icon-button";
import { Icon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Panel,
  PanelActions,
  PanelBody,
  PanelDescription,
  PanelFooter,
  PanelHeader,
  PanelTitle,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  vi.useRealTimers();
  cleanup();
  vi.restoreAllMocks();
});

const noop = () => undefined;

function Basic(props: Partial<React.ComponentProps<typeof Panel>> = {}) {
  return (
    <Panel {...(props as object)}>
      <PanelHeader>
        <PanelTitle count={5}>Needs review</PanelTitle>
        <PanelDescription>Oldest first</PanelDescription>
        <PanelActions>
          <Button variant="ghost">Filters</Button>
          <Button variant="primary">Review all</Button>
        </PanelActions>
      </PanelHeader>
      <PanelBody>Body text</PanelBody>
      <PanelFooter>Showing 2 of 5</PanelFooter>
    </Panel>
  );
}

const collapsibleProps = { collapsible: true } as const;

describe("panel", () => {
  it("V1 CC-12 CC-13 CC-14: the ref reaches the section; className and style land on it", () => {
    const ref = createRef<HTMLElement>();
    renderWithProviders(
      <Basic ref={ref} className="extra" style={{ marginBlock: 3 }} />,
    );
    const region = screen.getByRole("region", { name: "Needs review" });
    expect(ref.current).toBe(region);
    expect(region.tagName).toBe("SECTION");
    expect(region).toHaveClass("extra");
    expect(region.style.marginBlock).toBe("3px");
    expect(region).toHaveAttribute("data-slot", "panel");
  });

  it("V1 CC-15: parts take their own ref and className", () => {
    const body = createRef<HTMLDivElement>();
    const footer = createRef<HTMLDivElement>();
    renderWithProviders(
      <Panel>
        <PanelHeader className="hdr">
          <PanelTitle className="ttl">Title</PanelTitle>
        </PanelHeader>
        <PanelBody ref={body} className="bd">
          x
        </PanelBody>
        <PanelFooter ref={footer} className="ft">
          y
        </PanelFooter>
      </Panel>,
    );
    expect(body.current).toHaveClass("bd");
    expect(footer.current).toHaveClass("ft");
    expect(screen.getByRole("heading")).toHaveClass("ttl");
    expect(document.querySelector('[data-slot="panel-header"]')).toHaveClass(
      "hdr",
    );
  });

  it("V2 CC-20: data-variant mirrors the variant; data-density only when given", () => {
    const { rerender } = renderWithProviders(<Basic />);
    const region = () => screen.getByRole("region");
    expect(region()).toHaveAttribute("data-variant", "padded");
    expect(region()).not.toHaveAttribute("data-density");
    rerender(<Basic variant="flush" density="compact" />);
    expect(region()).toHaveAttribute("data-variant", "flush");
    expect(region()).toHaveAttribute("data-density", "compact");
  });

  it("V2 CC-22: open parity, controlled and uncontrolled, fires on user toggle only", async () => {
    const onOpenChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <Basic
        {...collapsibleProps}
        defaultOpen={false}
        onOpenChange={onOpenChange}
      />,
    );
    const toggle = screen.getByRole("button", { name: "Needs review" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(onOpenChange).toHaveBeenCalledWith(true);
    rerender(
      <Basic {...collapsibleProps} open={false} onOpenChange={onOpenChange} />,
    );
    expect(onOpenChange).toHaveBeenCalledTimes(1); // a prop change is not a user toggle
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    expect(toggle).toHaveAttribute("aria-expanded", "false"); // controlled: the prop decides
  });

  it("V3 PNL-03: the title is an h2 (or h3), one per Panel, and names the region", () => {
    const { rerender } = renderWithProviders(<Basic />);
    expect(screen.getAllByRole("heading")).toHaveLength(1);
    expect(screen.getByRole("heading", { level: 2 })).toHaveTextContent(
      "Needs review",
    );
    const region = screen.getByRole("region", { name: "Needs review" });
    expect(region).toHaveAttribute(
      "aria-labelledby",
      screen.getByRole("heading").id,
    );
    rerender(
      <Panel>
        <PanelHeader>
          <PanelTitle level={3}>Cache</PanelTitle>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    expect(screen.getByRole("heading", { level: 3 })).toBeInTheDocument();
  });

  it("V3 PNL-03 [axe]: no violations in every state", async () => {
    const states = [
      <Basic key="a" />,
      <Basic key="b" variant="flush" density="compact" />,
      <Basic key="c" {...collapsibleProps} />,
      <Basic key="d" {...collapsibleProps} defaultOpen={false} />,
      <Basic key="e" status="loading" />,
      <Basic
        key="f"
        status="error"
        error={{ message: "Failed", onRetry: noop }}
      />,
      <Basic key="g" empty={<p>Nothing here</p>} />,
      <Panel
        key="h"
        variant="locked"
        locked={{ feature: "SAML", action: <Button>Learn more</Button> }}
      >
        <PanelHeader>
          <PanelTitle>SAML group mapping</PanelTitle>
        </PanelHeader>
        <PanelBody />
      </Panel>,
    ];
    for (const ui of states) {
      const { container, unmount } = renderWithProviders(ui);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("V4 PNL-02: a Panel inside a Panel throws in development and names both", () => {
    expect(() =>
      renderWithProviders(
        <Panel>
          <PanelHeader>
            <PanelTitle>Outer</PanelTitle>
          </PanelHeader>
          <PanelBody>
            <Panel>
              <PanelHeader>
                <PanelTitle>Inner</PanelTitle>
              </PanelHeader>
              <PanelBody>x</PanelBody>
            </Panel>
          </PanelBody>
        </Panel>,
      ),
    ).toThrow(/A Panel cannot contain another Panel \(PNL-02\)/);
  });

  it("CC-10: every part outside Panel throws a named error", () => {
    const parts: [string, React.ReactElement][] = [
      ["PanelHeader", <PanelHeader key="1" />],
      ["PanelTitle", <PanelTitle key="2">t</PanelTitle>],
      ["PanelDescription", <PanelDescription key="3" />],
      ["PanelActions", <PanelActions key="4" />],
      ["PanelBody", <PanelBody key="5" />],
      ["PanelFooter", <PanelFooter key="6" />],
    ];
    for (const [name, ui] of parts) {
      expect(() => renderWithProviders(ui)).toThrow(
        `${name} must be used inside Panel.`,
      );
    }
  });

  it("V5 PNL-09 [keyboard]: the collapse control is a button inside the heading with aria-expanded and aria-controls; Enter and Space toggle; the count stays", async () => {
    const { user } = renderWithProviders(<Basic {...collapsibleProps} />);
    const heading = screen.getByRole("heading");
    const toggle = within(heading).getByRole("button", {
      name: "Needs review",
    });
    const body = document.querySelector<HTMLElement>(
      '[data-slot="panel-body"]',
    )!;
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveAttribute("aria-controls", body.id);
    expect(body).toBeVisible();
    toggle.focus();
    await user.keyboard("{Enter}");
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(body).not.toBeVisible();
    expect(body).toHaveAttribute("data-state", "closed");
    expect(screen.getByRole("region")).toHaveAttribute("data-state", "closed");
    expect(screen.getByText("Showing 2 of 5")).not.toBeVisible();
    expect(screen.getByText("5")).toBeVisible(); // Count badge stays
    await user.keyboard(" ");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(body).toBeVisible();
  });

  it("V5 PNL-09: a Panel that does not collapse has no button in the title and no data-state", () => {
    renderWithProviders(<Basic />);
    expect(
      within(screen.getByRole("heading")).queryByRole("button"),
    ).toBeNull();
    expect(screen.getByRole("region")).not.toHaveAttribute("data-state");
  });

  it("V6 G-52: locked shows the feature name, the lock and the action; no collapse", () => {
    const onAction = vi.fn();
    renderWithProviders(
      <Panel
        variant="locked"
        locked={{
          feature: "SAML group mapping",
          action: <Button onClick={onAction}>Learn about Enterprise</Button>,
        }}
      >
        <PanelHeader>
          <PanelTitle>SAML group mapping</PanelTitle>
        </PanelHeader>
        <PanelBody>ignored</PanelBody>
      </Panel>,
    );
    const region = screen.getByRole("region", { name: "SAML group mapping" });
    expect(region).toHaveAttribute("data-variant", "locked");
    expect(
      within(region).getByText(
        "SAML group mapping requires the Enterprise plan.",
      ),
    ).toBeInTheDocument();
    expect(within(region).getByText("Requires Enterprise")).toBeInTheDocument();
    expect(region.querySelector('svg[data-slot="icon"]')).not.toBeNull();
    expect(within(region).queryByText("ignored")).toBeNull();
    expect(
      within(screen.getByRole("heading")).queryByRole("button"),
    ).toBeNull();
    expect(
      within(region).getByRole("button", { name: "Learn about Enterprise" }),
    ).toBeInTheDocument();
  });

  it("V7 CC-43: loading shows the skeleton after 300 ms, holds it 500 ms; the title stays", async () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(<Basic status="loading" />);
    const region = screen.getByRole("region");
    const bars = () =>
      Array.from(region.querySelectorAll('[data-slot="skeleton"]'));
    expect(region).toHaveAttribute("aria-busy", "true");
    expect(region).toHaveAttribute("data-loading");
    expect(screen.getByRole("heading")).toHaveTextContent("Needs review");
    expect(bars().every((bar) => bar.classList.contains("invisible"))).toBe(
      true,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(bars().length).toBeGreaterThan(0);
    expect(bars().some((bar) => bar.classList.contains("invisible"))).toBe(
      false,
    );
    expect(screen.queryByText("Body text")).toBeNull();
    rerender(<Basic status="ready" />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(499);
    });
    expect(bars().length).toBeGreaterThan(0); // held for the minimum
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2);
    });
    expect(bars()).toHaveLength(0);
    expect(screen.getByText("Body text")).toBeInTheDocument();
    expect(region).not.toHaveAttribute("aria-busy");
  });

  it("V7 G-63: a load shorter than 300 ms never shows a skeleton", async () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(<Basic status="loading" />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    rerender(<Basic status="ready" />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(700);
    });
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(0);
    expect(screen.getByText("Body text")).toBeInTheDocument();
  });

  it("V8 entry 6: error shows the alert with the message and Retry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        status="error"
        error={{ message: "Could not load traffic.", onRetry }}
      />,
    );
    const alert = within(screen.getByRole("region")).getByRole("status");
    expect(alert).toHaveTextContent("Could not load traffic.");
    expect(screen.queryByText("Body text")).toBeNull();
    expect(screen.getByRole("heading")).toHaveTextContent("Needs review");
    await user.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("V8: an error without onRetry has no Retry button", () => {
    renderWithProviders(<Basic status="error" error={{ message: "Failed" }} />);
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("V9 entry 6: empty renders in the body in place of the content", () => {
    renderWithProviders(<Basic empty={<p>No versions awaiting review</p>} />);
    expect(screen.getByText("No versions awaiting review")).toBeInTheDocument();
    expect(screen.queryByText("Body text")).toBeNull();
  });

  it("V10 PNL-04: a dev warning above 2 visible header actions", () => {
    renderWithProviders(
      <Panel>
        <PanelHeader>
          <PanelTitle>T</PanelTitle>
          <PanelActions>
            <Button variant="ghost">One</Button>
            <Button variant="ghost">Two</Button>
            <Button variant="ghost">Three</Button>
          </PanelActions>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    expect(warns).toHaveBeenCalledWith(
      expect.stringContaining("at most 2 actions"),
    );
  });

  it("V10 PNL-04: an overflow menu does not count; more than one primary warns", () => {
    const { unmount } = renderWithProviders(
      <Panel>
        <PanelHeader>
          <PanelTitle>T</PanelTitle>
          <PanelActions>
            <Button variant="ghost">One</Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <IconButton aria-label="More actions">
                  <Icon name="more" size={16} />
                </IconButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent>{null}</DropdownMenuContent>
            </DropdownMenu>
            <Button variant="primary">Two</Button>
          </PanelActions>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    expect(warns).not.toHaveBeenCalled();
    unmount();
    renderWithProviders(
      <Panel>
        <PanelHeader>
          <PanelTitle>T</PanelTitle>
          <PanelActions>
            <Button variant="primary">One</Button>
            <Button variant="primary">Two</Button>
          </PanelActions>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    expect(warns).toHaveBeenCalledWith(
      expect.stringContaining("at most one primary"),
    );
  });

  it("V11 PNL-06: count renders the count badge, not text in the title", () => {
    renderWithProviders(<Basic />);
    const heading = screen.getByRole("heading");
    expect(heading).toHaveTextContent(/^Needs review$/);
    const badge = document.querySelector('[data-slot="count-badge"]');
    expect(badge).toHaveTextContent("5");
    expect(heading.contains(badge)).toBe(false);
  });

  it("V12 PNL-07: no color, tone or asChild prop compiles on Panel", () => {
    // Compile-time only: never called.
    function typeOnly() {
      // @ts-expect-error tone is forbidden (PNL-07)
      void (<Panel tone="warning" />);
      // @ts-expect-error a color prop is forbidden (PNL-07)
      void (<Panel color="red" />);
      // @ts-expect-error asChild is forbidden on Panel
      void (<Panel asChild />);
      // @ts-expect-error role is fixed
      void (<Panel role="alert" />);
      // @ts-expect-error a locked Panel needs its feature and action
      void (<Panel variant="locked" />);
      const both = { feature: "x", action: null };
      // @ts-expect-error a locked Panel does not collapse
      void (<Panel variant="locked" collapsible locked={both} />);
      // @ts-expect-error heading levels are 2 or 3
      void (<PanelTitle level={4}>x</PanelTitle>);
      // @ts-expect-error an error status needs the error
      void (<Panel status="error" />);
    }
    expect(typeof typeOnly).toBe("function");
  });

  it("V13 CC-36: messages override the default copy; no console.error", async () => {
    const { user } = renderWithProviders(
      <Panel
        collapsible
        messages={{ collapseLabel: "Fold", expandLabel: "Unfold" }}
        status="ready"
      >
        <PanelHeader>
          <PanelTitle>{""}</PanelTitle>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    const toggle = screen.getByRole("button", { name: "Fold" });
    await user.click(toggle);
    expect(screen.getByRole("button", { name: "Unfold" })).toBeInTheDocument();
    cleanup();
    renderWithProviders(
      <Basic
        status="error"
        error={{ message: "Failed", onRetry: noop }}
        messages={{ retryLabel: "Try again" }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
    expect(errors).not.toHaveBeenCalled();
  });

  it("CC-15: asChild on PanelTitle and PanelDescription keeps the heading role and the ref", () => {
    const ref = createRef<HTMLHeadingElement>();
    renderWithProviders(
      <Panel collapsible>
        <PanelHeader>
          <PanelTitle asChild ref={ref} count={2}>
            <h3 className="mine">Advisories</h3>
          </PanelTitle>
          <PanelDescription asChild>
            <span data-testid="desc">Newest first</span>
          </PanelDescription>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
    );
    const heading = screen.getByRole("heading", { level: 3 });
    expect(ref.current).toBe(heading);
    expect(heading).toHaveClass("mine");
    expect(
      within(heading).getByRole("button", { name: "Advisories" }),
    ).toBeInTheDocument();
    expect(screen.getByTestId("desc")).toHaveAttribute(
      "data-slot",
      "panel-description",
    );
  });

  it("CC-19: root and body mirror data-state; a controlled owner toggles it", async () => {
    function Owner() {
      const [open, setOpen] = useState(true);
      return <Basic {...collapsibleProps} open={open} onOpenChange={setOpen} />;
    }
    const { user } = renderWithProviders(<Owner />);
    await user.click(screen.getByRole("button", { name: "Needs review" }));
    expect(screen.getByRole("region")).toHaveAttribute("data-state", "closed");
    expect(document.querySelector('[data-slot="panel-body"]')).toHaveAttribute(
      "data-state",
      "closed",
    );
  });

  it("PNL-01 PNL-07: the surface carries no shadow, stripe or tint classes and the strip is subtle", () => {
    renderWithProviders(<Basic />);
    const region = screen.getByRole("region");
    expect(region.className).not.toMatch(
      /shadow|border-l-|verdict|bg-(brand|quarantine)/,
    );
    expect(region).toHaveClass(
      "rounded-panel",
      "border",
      "border-border-default",
      "bg-bg-surface",
    );
    const header = document.querySelector('[data-slot="panel-header"]')!;
    expect(header).toHaveAttribute("data-surface", "subtle");
  });

  it("PNL-05: a flush body has no padding classes", () => {
    renderWithProviders(<Basic variant="flush" />);
    const body = document.querySelector('[data-slot="panel-body"]')!;
    expect(body.className).not.toMatch(/\bp-\d/);
  });

  it("pseudo-locale: the locked, error, loading and icon-only states have no untranslated text", async () => {
    const allow = [
      "Needs review",
      "Oldest first",
      "Filters",
      "Review all",
      "Body text",
      "Showing 2 of 5",
      "SAML group mapping",
      "Learn about Enterprise",
      "Failed",
      // Hidden tone prefix of the inline alert, which has its own catalog entry in another component.
      "Error:",
    ];
    const locked = renderWithProviders(
      <Panel
        variant="locked"
        locked={{
          feature: "SAML group mapping",
          action: <Button>Learn about Enterprise</Button>,
        }}
      >
        <PanelHeader>
          <PanelTitle>SAML group mapping</PanelTitle>
        </PanelHeader>
        <PanelBody>ignored</PanelBody>
      </Panel>,
      { locale: "en-XA" },
    );
    await screen.findByRole("region");
    expect(untranslatedText(locked.container, { allow })).toEqual([]);
    locked.unmount();

    const failed = renderWithProviders(
      <Basic status="error" error={{ message: "Failed", onRetry: noop }} />,
      { locale: "en-XA" },
    );
    await screen.findByRole("region");
    expect(untranslatedText(failed.container, { allow })).toEqual([]);
    failed.unmount();

    const loading = renderWithProviders(<Basic status="loading" />, {
      locale: "en-XA",
    });
    await screen.findByRole("region");
    expect(untranslatedText(loading.container, { allow })).toEqual([]);
    loading.unmount();

    const iconOnly = renderWithProviders(
      <Panel collapsible>
        <PanelHeader>
          <PanelTitle>{""}</PanelTitle>
        </PanelHeader>
        <PanelBody>x</PanelBody>
      </Panel>,
      { locale: "en-XA" },
    );
    await screen.findByRole("region");
    expect(untranslatedText(iconOnly.container, { allow })).toEqual([]);
  });

  it("no console.error from any state", () => {
    renderWithProviders(<Basic />);
    expect(errors).not.toHaveBeenCalled();
  });
});
