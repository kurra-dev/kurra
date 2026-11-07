import { describe, expect, it } from "vitest";

import type {
  ArtifactSummary,
  OCIManifestEntry,
} from "../../lib/types-package-detail";
import {
  displayPath,
  displayVersion,
  distinctVersions,
  duplicatedRows,
  formatBytes,
  groupKey,
  imagePlatforms,
  imageSize,
  formatInstruction,
  imageSteps,
  installCommand,
  isEcosystem,
  isHelmChartManifest,
  isMultiFileEcosystem,
  isOCIEcosystem,
  isSafeHttpUrl,
  bottleDigestOf,
  manifestDigestOf,
  mavenClassifier,
  npmVersionFromFilename,
  parsePyPIFilename,
  parseSelectionKey,
  rowVersion,
  platformLabel,
  registryLabel,
  rowKey,
  rowsForVersion,
  selectionKey,
  versionLabel,
} from "./format";

const row = (over: Partial<ArtifactSummary>): ArtifactSummary => ({
  ecosystem: "npm",
  hosted: false,
  name: "x",
  version: "",
  path: "p",
  size_bytes: 1,
  cached_at: "2026-01-01T00:00:00Z",
  last_accessed_at: "2026-01-01T00:00:00Z",
  download_count: 0,
  ...over,
});

// Regression test for the advisory-link XSS fix (security audit 2026-09-22, finding 11).
describe("isSafeHttpUrl", () => {
  it("accepts http and https", () => {
    expect(isSafeHttpUrl("https://nvd.nist.gov/vuln/detail/CVE-2024-0001")).toBe(
      true,
    );
    expect(isSafeHttpUrl("http://example.com/advisory")).toBe(true);
  });
  it("rejects javascript:, data:, file: and malformed input", () => {
    expect(isSafeHttpUrl("javascript:alert(document.cookie)")).toBe(false);
    expect(isSafeHttpUrl("data:text/html,<script>alert(1)</script>")).toBe(
      false,
    );
    expect(isSafeHttpUrl("file:///etc/passwd")).toBe(false);
    expect(isSafeHttpUrl("")).toBe(false);
    expect(isSafeHttpUrl("not a url")).toBe(false);
  });
});

describe("selection helpers", () => {
  it("round-trips a selection key, including an empty path", () => {
    expect(parseSelectionKey(selectionKey("1.0.0", "a/b"))).toEqual({
      version: "1.0.0",
      path: "a/b",
    });
    expect(parseSelectionKey(selectionKey("1.0.0", ""))).toEqual({
      version: "1.0.0",
      path: "",
    });
  });
  it("carries a storage key only when asked to", () => {
    expect(
      parseSelectionKey(selectionKey("1.0.0", "a/b", "k/with/slashes")),
    ).toEqual({ version: "1.0.0", path: "a/b", storageKey: "k/with/slashes" });
    expect(selectionKey("1.0.0", "a/b")).toBe(selectionKey("1.0.0", "a/b", ""));
  });
  it("finds rows two registries both cached, and keys only those by storage key", () => {
    const r = (path: string, storage_key: string) =>
      ({ version: "", path, storage_key }) as ArtifactSummary;
    const list = [r("x.tgz", "k1"), r("x.tgz", "k2"), r("y.tgz", "k3")];
    const dups = duplicatedRows(list);
    expect([...dups]).toEqual([selectionKey("", "x.tgz")]);
    expect(rowKey(list[0]!, dups)).toBe(selectionKey("", "x.tgz", "k1"));
    expect(rowKey(list[1]!, dups)).toBe(selectionKey("", "x.tgz", "k2"));
    expect(rowKey(list[2]!, dups)).toBe(selectionKey("", "y.tgz"));
  });
  it("names a row's registry by its upstream, else the start of its key", () => {
    const upstream = { name: "Mirror", host: "m", well_known: false };
    expect(
      registryLabel({
        upstream,
        storage_key: "abcdef012345",
      } as ArtifactSummary),
    ).toBe("Mirror");
    expect(
      registryLabel({ storage_key: "abcdef012345" } as ArtifactSummary),
    ).toBe("abcdef01");
    expect(registryLabel({} as ArtifactSummary, "Unknown")).toBe("Unknown");
  });
  it("groups by version, falling back to path when there is none", () => {
    expect(groupKey({ version: "1.2.3", path: "x" })).toBe("1.2.3");
    expect(groupKey({ version: "", path: "x.tgz" })).toBe("x.tgz");
  });
  it("keeps the first row of each group", () => {
    const list = [
      row({ version: "1", path: "a" }),
      row({ version: "1", path: "b" }),
      row({ version: "2", path: "c" }),
    ];
    expect(distinctVersions(list).map((r) => r.path)).toEqual(["a", "c"]);
    expect(rowsForVersion(list, "1").map((r) => r.path)).toEqual(["a", "b"]);
  });
  it("labels a versionless row by its platform, else its last path segment", () => {
    expect(versionLabel(row({ version: "1.0.0" }))).toBe("1.0.0");
    expect(platformLabel(row({ platform: "linux_amd64" }))).toBe("linux_amd64");
    expect(versionLabel(row({ path: "a/b/lodash-4.tgz" }))).toBe(
      "lodash-4.tgz",
    );
  });
});

