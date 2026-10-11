import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { CopyControl } from "./index";

describe("CopyControl under the pseudo-locale", () => {
  it("every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <CopyControl noun="digest" value="sha256:abc" />
        <CopyControl noun="command" value="npm i" variant="labelled" />
        <CopyControl noun="command" value="npm i" variant="labelled" showNoun />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(
      untranslatedText(container, { allow: [/^(digest|command)$/] }),
    ).toEqual([]);
  });
});
