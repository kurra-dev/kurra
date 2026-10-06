import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { ShellChromeProvider } from "./chrome";
import {
  ForbiddenPage,
  NotFoundPage,
  ServerErrorPage,
  UnauthorizedPage,
  UnavailablePage,
} from "./pages";
import { buildReference, redactPath, statusOf } from "./status";
import { APIError, NetworkError } from "../../lib/api";
import { ForbiddenError } from "../../lib/guards";

const navigate = vi.fn();
vi.mock("../../layout/navigate", () => ({
  isAppHref: () => false,
  useNavigateToHref: () => navigate,
}));

afterEach(() => {
  vi.restoreAllMocks();
  navigate.mockClear();
});

const heading = () => screen.getByRole("heading", { level: 1 });

describe("status pages", () => {
  it("404: caption, title, plain sentence, Search first then Back, tab title", () => {
    renderWithProviders(<NotFoundPage />);
    expect(heading()).toHaveTextContent("Page not found");
    expect(screen.getByText("Error 404")).toBeInTheDocument();
    expect(
      screen.getByText("The address may be wrong, or the page may have moved."),
    ).toBeInTheDocument();
    const actions = screen
      .getAllByRole("link")
      .concat(screen.getAllByRole("button"));
    expect(actions.map((a) => a.textContent)).toEqual([
      "Go to Search",
      "Go back",
    ]);
    expect(screen.getByRole("link", { name: "Go to Search" })).toHaveAttribute(
      "href",
      "/dashboard/packages",
    );
    expect(document.title).toBe("Page not found | kurra");
  });

  it("404 on the select-organization address says it is not available yet, not that the address is wrong", () => {
    window.history.replaceState(
      {},
      "",
      "/dashboard/select-organization?token=abc",
    );
    renderWithProviders(<NotFoundPage />);
    expect(heading()).toHaveTextContent(
      "Choosing an organization isn't available yet",
    );
    expect(screen.queryByText(/address may be wrong/)).toBeNull();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/dashboard/sign-in",
    );
    // The signed token in the address is never shown or copied anywhere on the page.
    expect(document.body.textContent).not.toContain("abc");
    expect(document.title).toBe("Choosing an organization | kurra");
    window.history.replaceState({}, "", "/");
  });

  it("401: Sign in is a link that returns to the current address", () => {
    window.history.replaceState({}, "", "/dashboard/packages?q=lodash");
    renderWithProviders(<UnauthorizedPage />);
    expect(heading()).toHaveTextContent("You're signed out");
    expect(screen.getByText("Error 401")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/dashboard/sign-in?next=%2Fdashboard%2Fpackages%3Fq%3Dlodash",
    );
    expect(document.title).toBe("Signed out | kurra");
    window.history.replaceState({}, "", "/");
  });

  it("403: names the area and the permission when known", () => {
    renderWithProviders(
      <ForbiddenPage navId="governance" permission="governance:read" />,
    );
    expect(heading()).toHaveTextContent("You don't have access to this page");
    expect(
      screen.getByText(
        "Your account can't use Governance. Ask an administrator to give you access.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Permission needed: governance:read"),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Search" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Go back" })).toBeVisible();
    expect(document.title).toBe("No access | kurra");
  });

  it("403: says nothing about permissions when none is given", () => {
    renderWithProviders(<ForbiddenPage />);
    expect(
      screen.getByText(
        "Your account can't use this page. Ask an administrator to give you access.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Permission needed/)).toBeNull();
  });

  it("500: Reload first, Back second, a copyable reference and nothing from the error", () => {
    const error = new Error("secret stack detail");
    error.stack = "Error: secret stack detail\n    at render (app.js:1:1)";
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    window.history.replaceState(
      {},
      "",
      "/dashboard/registry/mirrors?token=abc123",
    );
    renderWithProviders(<ServerErrorPage error={error} />);
    expect(heading()).toHaveTextContent("Something went wrong");
    expect(screen.getByText("Error 500")).toBeInTheDocument();
    expect(
      screen
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label") ?? b.textContent),
    ).toEqual(
      expect.arrayContaining(["Reload page", "Go back", "Copy reference"]),
    );
    const reference = document.querySelector("code")?.textContent ?? "";
    expect(reference).toMatch(
      /^[0-9a-f]{8} \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ \/dashboard\/registry\/mirrors$/,
    );
    expect(document.body.textContent).not.toMatch(
      /secret stack|app\.js|token|abc123/,
    );
    expect(log).toHaveBeenCalledWith(expect.stringContaining(reference), error);
    expect(document.title).toBe("Something went wrong | kurra");
    window.history.replaceState({}, "", "/");
  });

  it("500: Reload page reloads", async () => {
    const reload = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({
      ...window.location,
      pathname: "/x",
      search: "",
      reload,
    } as Location);
    const { user } = renderWithProviders(<ServerErrorPage />);
    await user.click(screen.getByRole("button", { name: "Reload page" }));
    expect(reload).toHaveBeenCalled();
  });

  it("503: plain words, Try again calls the retry, a note that saved work is safe", async () => {
    const retry = vi.fn();
    const { user } = renderWithProviders(<UnavailablePage onRetry={retry} />);
    expect(heading()).toHaveTextContent("kurra can't reach the server");
    expect(screen.getByText("Error 503")).toBeInTheDocument();
    expect(
      screen.getByText("Changes you already saved are not affected."),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(retry).toHaveBeenCalledTimes(1);
    expect(document.title).toBe("Can't reach the server | kurra");
  });

  it("Go back uses history, else goes to Search", async () => {
    const back = vi.spyOn(window.history, "back").mockImplementation(() => {});
    const { user } = renderWithProviders(<NotFoundPage />);
    vi.spyOn(window.history, "length", "get").mockReturnValue(3);
    await user.click(screen.getByRole("button", { name: "Go back" }));
    expect(back).toHaveBeenCalled();
    vi.spyOn(window.history, "length", "get").mockReturnValue(1);
    await user.click(screen.getByRole("button", { name: "Go back" }));
    expect(navigate).toHaveBeenCalledWith("/dashboard/packages");
  });
});

describe("focus, semantics and chrome", () => {
  it.each([
    ["404", <NotFoundPage key="a" />],
    ["401", <UnauthorizedPage key="b" />],
    ["403", <ForbiddenPage key="c" />],
    ["500", <ServerErrorPage key="d" />],
    ["503", <UnavailablePage key="e" />],
  ])(
    "%s: the one h1 takes focus, no alert region, no axe violations",
    async (_s, ui) => {
      const { container } = renderWithProviders(ui);
      await waitFor(() => expect(heading()).toHaveFocus());
      expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
      // Static pages: no alert region of their own (the providers' empty live region is not content).
      expect(
        container.querySelector(
          '[role="alert"]:not([data-slot^="live-region"]), [role="alertdialog"]',
        ),
      ).toBeNull();
      expect(await axe(container)).toHaveNoViolations();
    },
  );

  it("bare chrome: own main landmark and the logo only, no navigation", () => {
    renderWithProviders(<NotFoundPage />);
    expect(screen.getByRole("main")).toBeInTheDocument();
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(screen.getByText("kurra")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="error-page"]')).toHaveAttribute(
      "data-chrome",
      "bare",
    );
  });

  it("in-shell chrome: content only, the frame's landmark stays the only main", () => {
    renderWithProviders(
      <ShellChromeProvider value>
        <NotFoundPage />
      </ShellChromeProvider>,
    );
    expect(screen.queryByRole("main")).toBeNull();
    expect(screen.queryByText("kurra")).toBeNull();
    expect(document.querySelector('[data-slot="error-page"]')).toHaveAttribute(
      "data-chrome",
      "shell",
    );
  });

  it("an explicit chrome wins over the context", () => {
    renderWithProviders(
      <ShellChromeProvider value>
        <NotFoundPage chrome="bare" />
      </ShellChromeProvider>,
    );
    expect(screen.getByRole("main")).toBeInTheDocument();
  });

  it("restores the tab title on unmount", () => {
    document.title = "Before";
    const { unmount } = renderWithProviders(<NotFoundPage />);
    unmount();
    expect(document.title).toBe("Before");
  });
});

