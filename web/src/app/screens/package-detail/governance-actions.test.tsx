import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import { BlockVersionDialog } from "./governance-actions";

describe("BlockVersionDialog", () => {
  const open = (ecosystem: string) =>
    renderWithProviders(
      <QueryClientProvider client={new QueryClient()}>
        <BlockVersionDialog
          tenantID="t1"
          target={{ ecosystem, name: "jq", version: "1.8.1" }}
          onClose={() => {}}
        />
      </QueryClientProvider>,
    );

  // brew installs only a formula's current version, so blocking one version can block the formula.
  it("says what blocking one version of a Homebrew formula does", async () => {
    open("homebrew");
    expect(
      await screen.findByText(/brew installs only a formula's current version/),
    ).toBeInTheDocument();
  });

  it("says nothing of the kind for another ecosystem", async () => {
    open("npm");
    await screen.findByRole("dialog");
    expect(
      document.querySelector('[data-slot="single-version-note"]'),
    ).toBeNull();
  });
});
