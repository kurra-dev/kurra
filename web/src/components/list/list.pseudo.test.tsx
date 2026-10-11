import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { List, ListItem } from "./index";

// "Error:" is the alert's own prefix, which the inline alert owns.
const allow = [/^log4j-core$/, /^npmjs$/, /^Error:$/];

describe("list under the pseudo-locale", () => {
  it("renders the empty default and the hidden-details button from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <List aria-label="ƒïłťéŕś">{null}</List>
        <List aria-label="ƒïłťéŕś">
          <ListItem id="a" secondary={["ƒïŕšť", "šéçöñď", "npmjs"]}>
            log4j-core
          </ListItem>
        </List>
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("list");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the error alert action from the catalog", async () => {
    const { container } = renderWithProviders(
      <List
        aria-label="ƒïłťéŕś"
        status="error"
        error={{ message: "ƒåïłéď", onRetry: () => undefined }}
        items={[]}
        renderItem={() => null}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("button");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
