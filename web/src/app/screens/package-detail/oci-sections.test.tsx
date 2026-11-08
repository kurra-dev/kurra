import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type {
  AdvisoryDetail,
  OCIManifestEntry,
} from "../../lib/types-package-detail";
import { LAYER_EVENT } from "./advisory-reveal";
import { LayersSection, SbomSection } from "./oci-sections";
import type { PackageDetailModel } from "./use-package-detail";

const entry = (
  role: string,
  position: number,
  size_bytes: number,
): OCIManifestEntry => ({
  role,
  position,
  size_bytes,
  digest: `sha256:${position}${"0".repeat(63)}`,
  media_type: `application/vnd.test.${role}`,
});

const entries = [
  entry("config", 0, 500),
  entry("layer", 0, 3000),
  entry("layer", 1, 1000),
];

// ENV and CMD add no layer, so the two layers belong to the RUN steps.
const history = [
  { empty_layer: true, created_by: "ENV A=1" },
  { empty_layer: false, created_by: "RUN b" },
  { empty_layer: false, created_by: "RUN a" },
  { empty_layer: true, created_by: "CMD x" },
];

function model(over: Partial<PackageDetailModel>): PackageDetailModel {
  return {
    isHelmChart: false,
    isImageIndex: false,
    manifestEntries: entries,
    imageEntries: entries,
    imageHistory: history,
    imageLoading: false,
    artifact: { data: undefined },
    ...over,
  } as unknown as PackageDetailModel;
}

const layer0 = entries[1]!.digest;

function advisory(
  id: string,
  packages: { name: string; layer?: string }[],
  severity = "high",
): AdvisoryDetail {
  return {
    id,
    title: id,
    severity,
    url: "",
    packages: packages.map((p) => ({
      purl: `pkg:apk/alpine/${p.name}@1`,
      name: p.name,
      version: "1",
      layer: p.layer,
    })),
  } as AdvisoryDetail;
}

const checked = (advisories: AdvisoryDetail[]) =>
  model({
    artifact: {
      data: {
        vulnerabilities: {
          status: "checked",
          checked_at: "2026-01-01T00:00:00Z",
          advisories,
        },
      },
    } as unknown as PackageDetailModel["artifact"],
  });

const rowIds = (table: HTMLElement) =>
  [...table.querySelectorAll<HTMLElement>('[data-slot="table-row"]')].map(
    (r) => r.dataset.rowId,
  );

