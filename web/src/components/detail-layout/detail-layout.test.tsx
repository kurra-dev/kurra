import { createRef, useState } from "react";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import {
  DetailLayout,
  DetailLayoutBody,
  DetailLayoutHeader,
  DetailLayoutMain,
  DetailLayoutPanel,
  DetailLayoutSidebar,
  PACKAGE_DETAIL_PANEL_ORDER,
} from "./index";
import {
  detailLayoutBodyClass,
  detailLayoutSidebarClass,
} from "./detail-layout.variants";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  errors.mockRestore();
  warns.mockRestore();
});

const facts = (n = 1) => (
  <DescriptionList>
    {Array.from({ length: n }, (_, i) => (
      <DescriptionListItem key={i} term={`Term ${i}`}>
        Value {i}
      </DescriptionListItem>
    ))}
  </DescriptionList>
);

function Page({ tab = "versions" }: { tab?: string }) {
  return (
    <DetailLayout>
      <DetailLayoutHeader>
        <h1>lodash-es</h1>
      </DetailLayoutHeader>
      <DetailLayoutBody>
        <DetailLayoutMain>
          <p>panel for {tab}</p>
        </DetailLayoutMain>
        <DetailLayoutSidebar aria-label="Package details">
          <DetailLayoutPanel kind="cached-since" title="Cached since">
            {facts()}
          </DetailLayoutPanel>
          <DetailLayoutPanel kind="upstream" title="Upstream">
            {facts()}
          </DetailLayoutPanel>
        </DetailLayoutSidebar>
      </DetailLayoutBody>
    </DetailLayout>
  );
}

