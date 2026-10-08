import { screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import {
  ForbiddenPage,
  NotFoundPage,
  ServerErrorPage,
  UnauthorizedPage,
  UnavailablePage,
} from "./pages";

vi.mock("../../layout/navigate", () => ({
  isAppHref: () => false,
  useNavigateToHref: () => () => {},
}));

// The reference is data (id, time, path), not copy.
const allow = [/^[0-9a-f]{8} \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ /];

describe("status pages under the pseudo-locale", () => {
  it.each([
    ["404", <NotFoundPage key="a" />],
    ["401", <UnauthorizedPage key="b" />],
    [
      "403 with area and permission",
      <ForbiddenPage
        key="c"
        navId="compliance.blocked"
        permission="governance:read"
      />,
    ],
    ["500", <ServerErrorPage key="d" />],
    ["503", <UnavailablePage key="e" />],
  ])("%s: every word comes from the catalog", async (_s, ui) => {
    const { container } = renderWithProviders(ui, { locale: "en-XA" });
    await screen.findByRole("heading", { level: 1 });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
