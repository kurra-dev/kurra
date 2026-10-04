import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { parseCvss } from "./cvss";

function Cvss() {
  const parsed = parseCvss("CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:H/I:L/A:N");
  return (
    <ul data-testid="lib-copy">
      {parsed?.kind === "v3"
        ? parsed.metrics.map((m) => (
            <li key={m.key}>
              {m.label} {m.value}
            </li>
          ))
        : null}
    </ul>
  );
}

describe("shared lib copy under the pseudo-locale", () => {
  it("translates the CVSS metric names and values", async () => {
    const { container } = renderWithProviders(<Cvss />, { locale: "en-XA" });
    await screen.findByTestId("lib-copy");
    expect(untranslatedText(container)).toEqual([]);
  });
});
