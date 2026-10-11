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
  entry("layer", 1, 3000),
  entry("config", 0, 500),
  entry("layer", 2, 1000),
];

function model(over: Partial<PackageDetailModel>): PackageDetailModel {
  return {
    isHelmChart: false,
    manifestEntries: entries,
    layerHistory: new Map<number, string>([
      [1, "RUN b"],
      [2, "RUN a"],
    ]),
    expandedChild: null,
    setExpandedChild: () => undefined,
    childEntries: [],
    childManifest: { isLoading: false },
    childIsHelmChart: false,
    childLayerHistory: new Map<number, string>(),
    ...over,
  } as unknown as PackageDetailModel;
}

const rowIds = (table: HTMLElement) =>
  [...table.querySelectorAll<HTMLElement>('[data-slot="table-row"]')].map(
    (r) => r.dataset.rowId,
  );

describe("LayersSection sorting", () => {
  it("lets every column of the layer table and the chart contents table be sorted", () => {
    const layers = renderWithProviders(<LayersSection m={model({})} />);
    expectEveryColumnSortable(screen.getByRole("table"));
    layers.unmount();
    renderWithProviders(<LayersSection m={model({ isHelmChart: true })} />);
    expectEveryColumnSortable(screen.getByRole("table"));
  });

  it("sorts by size as a number, and a second click reverses it", async () => {
    const user = userEvent.setup();
    renderWithProviders(<LayersSection m={model({})} />);
    const table = screen.getByRole("table");
    expect(rowIds(table)).toEqual(["layer-1", "config-0", "layer-2"]);
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(rowIds(table)).toEqual(["config-0", "layer-2", "layer-1"]);
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(rowIds(table)).toEqual(["layer-1", "layer-2", "config-0"]);
  });

  it("sorts by the creating command and keeps rows without one last", async () => {
    const user = userEvent.setup();
    renderWithProviders(<LayersSection m={model({})} />);
    const table = screen.getByRole("table");
    await user.click(within(table).getByRole("button", { name: /Created by/ }));
    expect(rowIds(table)).toEqual(["layer-2", "layer-1", "config-0"]);
    await user.click(within(table).getByRole("button", { name: /Created by/ }));
    expect(rowIds(table)).toEqual(["layer-1", "layer-2", "config-0"]);
  });
});
