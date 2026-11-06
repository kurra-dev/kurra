import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import { HOSTABLE, snippetTabs } from "./snippets";
import { reg } from "./registries-stub";

// The tab names resolve against the active locale.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

const origin = "https://k.test";
const ctx = (over: Parameters<typeof reg>[0]) => ({
  registry: reg(over),
  origin,
  tenantId: "t1",
});
const tab = (tabs: ReturnType<typeof snippetTabs>, id: string) =>
  tabs.find((t) => t.id === id)?.code;

describe("snippetTabs", () => {
  it("gives a hosted registry Configure, Publish and Install, a mirror no Publish", () => {
    const hosted = snippetTabs(
      ctx({ id: "h", kind: "hosted", ecosystem: "npm", slug: "acme" }),
    );
    expect(hosted.map((t) => t.id)).toEqual([
      "configure",
      "publish",
      "install",
    ]);
    const mirror = snippetTabs(
      ctx({ id: "m", ecosystem: "npm", slug: "npmjs" }),
    );
    expect(mirror.map((t) => t.id)).toEqual(["configure", "install"]);
  });

  it("covers every ecosystem a registry can host with an install tab and, hosted, a publish tab", () => {
    for (const eco of HOSTABLE) {
      const tabs = snippetTabs(
        ctx({ id: eco, kind: "hosted", ecosystem: eco, slug: "acme" }),
      );
      expect(
        tabs.map((t) => t.id),
        eco,
      ).toEqual(expect.arrayContaining(["publish", "install"]));
      for (const t of tabs)
        expect(t.code.length, `${eco} ${t.id}`).toBeGreaterThan(0);
    }
  });

  it("points npm at the registry URL with the token as _authToken", () => {
    const tabs = snippetTabs(
      ctx({ id: "h", kind: "hosted", ecosystem: "npm", slug: "acme" }),
    );
    expect(tab(tabs, "configure")).toContain(
      "registry=https://k.test/npm/acme/",
    );
    expect(tab(tabs, "configure")).toContain(
      "//k.test/npm/acme/:_authToken=<KURRA_TOKEN>",
    );
    expect(tab(tabs, "publish")).toBe("npm publish");
  });

  it("uses the hostname for Docker and OCI Helm, the path for classic Helm", () => {
    const docker = snippetTabs(
      ctx({ id: "d", kind: "hosted", ecosystem: "docker", slug: "hub" }),
    );
    expect(tab(docker, "publish")).toContain(
      "docker push hub.registry.test/<REPOSITORY>",
    );
    const oci = snippetTabs(
      ctx({
        id: "o",
        kind: "hosted",
        ecosystem: "helm",
        slug: "charts",
        addressing: "hostname",
        hostname: "charts.registry.test",
        settings: { oci: true },
      }),
    );
    expect(tab(oci, "publish")).toContain(
      "oci://charts.registry.test/<REPOSITORY>",
    );
    const classic = snippetTabs(
      ctx({ id: "c", kind: "hosted", ecosystem: "helm", slug: "charts" }),
    );
    expect(tab(classic, "configure")).toContain(
      "helm repo add charts https://k.test/helm/charts",
    );
    expect(tab(classic, "publish")).toContain(
      "https://k.test/helm/charts/api/charts",
    );
  });

  it("uploads through the admin API where the ecosystem has no push protocol", () => {
    const apt = snippetTabs(
      ctx({ id: "a1", kind: "hosted", ecosystem: "apt", slug: "corp" }),
    );
    expect(tab(apt, "publish")).toContain(
      "https://k.test/api/v1/tenants/t1/registries/a1/apt-packages",
    );
    expect(tab(apt, "publish")).toContain("-F deb=@<PACKAGE>.deb");
    const apk = snippetTabs(
      ctx({ id: "k1", kind: "hosted", ecosystem: "apk", slug: "corp" }),
    );
    expect(tab(apk, "publish")).toContain(
      "https://k.test/api/v1/tenants/t1/registries/k1/apk-packages",
    );
    expect(tab(apk, "configure")).toContain("/etc/apk/keys/<KEY_NAME>.rsa.pub");
    const go = snippetTabs(
      ctx({ id: "g1", kind: "hosted", ecosystem: "go", slug: "corp" }),
    );
    expect(tab(go, "publish")).toContain("registries/g1/go-modules");
    expect(tab(go, "configure")).toContain(
      "export GOPROXY=https://k.test/go/corp",
    );
  });

  it("replaces crates.io for a Cargo mirror and registers a registry for a hosted one", () => {
    const mirror = snippetTabs(
      ctx({ id: "m", ecosystem: "cargo", slug: "crates-io" }),
    );
    expect(tab(mirror, "configure")).toContain('replace-with = "crates-io"');
    const hosted = snippetTabs(
      ctx({ id: "h", kind: "hosted", ecosystem: "cargo", slug: "corp-reg" }),
    );
    expect(tab(hosted, "configure")).toContain("[registries.corp-reg]");
    expect(tab(hosted, "configure")).toContain(
      "CARGO_REGISTRIES_CORP_REG_TOKEN",
    );
  });

  it("points brew at a Homebrew mirror without letting it fall back to ghcr.io", () => {
    const brew = snippetTabs(
      ctx({ id: "b", ecosystem: "homebrew", slug: "corp" }),
    );
    expect(brew.map((t) => t.id)).toEqual(["configure", "install"]);
    const configure = tab(brew, "configure") ?? "";
    expect(configure).toContain(
      "export HOMEBREW_ARTIFACT_DOMAIN=https://k.test/homebrew/corp\n",
    );
    expect(configure).toContain("export HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1");
    expect(configure).toContain(
      "export HOMEBREW_DOCKER_REGISTRY_TOKEN=$KURRA_TOKEN",
    );
    expect(configure).toContain(
      "export HOMEBREW_API_DOMAIN=https://k.test/homebrew/api",
    );
    expect(tab(brew, "install")).toContain(
      '[ "$HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK" = 1 ]',
    );
    expect(tab(brew, "install")).toContain("brew install <FORMULA>");

    // Without the metadata route brew reads it from formulae.brew.sh.
    const off = snippetTabs({
      ...ctx({ id: "b", ecosystem: "homebrew", slug: "corp" }),
      homebrewMetadata: false,
    });
    expect(tab(off, "configure")).not.toContain("HOMEBREW_API_DOMAIN=");
  });

  it("never writes a literal token", () => {
    for (const eco of HOSTABLE) {
      for (const t of snippetTabs(
        ctx({ id: eco, kind: "hosted", ecosystem: eco, slug: "acme" }),
      ))
        expect(t.code, `${eco} ${t.id}`).not.toMatch(
          /kurra_[a-z]+_[A-Za-z0-9]{8}/,
        );
    }
  });
});
