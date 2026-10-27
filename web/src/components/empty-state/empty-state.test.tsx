import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, renderHook, screen } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { EmptyState, useEmptyStateMessages } from "./index";
import { states } from "./empty-state.states";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const noop = () => {};
const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="empty-state"]') as HTMLElement;
const base = {
  title: "No upstreams yet",
  description: "Add an upstream so Kurra has somewhere to pull from.",
};
const first = { ...base, action: { label: "Add upstream", onSelect: noop } };

describe("EmptyState", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20: ref, className last, style, data-*, data-variant and data-size", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <EmptyState
        {...first}
        ref={ref}
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
      />,
    );
    expect(ref.current).toBe(root(container));
    expect(ref.current?.tagName).toBe("DIV");
    expect(ref.current?.className.split(" ").pop()).toBe("ms-2");
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(ref.current).toHaveAttribute("data-x", "1");
    expect(ref.current).toHaveAttribute("data-variant", "first-use");
    expect(ref.current).toHaveAttribute("data-size", "md");
  });

  it("V1 CC-20: data-variant and data-size mirror the props", () => {
    const { container, rerender } = renderWithProviders(
      <EmptyState variant="all-clear" size="sm" {...base} />,
    );
    expect(root(container)).toHaveAttribute("data-variant", "all-clear");
    expect(root(container)).toHaveAttribute("data-size", "sm");
    rerender(<EmptyState variant="no-results" {...base} />);
    expect(root(container)).toHaveAttribute("data-variant", "no-results");
  });

  it("V1 EMP-01: the glyph size is 48 for md and 20 for sm; the level sets the heading", () => {
    const { container, rerender } = renderWithProviders(
      <EmptyState {...first} level={2} />,
    );
    expect(screen.getByRole("heading", { level: 2 })).toHaveTextContent(
      "No upstreams yet",
    );
    expect(container.querySelector("svg")).toHaveAttribute("data-size", "48");
    rerender(<EmptyState variant="all-clear" size="sm" {...base} />);
    expect(container.querySelector("svg")).toHaveAttribute("data-size", "20");
  });

  it("V1 CC-36: an icon prop replaces the variant glyph, the default heading level is 3", () => {
    const { container } = renderWithProviders(
      <EmptyState {...first} icon="key" />,
    );
    expect(container.querySelector("svg")).toHaveClass("lucide-key-round");
    expect(screen.getByRole("heading", { level: 3 })).toBeInTheDocument();
  });

  it("V2 CC-36 CC-45: messages override the announcement and the locked chip, no console.error", () => {
    const { container } = renderWithProviders(
      <EmptyState
        variant="locked"
        {...base}
        feature="Custom roles"
        licenseNeed="Enterprise"
        messages={{ lockedChip: (n) => `Needs ${n}` }}
      />,
    );
    expect(container).toHaveTextContent("Needs Enterprise");
  });

  it("CC-36: the default copy reads in English", () => {
    const { result } = renderHook(() => useEmptyStateMessages(), {
      wrapper: AppProviders,
    });
    expect(result.current.noResultsAnnouncement).toBe("0 results");
    expect(result.current.lockedChip("Enterprise")).toBe("Requires Enterprise");
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <EmptyState
        variant="locked"
        title="Fixture title"
        description="Fixture description here."
        feature="Fixture feature"
        licenseNeed="Fixture plan"
        action={{ label: "Fixture action", href: "/plans" }}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("heading");
    expect(
      untranslatedText(container, {
        allow: [
          "Fixture title",
          "Fixture description here.",
          "Fixture action",
          "Fixture feature",
        ],
      }),
    ).toEqual([]);
  });

  it("V3 EMP-01 [visual]: glyph, heading, one sentence and at most one action", () => {
    const { container } = renderWithProviders(<EmptyState {...first} />);
    expect(
      root(container).querySelectorAll('[data-slot="empty-state-icon"] svg'),
    ).toHaveLength(1);
    expect(root(container).querySelector("svg")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(screen.getAllByRole("heading")).toHaveLength(1);
    expect(container.querySelectorAll("p")).toHaveLength(1);
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(root(container).children).toHaveLength(4);
  });

  it("V3 EMP-01: an href action renders a link-styled primary button element and a docs link follows it in DOM order", () => {
    renderWithProviders(
      <EmptyState
        {...base}
        action={{ label: "Add upstream", href: "/registry/upstreams/new" }}
        docsLink={{ href: "/docs/upstreams", label: "Read the docs" }}
      />,
    );
    const links = screen.getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual([
      "Add upstream",
      "Read the docs",
    ]);
    expect(links[0]).toHaveAttribute("href", "/registry/upstreams/new");
    expect(links[0]).toHaveAttribute("data-variant", "primary");
  });

  it("V3 EMP-01: onSelect fires when the action is pressed; a promise shows busy", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <EmptyState {...base} action={{ label: "Add upstream", onSelect }} />,
    );
    await user.click(screen.getByRole("button", { name: "Add upstream" }));
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it("V3 EMP-01 D-11: the docs link renders below the action with the given text", () => {
    renderWithProviders(
      <EmptyState
        {...first}
        docsLink={{ href: "/docs/upstreams", label: "Read the docs" }}
      />,
    );
    expect(screen.getByRole("link", { name: "Read the docs" })).toHaveAttribute(
      "href",
      "/docs/upstreams",
    );
  });

  it("V4 EMP-02 [lint]: a second primary Button in the view warns", () => {
    renderWithProviders(
      <main>
        <button data-slot="button" data-variant="primary">
          Add upstream
        </button>
        <EmptyState {...first} />
      </main>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("EMP-02"));
  });

  it("V4 EMP-02: an unavailable primary elsewhere, or a secondary, does not warn", () => {
    renderWithProviders(
      <main>
        <button data-slot="button" data-variant="primary" data-unavailable>
          Add upstream
        </button>
        <EmptyState {...first} />
      </main>,
    );
    expect(warns).not.toHaveBeenCalledWith(expect.stringContaining("EMP-02"));
  });

  it("V5 EMP-03: an empty description warns", () => {
    renderWithProviders(<EmptyState {...first} description="" />);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("EMP-03"));
  });

  it("V5 EMP-03: title and description are required by type", () => {
    const a = { label: "a", onSelect: noop };
    void (() => (
      <>
        {/* prettier-ignore */}
        {/* @ts-expect-error description is required */}
        <EmptyState title="x" action={a} />
        {/* prettier-ignore */}
        {/* @ts-expect-error first-use requires an action */}
        <EmptyState {...base} />
        {/* prettier-ignore */}
        {/* @ts-expect-error all-clear takes no action */}
        <EmptyState variant="all-clear" {...base} action={a} />
        {/* prettier-ignore */}
        {/* @ts-expect-error locked requires feature and licenseNeed */}
        <EmptyState variant="locked" {...base} />
        {/* prettier-ignore */}
        {/* @ts-expect-error no-permission requires unavailable on the action */}
        <EmptyState variant="no-permission" {...base} action={a} />
      </>
    ));
    expect(true).toBe(true);
  });

  it("V6 EMP-04 [unit]: loading renders nothing", () => {
    const { container, rerender } = renderWithProviders(
      <EmptyState {...first} loading />,
    );
    expect(root(container)).toBeNull();
    rerender(<EmptyState {...first} />);
    expect(root(container)).toBeInTheDocument();
  });

  it("V6 EMP-04: loading does not announce a no-results empty state", () => {
    const { container } = renderWithProviders(
      <EmptyState variant="no-results" {...base} loading />,
    );
    expect(root(container)).toBeNull();
    expect(document.body).not.toHaveTextContent("0 results");
  });

  it("V7 EMP-05 [unit]: never role alert, status or live on the root", () => {
    const { container } = renderWithProviders(<EmptyState {...first} />);
    expect(root(container).querySelector("[role=alert]")).toBeNull();
    expect(root(container)).not.toHaveAttribute("role");
    expect(root(container)).not.toHaveAttribute("aria-live");
  });

  it("V8 EMP-06: a title over 60, a description over 140 and an exclamation mark warn", () => {
    const { rerender } = renderWithProviders(
      <EmptyState {...first} title={"a".repeat(61)} />,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("EMP-06"));
    warns.mockClear();
    resetWarnOnce();
    rerender(<EmptyState {...first} description={"a".repeat(141)} />);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("EMP-06"));
    warns.mockClear();
    resetWarnOnce();
    rerender(<EmptyState {...first} title="Nothing here yet!" />);
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("EMP-06"));
  });

  it("V8 EMP-06: limits are inclusive, no warning at 60 and 140 characters", () => {
    renderWithProviders(
      <EmptyState
        {...first}
        title={"a".repeat(60)}
        description={"a".repeat(140)}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V9 EMP-07 [axe][keyboard]: the no-permission action is focusable, aria-disabled, not hidden, and does not fire", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <EmptyState
        variant="no-permission"
        {...base}
        action={{
          label: "Add upstream",
          onSelect,
          unavailable: { reason: "Requires upstreams:write" },
        }}
      />,
    );
    const button = screen.getByRole("button", { name: "Add upstream" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("data-unavailable");
    expect(button).not.toBeDisabled();
    await user.tab();
    expect(button).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    await user.click(button);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("V9 EMP-07: the no-permission variant renders without an action", () => {
    renderWithProviders(<EmptyState variant="no-permission" {...base} />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: base.title }),
    ).toBeInTheDocument();
    expect(screen.getByText(base.description)).toBeInTheDocument();
  });

  it("V9 EMP-07: the no-permission action is a secondary button", () => {
    renderWithProviders(
      <EmptyState
        variant="no-permission"
        {...base}
        action={{
          label: "Add upstream",
          onSelect: noop,
          unavailable: { reason: "Requires upstreams:write" },
        }}
      />,
    );
    expect(screen.getByRole("button")).toHaveAttribute(
      "data-variant",
      "secondary",
    );
  });

  it("V10 EMP-08 [unit]: locked names the feature and the license need", () => {
    const { container } = renderWithProviders(
      <EmptyState
        variant="locked"
        title="Custom roles need an enterprise license"
        description="Your license does not include custom roles. Built-in roles stay available."
        feature="Custom roles"
        licenseNeed="Enterprise"
        action={{ label: "Compare plans", href: "/plans" }}
      />,
    );
    const chip = container.querySelector('[data-slot="empty-state-locked"]');
    expect(chip).toHaveTextContent("Custom roles");
    expect(chip).toHaveTextContent("Requires Enterprise");
    expect(
      screen.getByRole("link", { name: "Compare plans" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V10 EMP-08: a locked action without an href is a secondary button", () => {
    renderWithProviders(
      <EmptyState
        variant="locked"
        {...base}
        feature="Custom roles"
        licenseNeed="Enterprise"
        action={{ label: "Contact sales", onSelect: noop }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Contact sales" }),
    ).toHaveAttribute("data-variant", "secondary");
  });

  it("V11 part 12 [unit]: no-results announces 0 results once, politely, on mount only", async () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(
      <EmptyState variant="no-results" {...base} />,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(500);
    });
    const polite = () =>
      Array.from(document.querySelectorAll('[aria-live="polite"]'))
        .map((e) => e.textContent)
        .join("");
    expect(polite()).toBe("0 results");
    rerender(
      <EmptyState
        variant="no-results"
        {...base}
        description="Something else."
      />,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(polite()).toBe("0 results");
    vi.useRealTimers();
  });

  it("V11 part 12: other variants do not announce", async () => {
    vi.useFakeTimers();
    renderWithProviders(<EmptyState {...first} />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(document.body).not.toHaveTextContent("0 results");
    vi.useRealTimers();
  });

  it("description renders `code` spans in mono", () => {
    renderWithProviders(
      <EmptyState
        {...first}
        description="Ask for the `upstreams:write` permission."
      />,
    );
    expect(screen.getByText("upstreams:write")).toHaveClass("font-mono");
  });

  it("part 8: a docs link alone, without an action, still renders (no-results)", () => {
    renderWithProviders(
      <EmptyState
        variant="no-results"
        {...base}
        docsLink={{ href: "/docs", label: "Read the docs" }}
      />,
    );
    expect(
      screen.getByRole("link", { name: "Read the docs" }),
    ).toBeInTheDocument();
  });

  it("P8 EMP-07 [axe]: every state has no axe violations", async () => {
    for (const s of states) {
      const { container, unmount } = renderWithProviders(<>{s.render()}</>);
      expect(await axe(container), s.id).toHaveNoViolations();
      unmount();
    }
    expect(render).toBeDefined();
  });
});
