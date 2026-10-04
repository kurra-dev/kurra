import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import type { ArtifactUpstream } from "../../lib/types-package-detail";
import { UpstreamFact, SourceLink } from "./upstream-links";
import {
  sourcePackageUrl,
  upstreamConfigUrl,
  upstreamLabel,
} from "./upstream-source";

const wk = (host: string, name = "Registry"): ArtifactUpstream => ({
  name,
  host,
  well_known: true,
});
const custom: ArtifactUpstream = {
  id: "u1",
  name: "Corp mirror",
  host: "npm.corp.example",
  well_known: false,
};

describe("sourcePackageUrl", () => {
  it.each([
    ["npm", "left-pad", "https://www.npmjs.com/package/left-pad"],
    ["npm", "@types/node", "https://www.npmjs.com/package/@types/node"],
    ["pypi", "requests", "https://pypi.org/project/requests/"],
    [
      "maven",
      "org.apache.commons:commons-lang3",
      "https://central.sonatype.com/artifact/org.apache.commons/commons-lang3",
    ],
    ["cargo", "serde", "https://crates.io/crates/serde"],
    [
      "nuget",
      "Newtonsoft.Json",
      "https://www.nuget.org/packages/Newtonsoft.Json",
    ],
    [
      "go",
      "github.com/gin-gonic/gin",
      "https://pkg.go.dev/github.com/gin-gonic/gin",
    ],
    ["rubygems", "rails", "https://rubygems.org/gems/rails"],
    [
      "terraform",
      "hashicorp/random",
      "https://registry.terraform.io/providers/hashicorp/random",
    ],
    [
      "terraform",
      "providers/hashicorp/random",
      "https://registry.terraform.io/providers/hashicorp/random",
    ],
  ])("%s %s", (eco, name, url) => {
    expect(sourcePackageUrl(eco, name, wk("x"))).toBe(url);
  });

  it("links crates.io and Terraform to the selected version", () => {
    expect(sourcePackageUrl("cargo", "libc", wk("x"), "0.2.188")).toBe(
      "https://crates.io/crates/libc/0.2.188",
    );
    const v = (eco: string, name: string, version: string) =>
      sourcePackageUrl(eco, name, wk("x"), version);
    expect(v("npm", "@types/node", "20.1.0")).toBe(
      "https://www.npmjs.com/package/@types/node/v/20.1.0",
    );
    expect(v("pypi", "requests", "2.32.0")).toBe(
      "https://pypi.org/project/requests/2.32.0/",
    );
    expect(v("maven", "org.slf4j:slf4j-api", "2.0.13")).toBe(
      "https://central.sonatype.com/artifact/org.slf4j/slf4j-api/2.0.13",
    );
    expect(v("nuget", "Newtonsoft.Json", "13.0.3")).toBe(
      "https://www.nuget.org/packages/Newtonsoft.Json/13.0.3",
    );
    expect(v("go", "github.com/gin-gonic/gin", "v1.9.1")).toBe(
      "https://pkg.go.dev/github.com/gin-gonic/gin@v1.9.1",
    );
    expect(v("rubygems", "rails", "7.1.0")).toBe(
      "https://rubygems.org/gems/rails/versions/7.1.0",
    );
    expect(
      sourcePackageUrl(
        "terraform",
        "providers/hashicorp/random",
        wk("x"),
        "3.8.1",
      ),
    ).toBe("https://registry.terraform.io/providers/hashicorp/random/3.8.1");
  });
  it("builds Docker Hub URLs only for Docker Hub", () => {
    const hub = wk("registry-1.docker.io", "Docker Hub");
    expect(sourcePackageUrl("docker", "library/nginx", hub)).toBe(
      "https://hub.docker.com/r/library/nginx",
    );
    expect(sourcePackageUrl("docker", "nginx", hub)).toBe(
      "https://hub.docker.com/_/nginx",
    );
    expect(sourcePackageUrl("docker", "a/b", wk("ghcr.io"))).toBeUndefined();
  });
  it("has no link for an unknown ecosystem, a custom upstream or a missing upstream", () => {
    expect(sourcePackageUrl("apt", "curl", wk("x"))).toBeUndefined();
    expect(sourcePackageUrl("npm", "left-pad", custom)).toBeUndefined();
    expect(sourcePackageUrl("npm", "left-pad", undefined)).toBeUndefined();
    expect(sourcePackageUrl("maven", "no-colon", wk("x"))).toBeUndefined();
  });
});

