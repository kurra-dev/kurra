import { screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { AppLink } from "./links";
import { buildSections } from "./nav";
import { AppCommandPalette } from "./palette";

vi.mock("./navigate", () => ({
  isAppHref: () => false,
  useNavigateToHref: () => () => {},
}));

const access = {
  permissions: [
    "governance:read",
    "org_memberships:write",
    "org_tenants:read",
    "users:read",
  ],
};

describe("application frame under the pseudo-locale", () => {
  it("the command palette destinations, sections and keywords come from the catalog", async () => {
    renderWithProviders(
      <AppCommandPalette
        open
        onOpenChange={() => {}}
        access={access}
        tenantName="platform-team"
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("combobox");
    // The key names and the tenant name are not this owner's copy.
    expect(
      untranslatedText(document.body, {
        allow: ["Up", "Down", "Enter", "platform-team"],
      }),
    ).toEqual([]);
  });

  it("menu labels and the locked mark come from the catalog", async () => {
    const { container } = renderWithProviders(
      <AppLink
        href="/dashboard/registry/access"
        locked={{ label: "Registry access", reason: "Requires Enterprise." }}
      >
        Registry access
      </AppLink>,
      { locale: "en-XA" },
    );
    await screen.findByRole("link");
    // The label and reason are passed in from the menu, which resolves them with the same catalog.
    expect(
      untranslatedText(container, {
        allow: ["Registry access", "Requires Enterprise."],
      }),
    ).toEqual([]);
    const sections = buildSections(access, {});
    expect(
      sections.flatMap((s) => [s.label, ...s.items.map((i) => i.label)]),
    ).not.toContain("Registry access");
  });
});