describe("LayersSection", () => {
  it("lists every Dockerfile instruction in build order, layerless ones included", () => {
    renderWithProviders(<LayersSection m={model({})} />);
    const table = screen.getByRole("table");
    expect(rowIds(table)).toEqual(["step-0", "step-1", "step-2", "step-3"]);
    expect(within(table).getByText("ENV A=1")).toBeInTheDocument();
    expect(within(table).getByText("CMD x")).toBeInTheDocument();
  });

  it("lets every column of the image table and the chart contents table be sorted", () => {
    const image = renderWithProviders(<LayersSection m={model({})} />);
    expectEveryColumnSortable(screen.getByRole("table"));
    image.unmount();
    renderWithProviders(<LayersSection m={model({ isHelmChart: true })} />);
    expectEveryColumnSortable(screen.getByRole("table"));
  });

  it("sorts by size as a number, keeps layerless steps last, and a second click reverses it", async () => {
    const user = userEvent.setup();
    renderWithProviders(<LayersSection m={model({})} />);
    const table = screen.getByRole("table");
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(rowIds(table)).toEqual(["step-2", "step-1", "step-0", "step-3"]);
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(rowIds(table)).toEqual(["step-1", "step-2", "step-0", "step-3"]);
  });

  it("says a layer is not checked until the image is, then that its advisories are the whole image's when none names a layer", () => {
    const first = renderWithProviders(<LayersSection m={model({})} />);
    expect(screen.getAllByText("Not checked")).toHaveLength(2);
    first.unmount();
    renderWithProviders(
      <LayersSection
        m={checked([
          advisory("CVE-1", [{ name: "musl" }]),
          advisory("CVE-2", []),
        ])}
      />,
    );
    expect(screen.queryByText("Not checked")).toBeNull();
    expect(screen.getAllByText("Whole image only")).toHaveLength(2);
  });

  it("counts each layer's advisories by severity, once each however many of its packages they affect, as a link to them", async () => {
    const shown = vi.fn();
    const on = (e: Event) => shown((e as CustomEvent).detail);
    window.addEventListener(LAYER_EVENT, on);
    try {
      const { user } = renderWithProviders(
        <LayersSection
          m={checked([
            advisory("CVE-1", [
              { name: "musl", layer: layer0 },
              { name: "zlib", layer: layer0 },
            ]),
            advisory("CVE-2", [{ name: "musl", layer: layer0 }], "critical"),
            advisory("CVE-3", [{ name: "other" }]),
            advisory("CVE-4", [{ name: "zlib", layer: layer0 }], "info"),
          ])}
        />,
      );
      const table = screen.getByRole("table");
      // Layer 0 is step 2's (RUN b); layer 1, step 3's, has none.
      const link = within(table).getByRole("link", {
        name: "Show the advisories for the layer of step 2: 1 critical, 1 high, 0 moderate, 0 low, 1 other",
      });
      const cells = [...link.querySelectorAll<HTMLElement>("[data-level]")];
      expect(cells.map((c) => [c.dataset.level, c.textContent])).toEqual([
        ["critical", "1"],
        ["high", "1"],
        ["moderate", "0"],
        ["low", "0"],
        ["other", "1"],
      ]);
      expect(cells[0]).toHaveAttribute("title", "Critical");
      expect(cells[0]).toHaveClass("text-severity-critical");
      expect(cells[2]).toHaveClass("text-fg-muted");
      expect(cells[4]).toHaveAttribute(
        "title",
        "Informational or unknown severity",
      );
      expect(cells[4]).toHaveClass("text-severity-info");
      expect(link).not.toHaveTextContent("+");
      expect(link).toHaveAttribute("href", "#advisories-panel");
      expect(within(table).getAllByText("None")).toHaveLength(1);
      expect(within(table).queryByText("Whole image only")).toBeNull();

      await user.click(link);
      expect(shown).toHaveBeenCalledWith({ digest: layer0, step: 2 });
    } finally {
      window.removeEventListener(LAYER_EVENT, on);
    }
  });

  it("shows a layer with no advisories as all-zero counts, named none, and not as a link", () => {
    const { container } = renderWithProviders(
      <LayersSection m={checked([])} />,
    );
    expect(screen.getAllByText("None")).toHaveLength(2);
    expect(screen.queryByRole("link")).toBeNull();
    const boxes = container.querySelectorAll('[data-slot="severity-counts"]');
    expect(boxes).toHaveLength(2);
    expect(boxes[0]).toHaveTextContent("00000");
    expect(boxes[0]!.querySelectorAll(".text-fg-muted")).toHaveLength(5);
  });

  it("lists the layers alone when the image has no recorded history", () => {
    renderWithProviders(<LayersSection m={model({ imageHistory: [] })} />);
    expect(rowIds(screen.getByRole("table"))).toEqual(["layer-0", "layer-1"]);
    // No instruction, nothing to open.
    expect(
      screen.queryByRole("button", { name: /^Show details for/ }),
    ).toBeNull();
  });

  it("gives every instruction a toggle that opens all of its text, at any width", async () => {
    const user = userEvent.setup();
    const long = `RUN set -x\n${"&& apt-get install -y package ".repeat(6)}`;
    renderWithProviders(
      <LayersSection
        m={model({
          imageHistory: [
            { empty_layer: true, created_by: "ENV A=1" },
            { empty_layer: false, created_by: long },
            { empty_layer: false, created_by: "RUN a" },
          ] as PackageDetailModel["imageHistory"],
        })}
      />,
    );
    const toggles = screen.getAllByRole("button", {
      name: /^Show details for/,
    });
    expect(toggles).toHaveLength(3);
    await user.click(toggles[1] as HTMLElement);
    const lines = [
      ...document.querySelectorAll(
        '[data-slot="table-row-detail"] [data-slot="code-block-line"]',
      ),
    ].map((l) => l.textContent);
    expect(lines).toEqual(long.split("\n"));
  });

  it("says so when the picked platform of an index was never pulled", () => {
    renderWithProviders(
      <LayersSection
        m={model({ isImageIndex: true, imageEntries: [], imageHistory: [] })}
      />,
    );
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByText(/hasn't recorded the layers/)).toBeInTheDocument();
  });

  it("shows a loading note while the picked platform loads", () => {
    renderWithProviders(
      <LayersSection
        m={model({
          isImageIndex: true,
          imageEntries: [],
          imageHistory: [],
          imageLoading: true,
        })}
      />,
    );
    expect(screen.getByText("Loading layers")).toBeInTheDocument();
  });
});

describe("SbomSection", () => {
  const filter = {
    ecosystem: "docker",
    name: "library/alpine",
    digest: "sha256:a",
  };
  const ready = (over: Partial<PackageDetailModel>) =>
    ({
      tenantID: "t1",
      entitled: () => true,
      entitlements: { isLoading: false },
      sbomStatus: {
        isLoading: false,
        data: {
          status: "ready",
          format: "CycloneDX",
          generated_at: "2026-01-01T00:00:00Z",
        },
      },
      sbomFilter: filter,
      canRetrySBOM: true,
      isHomebrew: false,
      ...over,
    }) as unknown as PackageDetailModel;
  const render = (m: PackageDetailModel) =>
    renderWithProviders(
      <QueryClientProvider client={new QueryClient()}>
        <SbomSection m={m} />
      </QueryClientProvider>,
    );

  afterEach(() => vi.unstubAllGlobals());

  it("regenerates a ready image SBOM", async () => {
    const fetch = vi.fn(
      async () =>
        new Response(JSON.stringify({ status: "pending" }), {
          status: 202,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetch);
    const { user } = render(ready({}));
    await user.click(screen.getByRole("button", { name: "Regenerate" }));
    await waitFor(() => expect(fetch).toHaveBeenCalled());
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.method).toBe("POST");
    expect(url).toContain("/tenants/t1/sbom/retry");
    expect(url).toContain("digest=sha256%3Aa");
  });

  it("offers no regeneration for a bottle's SBOM, or to someone who can't retry", () => {
    const bottle = render(ready({ isHomebrew: true }));
    expect(screen.queryByRole("button", { name: "Regenerate" })).toBeNull();
    bottle.unmount();
    render(ready({ canRetrySBOM: false }));
    expect(screen.queryByRole("button", { name: "Regenerate" })).toBeNull();
    expect(
      screen.getByRole("button", { name: "Download SBOM" }),
    ).toBeInTheDocument();
  });
});
