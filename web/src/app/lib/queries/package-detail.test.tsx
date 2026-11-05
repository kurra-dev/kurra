import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  artifactKey,
  detailApi,
  overridesKey,
  useSetGovernanceOverride,
} from "./package-detail";

afterEach(() => vi.unstubAllGlobals());

// The pane names a hosted package by its catalog id; the API is asked for the ecosystem and hosted=true, and a
// mirror's package without hosted.
describe("a package's ecosystem on the artifacts API", () => {
  const stub = () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ data: [], meta: {} }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
    return () =>
      new URL(
        (fetchMock.mock.calls.at(-1) as unknown as [string])[0],
        "https://kurra.test",
      ).searchParams;
  };

  it("asks for a hosted package's versions, lookup and download with hosted=true", async () => {
    const lastParams = stub();
    await detailApi.versions("t1", { ecosystem: "npm-published", name: "x" });
    expect(Object.fromEntries(lastParams())).toEqual({
      ecosystem: "npm",
      hosted: "true",
      name: "x",
    });
    await detailApi.lookup("t1", {
      ecosystem: "maven-published",
      name: "g:a",
      version: "1",
      path: "g/a/1/a-1.jar",
      storage_key: "k",
    });
    expect(Object.fromEntries(lastParams())).toEqual({
      ecosystem: "maven",
      hosted: "true",
      name: "g:a",
      version: "1",
      path: "g/a/1/a-1.jar",
      storage_key: "k",
    });
    await detailApi.download("t1", {
      ecosystem: "pypi-published",
      name: "x",
      path: "x-1.whl",
    });
    expect(Object.fromEntries(lastParams())).toEqual({
      ecosystem: "pypi",
      hosted: "true",
      name: "x",
      path: "x-1.whl",
    });
  });

  it("leaves hosted off for a mirror's package", async () => {
    const lastParams = stub();
    await detailApi.versions("t1", { ecosystem: "npm", name: "x" });
    expect(lastParams().get("hosted")).toBeNull();
    expect(lastParams().get("ecosystem")).toBe("npm");
    await detailApi.lookup("t1", { ecosystem: "npm", name: "x", path: "x.tgz" });
    expect(lastParams().get("hosted")).toBeNull();
  });
});

// Governance, OCI image and SBOM requests name a hosted package the same way the artifacts API does.
describe("a hosted package on the governance, OCI image and SBOM endpoints", () => {
  const stub = () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ data: [] }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const last = () =>
      fetchMock.mock.calls.at(-1) as unknown as [string, RequestInit];
    return {
      params: () => new URL(last()[0], "https://kurra.test").searchParams,
      path: () => new URL(last()[0], "https://kurra.test").pathname,
      body: () => JSON.parse(last()[1].body as string) as unknown,
    };
  };
  const digest = "sha256:" + "a".repeat(64);

  it("sends ecosystem=docker&hosted=true for each, from the pane's id", async () => {
    const s = stub();
    const pkg = { ecosystem: "docker-published", name: "acme/app" };
    const identity = { ecosystem: "docker", hosted: "true", name: "acme/app" };
    const calls: [string, () => Promise<unknown>, Record<string, string>][] = [
      ["/oci-images/tags", () => detailApi.ociTags("t1", pkg), {}],
      ["/oci-images/manifest", () => detailApi.ociManifest("t1", { ...pkg, digest }), { digest }],
      ["/oci-images/history", () => detailApi.ociHistory("t1", { ...pkg, config_digest: digest }), { config_digest: digest }],
      ["/oci-images/chart-metadata", () => detailApi.ociChartMetadata("t1", { ...pkg, config_digest: digest }), { config_digest: digest }],
      ["/sbom", () => detailApi.sbomStatus("t1", { ...pkg, digest }), { digest }],
      ["/sbom/download", () => detailApi.sbomDownload("t1", { ...pkg, digest }), { digest }],
      ["/sbom/retry", () => detailApi.sbomRetry("t1", { ...pkg, digest }), { digest }],
      ["/artifacts/governance", () => detailApi.clearGovernance("t1", { ...pkg, version: "1" }), { version: "1" }],
    ];
    for (const [suffix, call, rest] of calls) {
      await call();
      expect(s.path()).toBe(`/api/v1/tenants/t1${suffix}`);
      expect(Object.fromEntries(s.params())).toEqual({ ...identity, ...rest });
    }
  });

  it("sets an override with ecosystem and hosted: true in the body, from the pane's id or a plain ecosystem", async () => {
    const s = stub();
    await detailApi.setGovernance("t1", {
      ecosystem: "npm-published",
      name: "x",
      decision: "block",
      reason: "r",
    });
    expect(s.body()).toEqual({
      ecosystem: "npm",
      hosted: true,
      name: "x",
      decision: "block",
      reason: "r",
    });
    await detailApi.setGovernance("t1", {
      ecosystem: "npm",
      hosted: true,
      name: "x",
      decision: "allow",
      scope: "all",
    });
    expect(s.body()).toMatchObject({ ecosystem: "npm", hosted: true });
    await detailApi.clearGovernance("t1", { ecosystem: "npm", hosted: true, name: "x" });
    expect(Object.fromEntries(s.params())).toEqual({ ecosystem: "npm", hosted: "true", name: "x" });
  });

  it("leaves hosted off for a mirror's package", async () => {
    const s = stub();
    await detailApi.setGovernance("t1", {
      ecosystem: "npm",
      hosted: false,
      name: "x",
      decision: "block",
    });
    expect(s.body()).not.toHaveProperty("hosted");
    await detailApi.clearGovernance("t1", { ecosystem: "npm", hosted: false, name: "x" });
    expect(s.params().has("hosted")).toBe(false);
    await detailApi.sbomStatus("t1", { ecosystem: "docker", name: "nginx", digest });
    expect(s.params().has("hosted")).toBe(false);
    expect(s.params().get("ecosystem")).toBe("docker");
  });
});

describe("governance mutations", () => {
  it("invalidate every open artifact and the overrides list", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(JSON.stringify({}), {
          status: 201,
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    const client = new QueryClient();
    const spy = vi.spyOn(client, "invalidateQueries");
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useSetGovernanceOverride("t1"), { wrapper });
    result.current.mutate({ ecosystem: "npm", name: "x", decision: "block" });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const keys = spy.mock.calls.map((c) => c[0]?.queryKey);
    // The prefix web/ uses, so the artifact query key matches it.
    expect(keys).toContainEqual(["artifact", "t1"]);
    expect(keys).toContainEqual(overridesKey("t1"));
    expect(artifactKey("t1", { ecosystem: "npm", name: "x" }).slice(0, 2)).toEqual(["artifact", "t1"]);
  });

  it("sends the CSRF header and the body", async () => {
    const fetchMock = vi.fn(async () =>
      new Response("{}", { status: 201, headers: { "content-type": "application/json" } }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const client = new QueryClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useSetGovernanceOverride("t1"), { wrapper });
    result.current.mutate({ ecosystem: "npm", name: "x", version: "1", decision: "block", reason: "r" });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/tenants/t1/artifacts/governance");
    expect((init.headers as Record<string, string>)["X-Kurra-Session"]).toBe("1");
    expect(JSON.parse(init.body as string)).toEqual({ ecosystem: "npm", name: "x", version: "1", decision: "block", reason: "r" });
  });
});
