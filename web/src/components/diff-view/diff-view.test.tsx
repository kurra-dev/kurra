import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook, screen, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import { DiffView, useDiffViewMessages, type DiffLine } from "./index";
import { buildRows, squares } from "./diff-view.logic";
import {
  changes,
  hunkLines,
  identicalLines,
  longRunLines,
  packageLines,
  statLines,
} from "./diff-view.fixtures";
import * as variants from "./diff-view.variants";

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
  vi.unstubAllGlobals();
});

const NAME = "Diff of policy v7 and v8";
const root = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="diff-view"]')!;
const lineRows = (c: HTMLElement) => [
  ...c.querySelectorAll<HTMLElement>('[data-slot="diff-view-line"]'),
];

describe("V1 CC-12 to CC-14, CC-20 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the root", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <DiffView ref={ref} aria-label={NAME} lines={packageLines} />,
    );
    expect(ref.current).toBe(root(container));
  });
  it("V1 CC-13 [className] className last; style and data-* pass; data-variant and data-density mirror", () => {
    const { container } = renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        className="w-64"
        style={{ color: "red" }}
        data-probe="x"
      />,
    );
    const el = root(container);
    expect(el.className.endsWith("w-64")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el.dataset.probe).toBe("x");
    expect(el.dataset.variant).toBe("text");
    expect(el.dataset.density).toBe("compact");
  });
  it("V1 CC-20 [variant] structured mirrors data-variant", () => {
    const { container } = renderWithProviders(
      <DiffView
        variant="structured"
        aria-label="Dependency changes"
        changes={changes}
      />,
    );
    expect(root(container).dataset.variant).toBe("structured");
  });
});

describe("V2 CC-22, CC-36, CC-45 state and messages", () => {
  it("V2 CC-22 [controlled] value drives the toggle and onValueChange reports the pick", async () => {
    const onValueChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        value="split"
        onValueChange={onValueChange}
      />,
    );
    expect(screen.getByRole("radio", { name: "Split" })).toBeChecked();
    await user.click(screen.getByRole("radio", { name: "Unified" }));
    expect(onValueChange).toHaveBeenCalledWith("unified");
    // Controlled: nothing changes until the parent says so.
    expect(screen.getByRole("radio", { name: "Split" })).toBeChecked();
    rerender(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        value="unified"
        onValueChange={onValueChange}
      />,
    );
    expect(screen.getByRole("radio", { name: "Unified" })).toBeChecked();
  });
  it("V2 CC-22 [uncontrolled] defaultValue seeds and the pick sticks", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        defaultValue="unified"
        onValueChange={onValueChange}
      />,
    );
    expect(root(container).dataset.layout).toBe("unified");
    await user.click(screen.getByRole("radio", { name: "Split" }));
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(root(container).dataset.layout).toBe("split");
  });
  it("V2 CC-36 [messages] every visible string is overridable", () => {
    renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={longRunLines}
        messages={{
          splitLabel: "Zwei",
          unifiedLabel: "Eins",
          showUnchanged: (n) => `Mehr ${n}`,
        }}
      />,
    );
    expect(screen.getByRole("radio", { name: "Zwei" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Eins" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Mehr 20" })).toBeInTheDocument();
  });
  it("V2 CC-45 [console] a render logs no error", () => {
    renderWithProviders(<DiffView aria-label={NAME} lines={packageLines} />);
    expect(errors).not.toHaveBeenCalled();
  });
});