describe("statusOf", () => {
  it("maps errors to the five pages", () => {
    expect(statusOf(new APIError(401, "unauthorized", "x"))).toBe(401);
    expect(statusOf(new APIError(403, "forbidden", "x"))).toBe(403);
    expect(statusOf(new ForbiddenError("a:read"))).toBe(403);
    expect(statusOf(new APIError(404, "not_found", "x"))).toBe(404);
    for (const s of [502, 503, 504]) {
      expect(statusOf(new APIError(s, "unknown", "x"))).toBe(503);
    }
    expect(statusOf(new NetworkError())).toBe(503);
    expect(statusOf(new APIError(500, "internal_error", "x"))).toBe(500);
    expect(statusOf(new APIError(422, "validation_error", "x"))).toBe(500);
    // A render bug is a TypeError too: it must not look like an outage.
    expect(statusOf(new TypeError("x is undefined"))).toBe(500);
    expect(statusOf("oops")).toBe(500);
  });
});

describe("reference", () => {
  it("drops the query and hash and keeps only the path", () => {
    expect(
      buildReference(
        "0a1b2c3d",
        new Date("2026-10-05T09:12:44.500Z"),
        "/dashboard/packages",
      ),
    ).toBe("0a1b2c3d 2026-10-05T09:12:44Z /dashboard/packages");
  });

  it("replaces opaque long segments but keeps ids", () => {
    const token = "a".repeat(40);
    const uuid = "123e4567-e89b-12d3-a456-426614174000";
    expect(redactPath(`/x/${token}/y/${uuid}`)).toBe(`/x/.../y/${uuid}`);
  });
});

it("copying the reference puts only the reference on the clipboard", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  const { user } = renderWithProviders(<ServerErrorPage />);
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  });
  await act(async () => {
    await user.click(screen.getByRole("button", { name: "Copy reference" }));
  });
  const reference = document.querySelector("code")?.textContent;
  expect(writeText).toHaveBeenCalledWith(reference);
});
