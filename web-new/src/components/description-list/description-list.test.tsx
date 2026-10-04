import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  DescriptionList,
  DescriptionListGroup,
  DescriptionListItem,
} from "./index";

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

const typeOnly = (fn: () => unknown): void => void fn;
const dl = (c: HTMLElement) => c.querySelector("dl") as HTMLDListElement;
const DIGEST =
  "sha256:9f2c41d07a3b58e6c1f04a92d7b3e58f60c1a4d92e7b35f8a06c1d94b27e41a";

describe("DescriptionList", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the dl, className last, style merged", () => {
    const ref = createRef<HTMLDListElement>();
    const { container } = renderWithProviders(
      <DescriptionList ref={ref} className="gap-4 p-2" style={{ marginTop: 3 }}>
        <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
      </DescriptionList>,
    );
    expect(ref.current).toBe(dl(container));
    expect(ref.current?.className.split(" ").pop()).toBe("p-2");
    expect(ref.current?.className).not.toMatch(/\bpx-4\b/);
    expect(ref.current?.style.marginTop).toBe("3px");
  });

  it("V2 CC-20: data-variant and data-density mirror the props; density only when given", () => {
    const { container, rerender } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
      </DescriptionList>,
    );
    expect(dl(container)).toHaveAttribute("data-variant", "inline");
    expect(dl(container)).not.toHaveAttribute("data-density");
    rerender(
      <DescriptionList variant="grid" density="compact">
        <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
      </DescriptionList>,
    );
    expect(dl(container)).toHaveAttribute("data-variant", "grid");
    expect(dl(container)).toHaveAttribute("data-density", "compact");
  });

  it("V3 DSC-01 [axe]: dl, dt and dd link a term to its details; no axe violations in ready, loading, empty and secret", async () => {
    const { container, rerender } = renderWithProviders(
      <DescriptionList aria-label="Package facts">
        <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
        <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
      </DescriptionList>,
    );
    const terms = container.querySelectorAll("dl > div > dt");
    const details = container.querySelectorAll("dl > div > dd");
    expect(terms).toHaveLength(2);
    expect(details).toHaveLength(2);
    expect(container.querySelector("dl > div > dt")?.textContent).toBe(
      "Upstream",
    );
    expect(await axe(container)).toHaveNoViolations();
    rerender(
      <DescriptionList status="loading" aria-label="Package facts">
        <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
      </DescriptionList>,
    );
    expect(await axe(container)).toHaveNoViolations();
    rerender(
      <DescriptionList aria-label="Package facts">
        <DescriptionListItem term="Notes" />
      </DescriptionList>,
    );
    expect(await axe(container)).toHaveNoViolations();
    rerender(
      <DescriptionList aria-label="Token">
        <DescriptionListItem term="Prefix" secret={{ prefix: "kt_9f2c" }} />
      </DescriptionList>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 DSC-01 [axe]: a labelled group is an overline text row followed by its items, flat under the dl", async () => {
    const { container } = renderWithProviders(
      <DescriptionList aria-label="Package facts">
        <DescriptionListGroup label="Cache">
          <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
        </DescriptionListGroup>
        <DescriptionListGroup label="Policy">
          <DescriptionListItem term="License">MIT</DescriptionListItem>
        </DescriptionListGroup>
      </DescriptionList>,
    );
    expect(screen.queryByRole("heading", { name: "Cache" })).toBeNull();
    expect(screen.getByText("Cache")).toHaveAttribute(
      "data-slot",
      "description-list-group-label",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 DSC-02 [unit][keyboard]: mono uses the mono style; middle truncation keeps head and tail, full value on focus; copy is named and reachable", async () => {
    const { container, user } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem
          term="Digest"
          mono
          truncate="middle"
          copy={{ value: DIGEST, label: "Copy digest" }}
        >
          {DIGEST}
        </DescriptionListItem>
      </DescriptionList>,
    );
    const dd = container.querySelector("dd") as HTMLElement;
    expect(dd.className).toContain("text-mono");
    const shown = screen.getByText("sha256:9f2c41…e41a");
    expect(shown).toBeInTheDocument();
    expect(shown.textContent).toBe("sha256:9f2c41…e41a");
    expect(dd).toContainElement(shown);
    await user.tab();
    expect(shown).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(DIGEST);
    await user.tab();
    const copy = screen.getByRole("button", { name: "Copy digest" });
    expect(copy).toHaveFocus();
    expect(copy).toHaveAttribute("data-slot", "copy-control");
  });

  it("V4 DSC-02 [unit]: a short value is not truncated and takes no tab stop", () => {
    renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Version" mono truncate="middle">
          4.17.21
        </DescriptionListItem>
      </DescriptionList>,
    );
    expect(screen.getByText("4.17.21")).not.toHaveAttribute("tabindex");
  });

  it("V4 DSC-11 [unit]: the copy control sits 8px from the value (no extra margin on top of the row gap)", () => {
    renderWithProviders(
      <DescriptionList>
        <DescriptionListItem
          term="Prefix"
          mono
          copy={{ value: "kt_9f2c", label: "Copy prefix" }}
        >
          kt_9f2c
        </DescriptionListItem>
      </DescriptionList>,
    );
    const dd = document.querySelector("dd") as HTMLElement;
    expect(dd.className).toContain("gap-x-2");
    expect(
      screen.getByRole("button", { name: "Copy prefix" }).className,
    ).toContain("ms-0");
  });

  it("V5 DSC-04 [unit]: empty, null and empty string render the en dash and the sr-only message", () => {
    const { container } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Notes" />
        <DescriptionListItem term="Owner">{null}</DescriptionListItem>
        <DescriptionListItem term="Team">{""}</DescriptionListItem>
      </DescriptionList>,
    );
    const dds = container.querySelectorAll("dd");
    for (const dd of dds) {
      expect(dd.textContent).toBe("–No value");
      expect(within(dd).getByText("–")).toHaveAttribute("aria-hidden", "true");
      expect(within(dd).getByText("–").className).toContain("text-fg-subtle");
      expect(within(dd).getByText("No value").className).toContain("sr-only");
    }
  });

  it("V5 CC-36 [unit]: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Notes" />
      </DescriptionList>,
      { locale: "en-XA" },
    );
    await screen.findByText("–");
    expect(untranslatedText(container, { allow: ["Notes"] })).toEqual([]);
  });

  it("V6 DSC-06 [unit]: warns for a button or input in a value; copy and links are fine", () => {
    const first = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Docs">
          <a href="/docs">Read</a>
        </DescriptionListItem>
        <DescriptionListItem
          term="Prefix"
          copy={{ value: "kt", label: "Copy prefix" }}
        >
          kt
        </DescriptionListItem>
      </DescriptionList>,
    );
    expect(warns).not.toHaveBeenCalled();
    first.unmount();
    renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Timeout">
          60 s <button type="button">Override</button>
        </DescriptionListItem>
      </DescriptionList>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("DSC-06"));
  });

  it("V7 G-51 [unit]: inherited adds the Inherited from organization chip beside the value", () => {
    const { container } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Proxy timeout" inherited>
          60 s
        </DescriptionListItem>
        <DescriptionListItem term="Retries">3</DescriptionListItem>
      </DescriptionList>,
    );
    const dds = container.querySelectorAll("dd");
    expect(
      within(dds[0] as HTMLElement).getByText(/Inherited from organization/),
    ).toBeInTheDocument();
    expect(within(dds[1] as HTMLElement).queryByText(/Inherited/)).toBeNull();
  });

  it("V8 CC-43 [unit]: loading shows skeleton bars, sets aria-busy and data-loading, and no values", () => {
    const { container } = renderWithProviders(
      <DescriptionList status="loading">
        <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
        <DescriptionListItem
          term="Size"
          copy={{ value: "1", label: "Copy size" }}
        >
          1.4 MB
        </DescriptionListItem>
      </DescriptionList>,
    );
    expect(dl(container)).toHaveAttribute("aria-busy", "true");
    expect(dl(container)).toHaveAttribute("data-loading");
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      4,
    );
    expect(container.textContent).not.toContain("npmjs");
    expect(screen.queryByRole("button")).toBeNull();
    const widths = [
      ...container.querySelectorAll('[data-slot="skeleton"]'),
    ].map((s) => s.className);
    expect(widths[0]).toContain("w-20");
    expect(widths[1]).toContain("w-[140px]");
  });

  it("V9 DSC-08 [unit]: secret renders only the prefix in mono, marks the item, and never a copy control", () => {
    const { container } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Prefix" secret={{ prefix: "kt_9f2c" }} />
      </DescriptionList>,
    );
    const item = container.querySelector(
      '[data-slot="description-list-item"]',
    ) as HTMLElement;
    expect(item).toHaveAttribute("data-secret");
    expect(item.querySelector("dd")?.textContent).toBe("kt_9f2c");
    expect(item.querySelector("dd")?.className).toContain("text-mono");
    expect(screen.queryByRole("button")).toBeNull();
    typeOnly(() => (
      // @ts-expect-error secret and copy are mutually exclusive
      <DescriptionListItem
        term="Prefix"
        secret={{ prefix: "kt" }}
        copy={{ value: "x", label: "Copy x" }}
      />
    ));
    typeOnly(() => (
      // @ts-expect-error truncate requires mono
      <DescriptionListItem term="Digest" truncate="middle">
        x
      </DescriptionListItem>
    ));
  });

  it("V10 DSC-07 [unit]: warns above 12 rows in a group, not at 12", () => {
    const rows = (n: number) =>
      Array.from({ length: n }, (_, i) => (
        <DescriptionListItem key={i} term={`Fact ${i}`}>
          v
        </DescriptionListItem>
      ));
    const { unmount } = renderWithProviders(
      <DescriptionList>
        <DescriptionListGroup label="Facts">{rows(12)}</DescriptionListGroup>
      </DescriptionList>,
    );
    expect(warns).not.toHaveBeenCalled();
    unmount();
    renderWithProviders(
      <DescriptionList>
        <DescriptionListGroup label="Facts">{rows(13)}</DescriptionListGroup>
      </DescriptionList>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("DSC-07"));
  });

  it("V11 CC-36 CC-45: messages override the empty label; help renders below the value; no console.error", () => {
    const { container } = renderWithProviders(
      <DescriptionList messages={{ emptyValueLabel: "Sin valor" }}>
        <DescriptionListItem term="Notes" />
        <DescriptionListItem term="Timeout" help="Applies to every upstream.">
          60 s
        </DescriptionListItem>
      </DescriptionList>,
    );
    expect(screen.getByText("Sin valor")).toBeInTheDocument();
    expect(screen.getByText("Applies to every upstream.").className).toContain(
      "basis-full",
    );
    expect(container.querySelectorAll("dt")).toHaveLength(2);
    expect(errors).not.toHaveBeenCalled();
  });

  it("DSC-05 [unit]: inline stacks under 480 in comfortable only; stacked and grid keep their classes", () => {
    const { container, rerender } = renderWithProviders(
      <DescriptionList>
        <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
      </DescriptionList>,
    );
    const item = () =>
      container.querySelector(
        '[data-slot="description-list-item"]',
      ) as HTMLElement;
    expect(item().className).toContain("@max-[480px]/x-description-list");
    expect(item().className).toContain(
      "clamp(128px,var(--x-description-list-term-w),192px)",
    );
    rerender(
      <DescriptionList variant="stacked">
        <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
      </DescriptionList>,
    );
    expect(item().className).toContain("grid-cols-1");
  });
});

describe("DescriptionListGroup level", () => {
  it("DSC-01: level renders the label as a heading of that level (opt in, outside axe's dl content rule)", () => {
    renderWithProviders(
      <DescriptionList>
        <DescriptionListGroup label="Policy" level={4}>
          <DescriptionListItem term="License">MIT</DescriptionListItem>
        </DescriptionListGroup>
      </DescriptionList>,
    );
    expect(
      screen.getByRole("heading", { level: 4, name: "Policy" }),
    ).toBeInTheDocument();
  });
});
