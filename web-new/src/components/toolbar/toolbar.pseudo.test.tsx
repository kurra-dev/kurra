import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  ToolbarSort,
  type AppliedFilter,
} from "./index";

const noop = () => undefined;
const applied: AppliedFilter[] = Array.from({ length: 8 }, (_, i) => ({
  id: `f${i}`,
  label: `Tag: ${i}`,
  onRemove: noop,
}));

// Fixture labels the toolbar shows verbatim, and the drawer's own close button, which the drawer owns.
const allow = [/^Tag: \d$/, /^Sort by age$/, /^Export$/, /^Close$/];

function Page() {
  return (
    <Toolbar aria-label="ƒïłťéŕś" applied={applied} onClearAll={noop}>
      <ToolbarSearch placeholder="Šéàŕçĥ" query="" onQueryChange={noop} />
      {[1, 2, 3, 4, 5].map((n) => (
        <ToolbarFilter
          key={n}
          id={`f${n}`}
          priority={n}
          label={`Ƒïłťéŕ ${n}`}
          value={null}
          onValueChange={noop}
        >
          {() => <span>Ƒïłťéŕ</span>}
        </ToolbarFilter>
      ))}
      <ToolbarSort collapseTo="more">
        {() => <span>Sort by age</span>}
      </ToolbarSort>
      <ToolbarAction
        action={{ id: "export", label: "Export", onSelect: noop }}
      />
    </Toolbar>
  );
}

describe("toolbar under the pseudo-locale", () => {
  it("renders the applied chips, fold button and clear button from the catalog", async () => {
    const { container } = renderWithProviders(<Page />, { locale: "en-XA" });
    await screen.findByRole("group");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the filters panel from the catalog", async () => {
    const { user } = renderWithProviders(<Page />, { locale: "en-XA" });
    await screen.findByRole("group");
    const trigger = document.querySelector(
      '[data-slot="toolbar-filters-button"] button',
    ) as HTMLElement | null;
    expect(trigger).not.toBeNull();
    await user.click(trigger as HTMLElement);
    await screen.findByRole("dialog");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });
});