describe("V3 DIF-01 sign column and hidden prefix", () => {
  it("V3 DIF-01 [unit] every changed row has a literal sign and a hidden Added or Removed", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    const rows = lineRows(container);
    const changed = rows.filter((r) => r.dataset.kind !== "context");
    expect(changed.length).toBe(6);
    for (const row of changed) {
      const sign = row.dataset.kind === "add" ? "+" : "-";
      const word = row.dataset.kind === "add" ? "Added" : "Removed";
      expect(within(row).getByText(sign)).toHaveAttribute(
        "aria-hidden",
        "true",
      );
      expect(within(row).getByText(word)).toHaveClass("sr-only");
    }
    const context = rows.find((r) => r.dataset.kind === "context")!;
    expect(within(context).queryByText("Added")).toBeNull();
    expect(within(context).queryByText("Removed")).toBeNull();
  });
  it("V3 DIF-01 [unit] the changed words are ins and del elements", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    expect(container.querySelector("ins")?.textContent).toBe("22");
    expect(container.querySelector("del")?.textContent).toBe("21");
  });
  it("V3 DIF-01 [axe] no violations in split and unified", async () => {
    const { container, user } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getByRole("radio", { name: "Unified" }));
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V4 DIF-02 two gutters", () => {
  const nums = (row: HTMLElement) =>
    [...row.querySelectorAll('[data-slot="diff-view-gutter"]')].map(
      (g) => g.textContent,
    );
  it("V4 DIF-02 [unit] split shows the old number left and the new number right", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    const rows = lineRows(container);
    expect(nums(rows[0]!)).toEqual(["1", "1"]);
    expect(nums(rows[1]!)).toEqual(["2", ""]);
    expect(nums(rows[2]!)).toEqual(["", "2"]);
  });
  it("V4 DIF-02 [unit] unified keeps both gutters, in order old then new", () => {
    const { container } = renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        defaultValue="unified"
      />,
    );
    const rows = lineRows(container);
    expect(nums(rows[1]!)).toEqual(["2", ""]);
    expect(nums(rows[2]!)).toEqual(["", "2"]);
    expect(rows[1]!.querySelectorAll("td").length).toBe(4);
  });
  it("V4 DIF-02 [unit] gutters are not selectable and not in the accessibility tree", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    const g = container.querySelector('[data-slot="diff-view-gutter"]')!;
    expect(g).toHaveAttribute("aria-hidden", "true");
    expect(g.className).toContain("select-none");
    expect(variants.gutterClass).toContain("select-none");
  });
});

describe("selected row forced-colors mark", () => {
  it("V4 DIF-02 [unit] a selected gutter carries a Highlight outline in forced colors", () => {
    expect(variants.selectedGutterClass).toContain(
      "forced-colors:[outline:2px_solid_Highlight]",
    );
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} selected={["d4"]} />,
    );
    const row = container.querySelector("[data-selected]")!;
    expect(row.querySelector("td")!.className).toContain(
      "forced-colors:[outline",
    );
  });
});

describe("V5 DIF-03 diff tokens only", () => {
  it("V5 DIF-03 [lint] no class in the component names a verdict token", () => {
    const all = (Object.values(variants) as unknown[])
      .filter((v): v is string => typeof v === "string")
      .join(" ");
    expect(all).not.toMatch(/verdict/);
    expect(all).toContain("bg-diff-add-bg");
    expect(all).toContain("bg-diff-remove-bg");
    expect(all).toContain("bg-diff-add-word");
    expect(all).toContain("bg-diff-remove-word");
  });
});

describe("V6 DIF-04 hunk header", () => {
  const range: readonly DiffLine[] = [
    {
      id: "1",
      kind: "context",
      oldNumber: 18,
      newNumber: 18,
      text: "a",
      section: "dependencies",
    },
    {
      id: "2",
      kind: "remove",
      oldNumber: 19,
      newNumber: null,
      text: "b",
    },
    {
      id: "3",
      kind: "add",
      oldNumber: null,
      newNumber: 19,
      text: "c",
    },
    {
      id: "4",
      kind: "add",
      oldNumber: null,
      newNumber: 20,
      text: "d",
    },
    { id: "5", kind: "context", oldNumber: 20, newNumber: 21, text: "e" },
  ];
  it("V6 DIF-04 [unit] the header shows the range and the section", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={range} />,
    );
    expect(
      container.querySelector('[data-slot="diff-view-hunk"]')?.textContent,
    ).toBe("@@ -18,3 +18,4 @@ dependencies");
  });
  it("V6 DIF-04 [unit] a supplied header replaces the computed one", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    expect(
      container.querySelector('[data-slot="diff-view-hunk"]')?.textContent,
    ).toBe("@@ -1,8 +1,8 @@ lodash-es");
  });
  it("V6 DIF-04 [unit] a new section after a gap starts a new hunk", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={hunkLines} context={1} />,
    );
    const heads = [
      ...container.querySelectorAll('[data-slot="diff-view-hunk"]'),
    ].map((h) => h.textContent);
    expect(heads.length).toBe(3);
    expect(heads[1]).toMatch(/ beta$/);
  });
});

