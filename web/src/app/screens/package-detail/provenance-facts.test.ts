import { describe, expect, it } from "vitest";

import type {
  ArtifactDetail,
  Provenance,
  RegistrySignature,
} from "../../lib/types-package-detail";
import {
  bareUrl,
  httpsHref,
  platformOf,
  provenanceOf,
  runnerOf,
  statementOf,
} from "./provenance-facts";

const PROVENANCE: Provenance = { repository: "https://github.com/o/r" };

const signature = (over: Partial<RegistrySignature>): RegistrySignature => ({
  scheme: "attestation",
  state: "verified",
  blocked: false,
  provenance: PROVENANCE,
  ...over,
});

const detail = (
  over: Pick<
    Partial<ArtifactDetail>,
    "registry_signature" | "upstream_attestation"
  >,
) => over as ArtifactDetail;

describe("provenanceOf", () => {
  it("reads a PyPI file's provenance from its registry signature, which is the attestation", () => {
    expect(provenanceOf(detail({ registry_signature: signature({}) }))).toBe(
      PROVENANCE,
    );
  });

  it("reads npm's from the build attestation beside the registry signature", () => {
    const own: Provenance = { repository: "https://github.com/npm/pkg" };
    expect(
      provenanceOf(
        detail({
          registry_signature: signature({
            scheme: "signature",
            provenance: undefined,
          }),
          upstream_attestation: signature({ provenance: own }),
        }),
      ),
    ).toBe(own);
  });

  it("shows nothing for an attestation that did not verify", () => {
    for (const state of ["invalid", "unsigned", "unverifiable"] as const) {
      expect(
        provenanceOf(detail({ registry_signature: signature({ state }) })),
      ).toBeUndefined();
    }
  });

  it("shows nothing for a check that is not an attestation, or one that names no build", () => {
    expect(
      provenanceOf(
        detail({ registry_signature: signature({ scheme: "signature" }) }),
      ),
    ).toBeUndefined();
    expect(
      provenanceOf(
        detail({ registry_signature: signature({ provenance: undefined }) }),
      ),
    ).toBeUndefined();
    expect(provenanceOf(detail({}))).toBeUndefined();
  });
});

describe("httpsHref", () => {
  it("passes an https URL through", () => {
    expect(httpsHref("https://github.com/o/r")).toBe("https://github.com/o/r");
  });

  it("refuses everything else, so a certificate field never becomes a script or plain-http link", () => {
    for (const url of [
      "javascript:alert(1)",
      "http://github.com/o/r",
      "data:text/html,x",
      "//github.com/o/r",
      "github.com/o/r",
      "",
      undefined,
    ]) {
      expect(httpsHref(url)).toBeUndefined();
    }
  });
});

describe("bareUrl", () => {
  it("drops the scheme and a trailing slash", () => {
    expect(bareUrl("https://github.com/certifi/python-certifi")).toBe(
      "github.com/certifi/python-certifi",
    );
    expect(bareUrl("https://gitlab.com/g/p/")).toBe("gitlab.com/g/p");
  });
});

describe("platformOf", () => {
  it("names the CI systems it knows and any other issuer by its host", () => {
    expect(platformOf("https://token.actions.githubusercontent.com")).toEqual({
      kind: "github_actions",
    });
    expect(platformOf("https://gitlab.com")).toEqual({ kind: "gitlab" });
    expect(platformOf("https://oidc.example.com/tenant")).toEqual({
      kind: "other",
      host: "oidc.example.com",
    });
    expect(platformOf(undefined)).toBeUndefined();
  });
});

describe("statementOf", () => {
  it("knows PyPI's publish attestation and SLSA provenance by version", () => {
    expect(
      statementOf("https://docs.pypi.org/attestations/publish/v1"),
    ).toEqual({ kind: "pypi_publish" });
    expect(statementOf("https://slsa.dev/provenance/v1")).toEqual({
      kind: "slsa",
      version: "1",
    });
    expect(statementOf("https://slsa.dev/provenance/v0.2")).toEqual({
      kind: "slsa",
      version: "0.2",
    });
  });

  it("keeps an unknown predicate type as it came", () => {
    expect(statementOf("https://example.com/predicate/v3")).toEqual({
      kind: "other",
      raw: "https://example.com/predicate/v3",
    });
    expect(statementOf(undefined)).toBeUndefined();
  });
});

describe("runnerOf", () => {
  it("knows hosted and self-hosted runners and keeps anything else", () => {
    expect(runnerOf("github-hosted")).toEqual({ kind: "github_hosted" });
    expect(runnerOf("self-hosted")).toEqual({ kind: "self_hosted" });
    expect(runnerOf("custom")).toEqual({ kind: "other", raw: "custom" });
    expect(runnerOf(undefined)).toBeUndefined();
  });
});
