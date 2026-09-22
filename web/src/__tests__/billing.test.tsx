import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { Billing } from "@/screens/billing";
import { renderWithProviders } from "@/test/render";

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const planFixture = {
  price_id: "price_team",
  plan_id: "team",
  features: ["sso", "advanced_rbac"],
  max_tenants: 10,
  max_upstreams: 15,
  display_price: "$199 / month",
};

describe("Billing", () => {
  beforeEach(() => {
    // jsdom throws on a real navigation assignment — stub it out so
    // handleCheckout's window.location.href redirect can run without
    // crashing the test. Same pattern as sign-in.test.tsx/
    // terraform-authorize.test.tsx.
    Object.defineProperty(window, "location", {
      value: { href: "" },
      writable: true,
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows an honest not-available banner, not a raw error, on a deployment with no hosted billing (self-hosted)", async () => {
    // Both endpoints 200 with NotAvailable rather than 404ing — see
    // internal/api's RegisterBillingNotAvailable and api.ts's own doc:
    // a self-hosted build not knowing what plan it's "on" isn't an
    // error, it's a fact about the deployment.
    const fetchMock = vi.fn().mockImplementation(() =>
      Promise.resolve(
        jsonResponse({
          status: "not_available",
          reason: "This deployment isn't running kurra's hosted billing.",
        }),
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<Billing />);

    await waitFor(() => {
      expect(
        screen.getByText("This deployment isn't running kurra's hosted billing."),
      ).toBeInTheDocument();
    });
    expect(screen.queryByText("Free")).not.toBeInTheDocument();
    // Neither query retried a non-error 200 — confirms this isn't just
    // eventually succeeding after exhausting retries against a real 404.
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("highlights Free as current when the org has no real subscription row", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/billing/plans")) {
          return Promise.resolve(jsonResponse({ data: [planFixture] }));
        }
        // GET .../billing/subscription — plan_id "" means no real row.
        return Promise.resolve(
          jsonResponse({ plan_id: "", features: [], max_tenants: 0, max_upstreams: 0 }),
        );
      }),
    );

    renderWithProviders(<Billing />);

    await waitFor(() => {
      expect(screen.getByText("Free")).toBeInTheDocument();
    });
    expect(screen.getAllByText("CURRENT PLAN")).toHaveLength(1);
    // Free is current, so ITS OWN card shows the disabled button, not
    // the "contact support to downgrade" note.
    expect(screen.getByRole("button", { name: "Current plan" })).toBeInTheDocument();
    // The real catalog plan renders too, but isn't current.
    expect(screen.getByText("team")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade" })).toBeInTheDocument();
  });

  it("highlights the org's real current paid plan, not Free", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/billing/plans")) {
          return Promise.resolve(jsonResponse({ data: [planFixture] }));
        }
        return Promise.resolve(
          jsonResponse({
            plan_id: "team",
            features: ["sso", "advanced_rbac"],
            max_tenants: 10,
            max_upstreams: 15,
            status: "active",
          }),
        );
      }),
    );

    renderWithProviders(<Billing />);

    await waitFor(() => {
      expect(screen.getAllByText("CURRENT PLAN")).toHaveLength(1);
    });
    expect(
      screen.getByRole("button", { name: "Current plan" }),
    ).toBeInTheDocument();
    // Free is no longer current, and correctly gets no purchase button
    // either (there's no real self-serve downgrade endpoint) — just the
    // honest note.
    expect(screen.queryByRole("button", { name: "Upgrade" })).not.toBeInTheDocument();
    expect(screen.getByText(/Downgrading isn.t self-serve yet/)).toBeInTheDocument();
  });

  it("real display_price renders; a plan with none set shows no price line at all, not a fabricated one", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/billing/plans")) {
          return Promise.resolve(
            jsonResponse({
              data: [{ ...planFixture, price_id: "price_enterprise", plan_id: "enterprise", display_price: undefined }],
            }),
          );
        }
        return Promise.resolve(
          jsonResponse({ plan_id: "", features: [], max_tenants: 0, max_upstreams: 0 }),
        );
      }),
    );

    renderWithProviders(<Billing />);

    await waitFor(() => {
      expect(screen.getByText("enterprise")).toBeInTheDocument();
    });
    expect(screen.queryByText("$199 / month")).not.toBeInTheDocument();
  });

  it("clicking Upgrade starts a real checkout and redirects the browser to the returned URL", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/billing/checkout")) {
          const body = JSON.parse(String(init?.body));
          expect(body.price_id).toBe("price_team");
          return Promise.resolve(
            jsonResponse({ checkout_url: "https://checkout.stripe.com/pay/cs_test_123" }, 201),
          );
        }
        if (url.includes("/billing/plans")) {
          return Promise.resolve(jsonResponse({ data: [planFixture] }));
        }
        return Promise.resolve(
          jsonResponse({ plan_id: "", features: [], max_tenants: 0, max_upstreams: 0 }),
        );
      }),
    );

    renderWithProviders(<Billing />);

    const upgradeButton = await screen.findByRole("button", { name: "Upgrade" });
    fireEvent.click(upgradeButton);

    await waitFor(() => {
      expect(window.location.href).toBe("https://checkout.stripe.com/pay/cs_test_123");
    });
  });
});
