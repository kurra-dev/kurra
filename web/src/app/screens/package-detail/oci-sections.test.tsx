import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type { OCIManifestEntry } from "../../lib/types-package-detail";
import { LayersSection } from "./oci-sections";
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

  it("says a layer is not checked until the image is, then that its advisories are the whole image's", () => {
    const first = renderWithProviders(<LayersSection m={model({})} />);
    expect(screen.getAllByText("Not checked")).toHaveLength(2);
    first.unmount();
    renderWithProviders(
      <LayersSection
        m={model({
          artifact: {
            data: { vulnerabilities: { status: "checked" } },
          } as unknown as PackageDetailModel["artifact"],
        })}
      />,
    );
    expect(screen.queryByText("Not checked")).toBeNull();
    expect(screen.getAllByText("Whole image only")).toHaveLength(2);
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
