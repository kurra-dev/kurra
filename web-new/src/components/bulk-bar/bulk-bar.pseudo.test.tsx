import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { BulkBar, type BulkAction } from "./index";

const noop = () => undefined;

const actions: BulkAction[] = [
  {
    id: "allow",
    label: "ÅĺĺÖŵ",
    showCount: true,
    kind: "reversible",
    onSelect: noop,
  },
];

describe("bulk bar under the pseudo-locale", () => {
  it("renders the count, clear link and overflow menu from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <BulkBar
        selection={{ mode: "rows", count: 12 }}
        loadedCount={12}
        actions={actions as unknown as [BulkAction]}
        overflow={[
          { id: "x", label: "Ëxþöŕť", kind: "reversible", onSelect: vi.fn() },
        ]}
        onClear={noop}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("toolbar");
    expect(untranslatedText(container)).toEqual([]);

    await user.click(screen.getAllByRole("button").at(-1) as HTMLElement);
    expect(untranslatedText(document.body)).toEqual([]);
  });

  it("renders the all matching state from the catalog", async () => {
    const { container } = renderWithProviders(
      <BulkBar
        selection={{ mode: "all-matching", matchingTotal: 1204 }}
        loadedCount={25}
        actions={actions as unknown as [BulkAction]}
        onClear={noop}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("toolbar");
    expect(untranslatedText(container)).toEqual([]);
  });
});