describe("V7 DIF-07 context and collapse", () => {
  it("V7 DIF-07 [unit] 3 context lines around a change, the rest collapses", () => {
    const lines = longRunLines;
    const rows = buildRows(lines, 3, {});
    const shown = rows.filter((r) => r.type === "line");
    // 2 + 3 after the first change, 3 before the last change + 2.
    expect(shown.length).toBe(2 + 3 + 3 + 2);
    const folds = rows.filter((r) => r.type === "fold");
    expect(folds.length).toBe(1);
    expect(folds[0]).toMatchObject({ hidden: 194, step: 20 });
  });
  it("V7 DIF-07 [unit] a 200-line run collapses and each click reveals 20 lines", async () => {
    const { container, user } = renderWithProviders(
      <DiffView aria-label="Long diff" lines={longRunLines} />,
    );
    const before = lineRows(container).length;
    expect(before).toBe(10);
    expect(
      screen.getByRole("button", { name: "Show 20 unchanged lines" }),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Show 20 unchanged lines" }),
    );
    expect(lineRows(container).length).toBe(before + 20);
    await user.click(
      screen.getByRole("button", { name: "Show 20 unchanged lines" }),
    );
    expect(lineRows(container).length).toBe(before + 40);
  });
  it("V7 DIF-07 [unit] the last click reveals what is left and the fold goes", async () => {
    const lines = [
      ...longRunLines.slice(0, 2),
      ...longRunLines.slice(2, 2 + 12),
      ...longRunLines.slice(-2),
    ];
    const { container, user } = renderWithProviders(
      <DiffView aria-label="Short" lines={lines} />,
    );
    // 12 unchanged: 3 + 3 shown, 6 hidden.
    await user.click(
      screen.getByRole("button", { name: "Show 6 unchanged lines" }),
    );
    expect(screen.queryByRole("button", { name: /unchanged/ })).toBeNull();
    expect(lineRows(container).length).toBe(4 + 12);
  });
  it("V7 DIF-07 [unit] a run that would hide one line is shown, not folded", () => {
    const rows = buildRows(
      [
        ...longRunLines.slice(0, 2),
        ...longRunLines.slice(2, 2 + 7),
        ...longRunLines.slice(-2),
      ],
      3,
      {},
    );
    expect(rows.some((r) => r.type === "fold")).toBe(false);
  });
});

describe("V8 DIF-08 inherited comparison", () => {
  it("V8 DIF-08 [unit] labels both sides", () => {
    renderWithProviders(
      <DiffView
        aria-label="Effective settings"
        comparison="inherited"
        lines={packageLines}
      />,
    );
    expect(screen.getByText("Inherited from organization")).toBeInTheDocument();
    expect(screen.getByText("Set for tenant")).toBeInTheDocument();
  });
  it("V8 DIF-08 [unit] version labels show for a version comparison", () => {
    renderWithProviders(
      <DiffView
        aria-label={NAME}
        lines={packageLines}
        oldLabel="4.17.21"
        newLabel="4.17.22"
      />,
    );
    expect(screen.getByText("4.17.21")).toBeInTheDocument();
    expect(screen.getByText("4.17.22")).toBeInTheDocument();
  });
});