describe("filename parsing", () => {
  it("reconstructs a PyPI wheel and sdist version and tag", () => {
    expect(
      parsePyPIFilename(
        "urllib3",
        "urllib3-1.26.4-py2.py3-none-any.whl",
      ),
    ).toEqual({ version: "1.26.4", type: "wheel", tag: "py2.py3-none-any" });
    expect(parsePyPIFilename("Flask-Login", "flask_login-0.6.3.tar.gz")).toEqual({
      version: "0.6.3",
      type: "sdist",
      tag: "",
    });
    expect(parsePyPIFilename("x", "x-1.0.exe").type).toBe("other");
    expect(
      parsePyPIFilename("requests", "requests-2.34.2-py3-none-any.whl.metadata"),
    ).toEqual({ version: "2.34.2", type: "other", tag: "" });
    expect(parsePyPIFilename("requests", "requests-2.31.0.tar.gz.asc").version).toBe(
      "2.31.0",
    );
  });
  it("recovers an npm version, scoped or not", () => {
    expect(npmVersionFromFilename("lodash", "lodash-4.17.21.tgz")).toBe(
      "4.17.21",
    );
    expect(npmVersionFromFilename("@types/node", "node-20.1.0.tgz")).toBe(
      "20.1.0",
    );
    expect(npmVersionFromFilename("lodash", "other.tgz")).toBe("");
  });
  it("classifies maven and go files", () => {
    expect(mavenClassifier("a/gson-2.10.1-sources.jar")).toBe("sources");
    expect(mavenClassifier("a/gson-2.10.1-javadoc.jar")).toBe("javadoc");
    expect(mavenClassifier("a/gson-2.10.1.pom")).toBe("pom");
    expect(mavenClassifier("a/gson-2.10.1.jar")).toBe("none");
  });
});

describe("ecosystem helpers", () => {
  it("name an ecosystem for a mirror and a hosted registry alike", () => {
    expect(isEcosystem("terraform", "terraform")).toBe(true);
    expect(isEcosystem("terraform-published", "terraform")).toBe(true);
    expect(isEcosystem("go-published", "terraform")).toBe(false);
    expect(isEcosystem("terraform-published", "terraform-published")).toBe(
      false,
    );
  });
  it("take terraform, maven and go as several files per version, hosted or not", () => {
    for (const id of [
      "terraform",
      "maven",
      "go",
      "terraform-published",
      "maven-published",
      "go-published",
    ]) {
      expect(isMultiFileEcosystem(id)).toBe(true);
    }
    for (const id of ["npm", "pypi-published", "docker", ""]) {
      expect(isMultiFileEcosystem(id)).toBe(false);
    }
  });
});