describe("upstream config and label", () => {
  it("links any upstream with a registry id to its mirror, a built-in public registry (no id) to none", () => {
    expect(upstreamConfigUrl(custom)).toBe(
      `/dashboard-new/registry/mirrors?mirror=${custom.id}`,
    );
    // A mirror pointing at a public host is well-known and keeps its id.
    expect(upstreamConfigUrl({ ...wk("registry-1.docker.io"), id: "m9" })).toBe(
      "/dashboard-new/registry/mirrors?mirror=m9",
    );
    expect(upstreamConfigUrl({ ...custom, id: undefined })).toBeUndefined();
    expect(upstreamConfigUrl(wk("x"))).toBeUndefined();
    expect(upstreamConfigUrl(undefined)).toBeUndefined();
  });
  it("shows name and host", () => {
    expect(upstreamLabel(wk("pypi.org", "PyPI"))).toBe("PyPI (pypi.org)");
    expect(upstreamLabel(wk("x", "x"))).toBe("x");
  });
});

describe("UpstreamFact and SourceLink", () => {
  const fact = (eco: string, upstream?: ArtifactUpstream) =>
    renderWithProviders(
      <dl>
        <UpstreamFact
          ecosystem={eco}
          name="left-pad"
          upstream={upstream}
          tenantId="t1"
        />
      </dl>,
    );
  it("well-known: name and host, external link to the package page", () => {
    fact("npm", wk("registry.npmjs.org", "npm Registry"));
    const a = screen.getByRole("link", {
      name: /^npm Registry \(registry\.npmjs\.org\), package page/,
    });
    expect(a).toHaveAttribute("href", "https://www.npmjs.com/package/left-pad");
    expect(a).toHaveAttribute("target", "_blank");
    expect(a.getAttribute("rel")).toContain("noopener");
    expect(a).toHaveTextContent("npm Registry (registry.npmjs.org)");
  });
  it("custom: configured name and host, linked to its mirror", () => {
    fact("npm", custom);
    const a = screen.getByRole("link", {
      name: /^Corp mirror \(npm\.corp\.example\), open mirror/,
    });
    expect(a).toHaveAttribute(
      "href",
      `/dashboard-new/registry/mirrors?mirror=${custom.id}`,
    );
    expect(a).not.toHaveAttribute("target");
    expect(a).toHaveTextContent("Corp mirror (npm.corp.example)");
  });
  it("a mirror of a public registry: the package page and a Mirror link", () => {
    fact("docker", { ...wk("registry-1.docker.io", "Docker Hub"), id: "m9" });
    expect(
      screen.getByRole("link", {
        name: /^Docker Hub \(registry-1\.docker\.io\), package page/,
      }),
    ).toHaveAttribute("href", "https://hub.docker.com/_/left-pad");
    expect(
      screen.getByRole("link", { name: /^Mirror: Docker Hub/ }),
    ).toHaveAttribute("href", "/dashboard-new/registry/mirrors?mirror=m9");
  });
  it("missing: says so, no link", () => {
    fact("npm", undefined);
    expect(screen.getByText("Not recorded")).toBeInTheDocument();
    expect(screen.queryByRole("link")).toBeNull();
  });
  it("header link opens in a new tab and is absent without a package page", () => {
    const { unmount } = renderWithProviders(
      <SourceLink
        ecosystem="pypi"
        name="requests"
        upstream={wk("pypi.org", "PyPI")}
      />,
    );
    const a = screen.getByRole("link", { name: /^View on PyPI/ });
    expect(a).toHaveAttribute("href", "https://pypi.org/project/requests/");
    expect(a).toHaveAttribute("target", "_blank");
    unmount();
    renderWithProviders(
      <SourceLink ecosystem="apt" name="curl" upstream={wk("x")} />,
    );
    expect(screen.queryByRole("link")).toBeNull();
  });
});
