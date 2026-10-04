import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { qualifierHelp, usePackageQualifiers } from "./search-query";

function Qualifiers() {
  const qualifiers = usePackageQualifiers();
  const help = qualifierHelp();
  return (
    <div data-testid="search-query">
      <ul>
        {qualifiers.map((q) => (
          <li key={q.key}>{q.label}</li>
        ))}
      </ul>
      <ul>
        {help.map((h) => (
          <li key={h.key}>{h.description}</li>
        ))}
      </ul>
    </div>
  );
}

describe("search qualifier copy under the pseudo-locale", () => {
  it("translates the qualifier labels and hints", async () => {
    const { container } = renderWithProviders(<Qualifiers />, {
      locale: "en-XA",
    });
    await screen.findByTestId("search-query");
    expect(untranslatedText(container, { allow: [/^SHA(-\d+)?$/] })).toEqual(
      [],
    );
  });
});