describe("oci helpers", () => {
  it("takes an image or chart from a mirror or a hosted registry", () => {
    for (const id of ["docker", "helm", "docker-published", "helm-published"]) {
      expect(isOCIEcosystem(id)).toBe(true);
    }
    for (const id of ["npm", "npm-published", "terraform", ""]) {
      expect(isOCIEcosystem(id)).toBe(false);
    }
  });
  it("reads the digest off a manifest path only", () => {
    expect(manifestDigestOf("manifests/sha256:abc")).toBe("sha256:abc");
    expect(manifestDigestOf("blobs/sha256:abc")).toBe("");
    expect(manifestDigestOf(undefined)).toBe("");
  });
  it("reads the digest off a bottle path only", () => {
    expect(bottleDigestOf("blobs/sha256:abc")).toBe("sha256:abc");
    expect(bottleDigestOf("manifests/sha256:abc")).toBe("");
    expect(bottleDigestOf(undefined)).toBe("");
  });
  it("sums config and layers, and is zero for an index", () => {
    const e = (role: "config" | "layer" | "manifest", size: number) => ({
      role,
      position: 0,
      digest: "d",
      media_type: "m",
      size_bytes: size,
    });
    expect(imageSize([e("config", 10), e("layer", 20), e("layer", 5)])).toBe(35);
    expect(imageSize([e("manifest", 999)])).toBe(0);
  });
  it("detects a helm chart by its config media type", () => {
    expect(
      isHelmChartManifest([
        {
          role: "config",
          position: 0,
          digest: "d",
          media_type: "application/vnd.cncf.helm.config.v1+json",
          size_bytes: 1,
        },
      ]),
    ).toBe(true);
    expect(isHelmChartManifest([])).toBe(false);
  });
  it("lists every Dockerfile step and gives the layer-producing ones their layer", () => {
    const layer = (position: number): OCIManifestEntry => ({
      role: "layer",
      position,
      size_bytes: 10 * (position + 1),
      digest: `sha256:${position}`,
      media_type: "layer",
    });
    const steps = imageSteps(
      [layer(1), layer(0)],
      [
        { empty_layer: true, created_by: "ENV A=1" },
        { empty_layer: false, created_by: "RUN a" },
        { empty_layer: false, created_by: "RUN b" },
        { empty_layer: true, created_by: "CMD x" },
      ],
    );
    expect(steps.map((s) => [s.command, s.layer?.position])).toEqual([
      ["ENV A=1", undefined],
      ["RUN a", 0],
      ["RUN b", 1],
      ["CMD x", undefined],
    ]);
  });
  it("lists the layers alone when no history was recorded", () => {
    const steps = imageSteps(
      [
        {
          role: "layer",
          position: 0,
          size_bytes: 1,
          digest: "sha256:0",
          media_type: "layer",
        },
      ],
      [],
    );
    expect(steps).toHaveLength(1);
    expect(steps[0]?.command).toBeUndefined();
  });
  it("rebuilds a RUN's lines and indents from the spaces its continuations left", () => {
    expect(
      formatInstruction(
        "RUN /bin/sh -c set -x     && groupadd nginx     && apt-get update         && apt-get install -y curl",
      ),
    ).toBe(
      [
        "RUN /bin/sh -c set -x \\",
        "    && groupadd nginx \\",
        "    && apt-get update \\",
        "        && apt-get install -y curl",
      ].join("\n"),
    );
  });
  it("leaves other instructions and ones that already have line breaks alone", () => {
    expect(formatInstruction("ENV A=1     B=2")).toBe("ENV A=1     B=2");
    expect(formatInstruction("COPY a   b /")).toBe("COPY a   b /");
    expect(formatInstruction("RUN a\n    && b")).toBe("RUN a\n    && b");
    expect(formatInstruction("RUN a  && b")).toBe("RUN a  && b");
  });
  it("leaves an index's attestations out of its platforms", () => {
    const e = (platform: string): OCIManifestEntry => ({
      role: "manifest",
      position: 0,
      size_bytes: 1,
      digest: "sha256:0",
      media_type: "m",
      platform,
    });
    expect(
      imagePlatforms([e("linux/arm64"), e("unknown/unknown")]).map(
        (p) => p.platform,
      ),
    ).toEqual(["linux/arm64"]);
  });
});

describe("display", () => {
  it("formats bytes", () => {
    expect(formatBytes(12)).toBe("12 B");
    expect(formatBytes(2048)).toBe("2.0 KB");
    expect(formatBytes(5 * 1024 * 1024)).toBe("5.0 MB");
  });
  it("strips a scheme from a path and does not double a v prefix", () => {
    expect(displayPath("https://releases.hashicorp.com/x.zip")).toBe(
      "releases.hashicorp.com/x.zip",
    );
    expect(displayVersion("v0.9.1")).toBe("v0.9.1");
    expect(displayVersion("1.2.3")).toBe("v1.2.3");
  });
  it("builds install commands per ecosystem, and none where there is no one-liner", () => {
    expect(installCommand("npm", "lodash", "4.17.21")).toBe(
      "npm install lodash@4.17.21",
    );
    expect(installCommand("pypi", "requests", "")).toBe("pip install requests");
    expect(installCommand("docker", "library/nginx", "1.27")).toBe(
      "docker pull library/nginx:1.27",
    );
    expect(installCommand("terraform", "a/b", "1")).toBeUndefined();
    expect(installCommand("maven", "a:b", "1")).toBeUndefined();
  });
});

describe("rowVersion", () => {
  it("prefers the API version (maven, go)", () => {
    expect(rowVersion("go", "golang.org/x/text", { version: "v0.3.7", path: "zip" })).toBe("v0.3.7");
    expect(rowVersion("maven", "org.a:b", { version: "1.2.3", path: "b-1.2.3.jar" })).toBe("1.2.3");
  });
  it("parses npm tarballs, scoped and plain", () => {
    expect(rowVersion("npm", "lodash", { version: "", path: "lodash/-/lodash-4.17.21.tgz" })).toBe("4.17.21");
    expect(rowVersion("npm", "@types/node", { version: "", path: "@types/node/-/node-20.1.0.tgz" })).toBe("20.1.0");
  });
  it("parses pypi wheels and sdists", () => {
    expect(rowVersion("pypi", "requests", { version: "", path: "requests-2.31.0-py3-none-any.whl" })).toBe("2.31.0");
    expect(rowVersion("pypi", "my_pkg", { version: "", path: "my-pkg-1.0.tar.gz" })).toBe("1.0");
  });
  it("is empty rather than a filename when unknowable (docker, unparseable)", () => {
    expect(rowVersion("docker", "nginx", { version: "", path: "manifests/sha256:abc" })).toBe("");
    expect(rowVersion("npm", "lodash", { version: "", path: "weird.tgz" })).toBe("");
  });
});