describe("detail-layout", () => {
  it("V1 CC-12 CC-13 forwards a ref to each part and appends className", () => {
    const refs = {
      root: createRef<HTMLDivElement>(),
      header: createRef<HTMLDivElement>(),
      body: createRef<HTMLDivElement>(),
      main: createRef<HTMLDivElement>(),
      side: createRef<HTMLElement>(),
      panel: createRef<HTMLElement>(),
    };
    renderWithProviders(
      <DetailLayout ref={refs.root} className="x-root">
        <DetailLayoutHeader ref={refs.header} className="x-h" />
        <DetailLayoutBody ref={refs.body} className="x-b">
          <DetailLayoutMain ref={refs.main} className="x-m" />
          <DetailLayoutSidebar
            ref={refs.side}
            aria-label="Details"
            className="x-s"
          >
            <DetailLayoutPanel ref={refs.panel} title="Size" className="x-p">
              {facts()}
            </DetailLayoutPanel>
          </DetailLayoutSidebar>
        </DetailLayoutBody>
      </DetailLayout>,
    );
    expect(refs.root.current).toHaveAttribute("data-slot", "detail-layout");
    expect(refs.header.current).toHaveAttribute(
      "data-slot",
      "detail-layout-header",
    );
    expect(refs.body.current).toHaveAttribute(
      "data-slot",
      "detail-layout-body",
    );
    expect(refs.main.current).toHaveAttribute(
      "data-slot",
      "detail-layout-main",
    );
    expect(refs.side.current?.tagName).toBe("ASIDE");
    expect(refs.panel.current).toHaveAttribute(
      "data-slot",
      "detail-layout-panel",
    );
    for (const [key, cls] of [
      ["root", "x-root"],
      ["header", "x-h"],
      ["body", "x-b"],
      ["main", "x-m"],
      ["side", "x-s"],
      ["panel", "x-p"],
    ] as const) {
      const el = refs[key].current!;
      expect(el.className.split(" ").at(-1)).toBe(cls);
    }
  });

  it("V2 DTL-04 [unit] keeps the tab panel in the main column and the header outside the body", () => {
    renderWithProviders(<Page />);
    const body = document.querySelector('[data-slot="detail-layout-body"]')!;
    const main = document.querySelector('[data-slot="detail-layout-main"]')!;
    expect(within(main as HTMLElement).getByText(/panel for/)).toBeVisible();
    const header = document.querySelector(
      '[data-slot="detail-layout-header"]',
    )!;
    expect(body.contains(header)).toBe(false);
    expect(header.compareDocumentPosition(body)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
  });

  it("V3 DTL-02 [unit] orders header, main, sidebar and the panels as given", () => {
    renderWithProviders(<Page />);
    const q = (s: string) => document.querySelector(s)!;
    const header = q('[data-slot="detail-layout-header"]');
    const main = q('[data-slot="detail-layout-main"]');
    const side = q('[data-slot="detail-layout-sidebar"]');
    expect(header.compareDocumentPosition(main)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(main.compareDocumentPosition(side)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    const titles = within(side as HTMLElement)
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent);
    expect(titles).toEqual(["Cached since", "Upstream"]);
  });

  it("V4 DTL-03 [unit] logs one dev warning for out-of-order kinds and none for the right order", () => {
    renderWithProviders(
      <>
        <Page />
        <DetailLayoutSidebar aria-label="A">
          <DetailLayoutPanel kind="size" title="Size">
            {facts()}
          </DetailLayoutPanel>
          <DetailLayoutPanel kind="cached-since" title="Cached since">
            {facts()}
          </DetailLayoutPanel>
        </DetailLayoutSidebar>
      </>,
    );
    expect(warns).toHaveBeenCalledTimes(1);
    expect(String(warns.mock.calls[0]?.[0])).toContain("DTL-03");
    expect(PACKAGE_DETAIL_PANEL_ORDER).toHaveLength(6);
  });

  it("V5 DTL-07 [unit] logs a dev warning for 7 panels and for 9 rows", () => {
    renderWithProviders(
      <DetailLayoutSidebar aria-label="A">
        {Array.from({ length: 7 }, (_, i) => (
          <DetailLayoutPanel key={i} title={`P${i}`}>
            {facts()}
          </DetailLayoutPanel>
        ))}
      </DetailLayoutSidebar>,
    );
    expect(
      warns.mock.calls.map((c: unknown[]) => String(c[0])).join(),
    ).toContain("at most 6 panels");
  });

  it("V5 DTL-07 [unit] logs a dev warning for 9 rows in a panel", () => {
    renderWithProviders(
      <DetailLayoutPanel title="Rows">{facts(9)}</DetailLayoutPanel>,
    );
    expect(
      warns.mock.calls.map((c: unknown[]) => String(c[0])).join(),
    ).toContain("at most 8 rows");
  });

  it("V6 DTL-08 G-44 [unit] renders an en dash for an empty value", () => {
    renderWithProviders(
      <DetailLayoutPanel title="Owner">
        <DescriptionList>
          <DescriptionListItem term="Owner">{null}</DescriptionListItem>
        </DescriptionList>
      </DetailLayoutPanel>,
    );
    expect(screen.getByText("–")).toBeInTheDocument();
  });

  it("V7 DTL-10 [unit] keeps the sidebar nodes when the tab changes", async () => {
    function Host() {
      const [tab, setTab] = useState("versions");
      return (
        <>
          <button onClick={() => setTab("advisories")}>advisories</button>
          <Page tab={tab} />
        </>
      );
    }
    renderWithProviders(<Host />);
    const side = document.querySelector('[data-slot="detail-layout-sidebar"]');
    const panel = document.querySelector('[data-slot="detail-layout-panel"]');
    await userEvent.click(screen.getByRole("button", { name: "advisories" }));
    expect(screen.getByText("panel for advisories")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="detail-layout-sidebar"]')).toBe(
      side,
    );
    expect(document.querySelector('[data-slot="detail-layout-panel"]')).toBe(
      panel,
    );
  });

  it("V8 CC-40 [axe] names the sidebar and has no violations (default and loading)", async () => {
    const { container, rerender } = renderWithProviders(<Page />);
    expect(
      screen.getByRole("complementary", { name: "Package details" }),
    ).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
    rerender(
      <DetailLayoutSidebar aria-label="Loading">
        <DetailLayoutPanel title="Size" status="loading" skeletonRows={2}>
          {facts()}
        </DetailLayoutPanel>
      </DetailLayoutSidebar>,
    );
    const panel = document.querySelector('[data-slot="detail-layout-panel"]')!;
    expect(panel).toHaveAttribute("aria-busy", "true");
    expect(panel).toHaveAttribute("data-loading");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 DTL-05 [unit] the sidebar has no sticky, overflow or max-h class", () => {
    renderWithProviders(<Page />);
    const side = document.querySelector('[data-slot="detail-layout-sidebar"]')!;
    expect(side.className).not.toMatch(/sticky|overflow|max-h/);
    expect(detailLayoutSidebarClass).not.toMatch(/sticky|overflow|max-h/);
    expect(detailLayoutSidebarClass).toContain("self-start");
    expect(detailLayoutSidebarClass).toContain("gap-4");
    expect(detailLayoutBodyClass).toContain("gap-y-4");
    expect(detailLayoutBodyClass).toContain("gap-x-6");
  });

  it("V10 CC-45 logs no console.error and warns on a second layout", () => {
    renderWithProviders(
      <>
        <Page />
        <DetailLayout />
      </>,
    );
    expect(String(warns.mock.calls.at(-1)?.[0])).toContain("one DetailLayout");
    expect(errors).not.toHaveBeenCalled();
  });

  it("V11 loading renders skeleton rows and a footer slot renders", () => {
    renderWithProviders(
      <DetailLayoutPanel
        title="Dependents"
        status="loading"
        skeletonRows={4}
        footer={<a href="#all">Show all</a>}
      >
        {facts()}
      </DetailLayoutPanel>,
    );
    expect(
      document.querySelectorAll('[data-slot="description-list-item"]'),
    ).toHaveLength(4);
    expect(screen.getByRole("link", { name: "Show all" })).toBeInTheDocument();
  });

  it("V12 the panel title is a heading of the requested level", () => {
    renderWithProviders(
      <DetailLayoutPanel title="Size" level={3}>
        {facts()}
      </DetailLayoutPanel>,
    );
    expect(
      screen.getByRole("heading", { level: 3, name: "Size" }),
    ).toBeVisible();
  });
});
