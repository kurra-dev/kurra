import { describe, expect, it, vi } from "vitest";

import { searchHref } from "./nav";
import { routeSearchKey } from "./search-focus";

function withTrigger() {
  const root = document.createElement("div");
  root.innerHTML = '<button data-shell-part="search-trigger">Search</button>';
  document.body.append(root);
  return root;
}

describe("routeSearchKey", () => {
  it("on another page, navigates to Search", () => {
    const navigate = vi.fn();
    routeSearchKey(searchHref, "governance", navigate, withTrigger());
    expect(navigate).toHaveBeenCalledWith(searchHref);
  });

  it("on Search without a page field, focuses the top-bar Search control", () => {
    const navigate = vi.fn();
    const root = withTrigger();
    routeSearchKey(searchHref, "search", navigate, root);
    expect(navigate).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(root.querySelector("button"));
  });

  it("any other target navigates as usual", () => {
    const navigate = vi.fn();
    routeSearchKey("/dashboard/registry/upstreams", "search", navigate);
    expect(navigate).toHaveBeenCalledWith("/dashboard/registry/upstreams");
  });
});
