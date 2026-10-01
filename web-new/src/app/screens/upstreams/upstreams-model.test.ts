import { describe, expect, it } from "vitest";

import type { UpstreamRow } from "../../lib/types-upstreams";
import { toUpstreamRows } from "../../lib/queries/upstreams";
import {
  applyFilters,
  clientAddress,
  clientSnippet,
  credentialLabel,
  sortRows,
  validateBase,
  validateHostname,
  validateName,
  validateSlug,
  validateUpstreamHost,
} from "./upstreams-model";
import { validateUpstreamsSearch } from "./upstreams-state";

const row = (over: Partial<UpstreamRow>): UpstreamRow => ({
  id: "1",
  ecosystem: "docker",
  name: "Hub",
  address: "hub.acme.test",
  kind: "mirror",
  target: "registry-1.docker.io",
  created_at: "2026-03-01T10:00:00Z",
  ...over,
});

describe("validation mirrors the server's handlers", () => {
  it("name: required, bounded", () => {
    expect(validateName("  ")).toBe("required");
    expect(validateName("a".repeat(201))).toBe("too-long");
    expect(validateName("Docker Hub")).toBeNull();
  });
  it("hostname: the bare host, no scheme, path, port or userinfo", () => {
    expect(validateHostname("")).toBe("required");
    for (const bad of ["a b", "https://x", "x/y", "x:5000", "u@x"])
      expect(validateHostname(bad)).toBe("invalid");
    expect(validateHostname("x".repeat(254))).toBe("too-long");
    expect(validateHostname("mirror.acme.internal")).toBeNull();
  });
  it("upstream host: host or host:port", () => {
    expect(validateUpstreamHost("registry-1.docker.io")).toBeNull();
    expect(validateUpstreamHost("quay.io:443")).toBeNull();
    expect(validateUpstreamHost("[2001:db8::1]:5000")).toBeNull();
    for (const bad of [
      "https://quay.io",
      "quay.io/x",
      "quay.io:0",
      "quay.io:70000",
      "a b",
    ])
      expect(validateUpstreamHost(bad)).toBe("invalid");
  });
  it("slug: one path segment of letters, digits, - _ .", () => {
    expect(validateSlug("")).toBe("required");
    for (const bad of [".", "..", "a/b", "a b", "é"])
      expect(validateSlug(bad)).toBe("invalid");
    expect(validateSlug("a".repeat(201))).toBe("too-long");
    expect(validateSlug("epel-9_x.y")).toBeNull();
  });
  it("base: an absolute http(s) URL without credentials", () => {
    expect(validateBase("https://deb.debian.org/debian")).toBeNull();
    expect(validateBase("http://10.0.0.1/x")).toBeNull();
    for (const bad of [
      "ftp://x/y",
      "x.example.com",
      "https://u:p@x/y",
      "https://u@x/y",
      "https://",
    ])
      expect(validateBase(bad)).toBe("invalid");
    expect(validateBase("")).toBe("required");
  });
});

describe("rows", () => {
  it("normalizes each store", () => {
    expect(
      toUpstreamRows("oci", [
        {
          id: "o",
          tenant_id: "t",
          name: "Hub",
          hostname: "h",
          upstream_host: "u",
          ecosystem: "helm",
          created_at: "x",
        },
      ]),
    ).toMatchObject([
      { ecosystem: "helm", address: "h", target: "u", kind: "mirror" },
    ]);
    expect(
      toUpstreamRows("composer", [
        {
          id: "c",
          tenant_id: "t",
          name: "P",
          slug: "p",
          upstream_base: "https://example.com",
          kind: "published",
          created_at: "x",
        },
      ]),
    ).toMatchObject([
      { ecosystem: "composer", address: "p", target: "", kind: "published" },
    ]);
    expect(
      toUpstreamRows("apt", [
        {
          id: "a",
          tenant_id: "t",
          name: "D",
          slug: "d",
          upstream_base: "https://d",
          created_at: "x",
        },
      ]),
    ).toMatchObject([
      { ecosystem: "apt", kind: "mirror", target: "https://d" },
    ]);
  });

  it("filters by ecosystem and text, and sorts by name, ecosystem or date", () => {
    const rows = [
      row({
        id: "1",
        name: "beta",
        ecosystem: "helm",
        target: "ghcr.io",
        created_at: "2026-01-01T00:00:00Z",
      }),
      row({
        id: "2",
        name: "Alpha",
        ecosystem: "docker",
        target: "quay.io",
        created_at: "2026-03-01T00:00:00Z",
      }),
      row({
        id: "3",
        name: "gamma",
        ecosystem: "apt",
        address: "debian",
        target: "https://deb.debian.org/debian",
        created_at: "2026-02-01T00:00:00Z",
      }),
    ];
    expect(applyFilters(rows, { eco: "apt,helm" }).map((r) => r.id)).toEqual([
      "1",
      "3",
    ]);
    expect(applyFilters(rows, { q: "DEBIAN" }).map((r) => r.id)).toEqual(["3"]);
    expect(applyFilters(rows, { q: "quay" }).map((r) => r.id)).toEqual(["2"]);
    expect(sortRows(rows, "name", "asc").map((r) => r.name)).toEqual([
      "Alpha",
      "beta",
      "gamma",
    ]);
    expect(sortRows(rows, "created", "desc").map((r) => r.id)).toEqual([
      "2",
      "3",
      "1",
    ]);
    expect(sortRows(rows, "ecosystem", "asc").map((r) => r.ecosystem)).toEqual([
      "apt",
      "helm",
      "docker",
    ]);
  });
});

describe("client addresses and snippets", () => {
  it("hostname mirrors use the hostname, slug upstreams a path on this origin", () => {
    expect(clientAddress(row({}), "https://k.test")).toBe("hub.acme.test");
    expect(
      clientAddress(
        row({ ecosystem: "apt", address: "debian" }),
        "https://k.test",
      ),
    ).toBe("https://k.test/apt/debian/");
    expect(clientSnippet(row({}), "https://k.test").code).toContain(
      "docker pull hub.acme.test/<IMAGE>:<TAG>",
    );
    expect(
      clientSnippet(
        row({ ecosystem: "rpm", address: "epel", name: "EPEL" }),
        "https://k.test",
      ),
    ).toMatchObject({
      language: "ini",
      code: expect.stringContaining("baseurl=https://k.test/rpm/epel/"),
    });
  });
  it("labels a credential without ever carrying a secret", () => {
    expect(
      credentialLabel({
        id: "c",
        tenant_id: "t",
        ecosystem: "docker",
        scheme: "basic",
        username: "ci",
        created_at: "x",
      }),
    ).toBe("Basic, ci");
    expect(
      credentialLabel({
        id: "c",
        tenant_id: "t",
        ecosystem: "npm",
        scheme: "bearer",
        created_at: "x",
      }),
    ).toBe("Bearer");
  });
});

describe("validateUpstreamsSearch", () => {
  it("drops malformed values and a direction without a sort", () => {
    expect(
      validateUpstreamsSearch({ sort: "nope", dir: "asc", q: "", eco: "helm" }),
    ).toEqual({
      q: undefined,
      eco: "helm",
      sort: undefined,
      dir: undefined,
      ecosystem: undefined,
    });
    expect(
      validateUpstreamsSearch({ sort: "created", dir: "desc" }),
    ).toMatchObject({
      sort: "created",
      dir: "desc",
    });
  });
});
