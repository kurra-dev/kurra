import { QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ensureMe, leaveToSignIn } from "./guards";
import { signInUrl } from "./paths";

const me = {
  user_id: "u1",
  role: "admin",
  permissions: [],
  tenant: { id: "t1", name: "Acme", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme Org" },
};
const client = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false } } });

afterEach(() => vi.unstubAllGlobals());

describe("ensureMe", () => {
  it("returns the identity on 200", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify(me), {
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    await expect(ensureMe(client())).resolves.toEqual(me);
  });

  it("returns null on 401", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response(null, { status: 401 })),
    );
    await expect(ensureMe(client())).resolves.toBeNull();
  });

  it("returns null when the network fails", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("down")));
    await expect(ensureMe(client())).resolves.toBeNull();
  });
});

describe("sign-in hand-off", () => {
  it("builds /dashboard/?next= with the encoded app path", () => {
    expect(signInUrl("/dashboard-new/packages?q=lodash&ecosystem=npm")).toBe(
      "/dashboard/?next=%2Fdashboard-new%2Fpackages%3Fq%3Dlodash%26ecosystem%3Dnpm",
    );
  });

  it("drops an unsafe next", () => {
    expect(signInUrl("//evil.com")).toBe("/dashboard/");
  });

  it("navigates the window to it, prefixing the base path", () => {
    const loc = { href: "" };
    vi.stubGlobal("location", loc);
    leaveToSignIn("/packages?q=x");
    expect(loc.href).toBe(
      "/dashboard/?next=%2Fdashboard-new%2Fpackages%3Fq%3Dx",
    );
  });
});
