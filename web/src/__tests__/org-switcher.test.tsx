import { describe, expect, it, afterEach } from "vitest";
import { screen } from "@testing-library/react";
import { vi } from "vitest";

import { OrgSwitcher } from "@/components/org-switcher";
import { renderWithProviders, mockMe } from "@/test/render";

// OrgSwitcher is Radix DropdownMenu-backed — opening it for real needs a
// real browser (jsdom has no pointer-capture support Radix's own open
// logic depends on), same posture as ActionsMenu/VersionPicker
// elsewhere in this app: verified live via Playwright, not here. This
// covers only the always-rendered trigger; OrgSwitcherOpen.dc.html's
// actual interaction (org section, cross-org tenant switching,
// "+ Create organization") is Playwright-verified against the real dev
// backend instead.
function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

describe("OrgSwitcher", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the current org/tenant as its trigger", () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(jsonResponse({ data: [] })));

    renderWithProviders(<OrgSwitcher />);

    const trigger = screen.getByRole("button", {
      name: new RegExp(`${mockMe.organization.name}.*${mockMe.tenant.name}`),
    });
    expect(trigger).toBeInTheDocument();
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
  });
});