describe("V9 DIF-10 diffstat", () => {
  it("V9 DIF-10 [unit] hidden at 20 lines, shown at 21 with +12 -4", () => {
    const first = renderWithProviders(
      <DiffView aria-label="20" lines={statLines(20)} />,
    );
    expect(
      first.container.querySelector('[data-slot="diff-view-stat"]'),
    ).toBeNull();
    first.unmount();
    renderWithProviders(<DiffView aria-label="21" lines={statLines(21)} />);
    expect(screen.getByText("+12 -4")).toBeInTheDocument();
  });
  it("V9 DIF-10 [unit] stat=always and never override the count", () => {
    const a = renderWithProviders(
      <DiffView aria-label="a" lines={statLines(16)} stat="always" />,
    );
    expect(screen.getByText("+12 -4")).toBeInTheDocument();
    a.unmount();
    const n = renderWithProviders(
      <DiffView aria-label="n" lines={statLines(40)} stat="never" />,
    );
    expect(
      n.container.querySelector('[data-slot="diff-view-stat"]'),
    ).toBeNull();
  });
  it("V9 DIF-10 [unit] squares differ by fill: 3 and 3 gives 2 added, 2 removed, 1 unchanged", () => {
    expect(squares(3, 3)).toEqual(["a", "a", "r", "r", "n"]);
    expect(squares(1, 1)).toEqual(["a", "r", "n", "n", "n"]);
    expect(squares(5, 0)).toEqual(["a", "a", "a", "a", "a"]);
    expect(squares(100, 1)).toEqual(["a", "a", "a", "a", "r"]);
  });
});

describe("V10 CC-43 status", () => {
  it("V10 CC-43 [unit] loading is a skeleton with no table", () => {
    const { container } = renderWithProviders(
      <DiffView aria-label="x" status="loading" lines={[]} />,
    );
    expect(root(container)).toHaveAttribute("data-loading");
    expect(
      container.querySelector('[data-slot="diff-view-region"]'),
    ).toHaveAttribute("aria-busy", "true");
    expect(container.querySelectorAll('[data-slot="skeleton"]').length).toBe(
      12,
    );
    expect(screen.queryByRole("table")).toBeNull();
  });
  it("V10 CC-43 [unit] identical sides show one no-differences line", () => {
    renderWithProviders(
      <DiffView
        aria-label="x"
        lines={identicalLines}
        oldLabel="4.17.21"
        newLabel="4.17.22"
      />,
    );
    expect(
      screen.getByText("No differences between 4.17.21 and 4.17.22"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });
  it("V10 CC-43 [unit] error shows the message and Retry calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <DiffView
        aria-label="x"
        status="error"
        lines={[]}
        error={{ message: "Could not load the diff.", onRetry }}
      />,
    );
    expect(screen.getByText("Could not load the diff.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
  it("V10 CC-43 [unit] structured rows say updated, added and removed", () => {
    renderWithProviders(
      <DiffView
        variant="structured"
        aria-label="x"
        changes={[
          ...changes,
          {
            id: "4",
            name: "old",
            from: "1.0.0",
            to: null,
            added: 0,
            removed: 3,
          },
        ]}
      />,
    );
    expect(screen.getByText("2.6.2 to 2.6.3")).toBeInTheDocument();
    expect(screen.getByText("added, 2.1.3")).toBeInTheDocument();
    expect(screen.getByText("removed, 1.0.0")).toBeInTheDocument();
  });
});

describe("V11 part 12 keyboard", () => {
  it("V11 part 12 [keyboard] n and p move focus between hunks", async () => {
    const { user } = renderWithProviders(
      <DiffView aria-label="x" lines={hunkLines} context={1} />,
    );
    const region = screen.getByRole("region", { name: "x" });
    region.focus();
    const starts = () => [
      ...region.querySelectorAll<HTMLElement>("[data-hunk]"),
    ];
    expect(starts().length).toBe(3);
    await user.keyboard("n");
    expect(document.activeElement).toBe(starts()[0]);
    await user.keyboard("n");
    expect(document.activeElement).toBe(starts()[1]);
    await user.keyboard("n");
    await user.keyboard("n");
    expect(document.activeElement).toBe(starts()[2]);
    await user.keyboard("p");
    expect(document.activeElement).toBe(starts()[1]);
    await user.keyboard("p");
    await user.keyboard("p");
    expect(document.activeElement).toBe(starts()[0]);
  });
  it("V11 part 12 [keyboard] Tab reaches the region then each Show button, Enter reveals", async () => {
    const { user } = renderWithProviders(
      <DiffView aria-label="x" lines={longRunLines} />,
    );
    await user.tab(); // Split or Unified radio group
    await user.tab();
    while (document.activeElement?.getAttribute("role") !== "region")
      await user.tab();
    await user.tab();
    const show = screen.getByRole("button", {
      name: "Show 20 unchanged lines",
    });
    expect(document.activeElement).toBe(show);
    await user.keyboard("{Enter}");
    expect(
      screen.getByRole("button", { name: "Show 20 unchanged lines" }),
    ).toBeInTheDocument();
    await user.keyboard(" ");
    expect(screen.getAllByRole("button", { name: /unchanged/ }).length).toBe(1);
  });
  it("V11 part 12 [keyboard] modified n is left alone", async () => {
    const { user } = renderWithProviders(
      <DiffView aria-label="x" lines={hunkLines} context={1} />,
    );
    const region = screen.getByRole("region", { name: "x" });
    region.focus();
    await user.keyboard("{Control>}n{/Control}");
    expect(document.activeElement).toBe(region);
  });
});

describe("V12 DIF-05 region", () => {
  it("V12 DIF-05 [axe] the region has a name and tabindex 0", async () => {
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    const region = screen.getByRole("region", { name: NAME });
    expect(region).toHaveAttribute("tabindex", "0");
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V12 DIF-05 [unit] aria-labelledby names the region", () => {
    renderWithProviders(
      <>
        <h2 id="h">Policy diff</h2>
        <DiffView aria-labelledby="h" lines={packageLines} />
      </>,
    );
    expect(
      screen.getByRole("region", { name: "Policy diff" }),
    ).toBeInTheDocument();
  });
});

describe("DIF-06 tier", () => {
  it("DIF-06 [unit] under 720 the layout is unified, Split is disabled and the preference is kept", () => {
    const ro = mockResizeObserver();
    const { container } = renderWithProviders(
      <DiffView aria-label={NAME} lines={packageLines} />,
    );
    const el = root(container);
    expect(el.dataset.layout).toBe("split");
    ro.fire(el, { width: 719 });
    expect(el.dataset.layout).toBe("unified");
    expect(screen.getByRole("radio", { name: "Split" })).toBeDisabled();
    expect(lineRows(container)[0]!.querySelectorAll("td").length).toBe(4);
    ro.fire(el, { width: 720 });
    expect(el.dataset.layout).toBe("split");
    expect(screen.getByRole("radio", { name: "Split" })).not.toBeDisabled();
    ro.restore();
  });
});

describe("messages", () => {
  it("the default copy matches the contract", () => {
    const { result } = renderHook(() => useDiffViewMessages(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <AppProviders>{children}</AppProviders>
      ),
    });
    expect(result.current.showUnchanged(20)).toBe("Show 20 unchanged lines");
    expect(result.current.showUnchanged(1)).toBe("Show 1 unchanged line");
    expect(result.current.diffstat(12, 4)).toBe("+12 -4");
    expect(result.current.inheritedLabel).toBe("Inherited from organization");
    expect(result.current.overrideLabel).toBe("Set for tenant");
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <DiffView
          aria-label="x"
          comparison="inherited"
          lines={packageLines}
          stat="always"
        />
        <DiffView
          aria-label="y"
          lines={identicalLines}
          oldLabel="4.17.21"
          newLabel="4.17.22"
        />
        <DiffView
          aria-label="z"
          status="error"
          lines={[]}
          error={{ message: "Could not load the diff.", onRetry: () => {} }}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(
      untranslatedText(container, {
        allow: [
          "x",
          "y",
          "z",
          "Could not load the diff.",
          // Fixture file contents, shown verbatim.
          /^\s*[{}"@]|^@@|^\s*"?[A-Za-z]+"?:/,
          "Error:",
        ],
      }),
    ).toEqual([]);
  });
});
