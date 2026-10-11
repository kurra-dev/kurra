import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import type {
  ArtifactDetail,
  Provenance,
} from "../../lib/types-package-detail";
import { ProvenanceSection } from "./provenance";

const COMMIT = "f4bc676bc101fe2235846e37044e8c693d6cbaf4";

const FULL: Provenance = {
  issuer: "https://token.actions.githubusercontent.com",
  repository: "https://github.com/certifi/python-certifi",
  ref: "refs/tags/2026.07.22",
  commit: COMMIT,
  commit_url: `https://github.com/certifi/python-certifi/commit/${COMMIT}`,
  workflow: ".github/workflows/release.yml",
  workflow_url: `https://github.com/certifi/python-certifi/blob/${COMMIT}/.github/workflows/release.yml`,
  trigger: "push",
  runner: "github-hosted",
  run_url:
    "https://github.com/certifi/python-certifi/actions/runs/29888764268/attempts/1",
  predicate_type: "https://docs.pypi.org/attestations/publish/v1",
  log_index: 1234,
  log_url: "https://search.sigstore.dev/?logIndex=1234",
  signed_at: "2026-07-22T04:05:06Z",
};

const pypi = (provenance?: Provenance, state = "verified"): ArtifactDetail =>
  ({
    ecosystem: "pypi",
    name: "certifi",
    registry_signature: {
      scheme: "attestation",
      state,
      blocked: false,
      provenance,
    },
  }) as ArtifactDetail;

const section = () =>
  within(document.getElementById("provenance-panel") as HTMLElement);

describe("ProvenanceSection", () => {
  it("shows where and how a file was built: source, pipeline and the attestation", async () => {
    renderWithProviders(<ProvenanceSection artifact={pypi(FULL)} />);
    expect(
      await screen.findByRole("heading", { name: "Provenance" }),
    ).toBeInTheDocument();
    const p = section();

    for (const group of ["Source", "Build", "Attestation"]) {
      expect(p.getByText(group)).toBeInTheDocument();
    }
    expect(
      // The path wraps at its slashes, so the test DOM reads a space after each.
      p.getByRole("link", {
        name: /github\.com\/\s*certifi\/\s*python-certifi/,
      }),
    ).toHaveAttribute("href", "https://github.com/certifi/python-certifi");
    expect(p.getByText("refs/tags/2026.07.22")).toBeInTheDocument();
    expect(p.getByRole("link", { name: /f4bc676bc101/ })).toHaveAttribute(
      "href",
      FULL.commit_url,
    );
    expect(p.getByText("GitHub Actions")).toBeInTheDocument();
    expect(
      p.getByRole("link", {
        name: /\.github\/\s*workflows\/\s*release\.yml/,
      }),
    ).toHaveAttribute("href", FULL.workflow_url);
    expect(p.getByText("push")).toBeInTheDocument();
    expect(p.getByText("GitHub-hosted")).toBeInTheDocument();
    expect(p.getByRole("link", { name: /View build run/ })).toHaveAttribute(
      "href",
      FULL.run_url,
    );
    expect(p.getByText("PyPI publish attestation")).toBeInTheDocument();
    expect(p.getByRole("link", { name: /Entry 1234/ })).toHaveAttribute(
      "href",
      FULL.log_url,
    );
  });

  it("has no accessibility violations", async () => {
    const { container } = renderWithProviders(
      <ProvenanceSection artifact={pypi(FULL)} />,
    );
    await screen.findByRole("heading", { name: "Provenance" });
    expect(await axe(container)).toHaveNoViolations();
  });

  it("is a flow of three steps in order, with the connectors hidden from assistive technology", async () => {
    renderWithProviders(<ProvenanceSection artifact={pypi(FULL)} />);
    await screen.findByRole("heading", { name: "Provenance" });
    const steps = section().getAllByRole("listitem");
    expect(
      steps.map(
        (li) => within(li).getByRole("heading", { level: 4 }).textContent,
      ),
    ).toEqual(["Source", "Build", "Attestation"]);
    // A connector joins each step to the one before it, never the first.
    const connectors = steps.map(
      (li) => li.querySelectorAll(":scope > [aria-hidden=true]").length,
    );
    expect(connectors[0]).toBe(0);
    expect(connectors[1]).toBeGreaterThan(0);
    expect(connectors[2]).toBeGreaterThan(0);
  });

  it("joins only the steps it has: a lone step has no connector", async () => {
    renderWithProviders(
      <ProvenanceSection
        artifact={pypi({ repository: "https://github.com/o/r" })}
      />,
    );
    await screen.findByRole("heading", { name: "Provenance" });
    expect(section().getAllByRole("listitem")).toHaveLength(1);
    expect(
      document.querySelectorAll("#provenance-panel li > [aria-hidden=true]"),
    ).toHaveLength(0);
  });

  it("is absent unless a verified attestation names the build", () => {
    for (const artifact of [
      pypi(undefined),
      pypi(FULL, "invalid"),
      pypi(FULL, "unsigned"),
      { ecosystem: "npm", name: "lodash" } as ArtifactDetail,
    ]) {
      const { unmount } = renderWithProviders(
        <ProvenanceSection artifact={artifact} />,
      );
      expect(document.getElementById("provenance-panel")).toBeNull();
      expect(screen.queryByRole("heading", { name: "Provenance" })).toBeNull();
      unmount();
    }
  });

  it("reads npm's provenance from the build attestation beside the registry signature", async () => {
    renderWithProviders(
      <ProvenanceSection
        artifact={
          {
            ecosystem: "npm",
            name: "sigstore",
            registry_signature: {
              scheme: "signature",
              state: "verified",
              blocked: false,
            },
            upstream_attestation: {
              scheme: "attestation",
              state: "verified",
              blocked: false,
              provenance: {
                repository: "https://github.com/sigstore/sigstore-js",
              },
            },
          } as ArtifactDetail
        }
      />,
    );
    expect(
      await screen.findByRole("link", { name: /sigstore\/\s*sigstore-js/ }),
    ).toBeInTheDocument();
  });

  it("lists only the groups it has facts for", async () => {
    renderWithProviders(
      <ProvenanceSection
        artifact={pypi({ repository: "https://github.com/o/r" })}
      />,
    );
    await screen.findByRole("heading", { name: "Provenance" });
    const p = section();
    expect(p.getByText("Source")).toBeInTheDocument();
    expect(p.queryByText("Build")).toBeNull();
    expect(p.queryByText("Attestation")).toBeNull();
  });

  it("makes a link only from an https URL, and shows the rest as plain text", async () => {
    renderWithProviders(
      <ProvenanceSection
        artifact={pypi({
          repository: "javascript:alert(1)",
          commit: COMMIT,
          commit_url: "http://github.com/o/r/commit/x",
          workflow: ".github/workflows/release.yml",
          workflow_url: "javascript:alert(1)",
          run_url: "http://example.com/run/1",
          log_index: 7,
          log_url: "data:text/html,x",
        })}
      />,
    );
    await screen.findByRole("heading", { name: "Provenance" });
    const p = section();
    expect(p.queryAllByRole("link")).toHaveLength(0);
    expect(p.getByText("f4bc676bc101")).toBeInTheDocument();
    expect(p.getByText(".github/workflows/release.yml")).toBeInTheDocument();
    expect(p.getByText("Entry 7")).toBeInTheDocument();
  });

  it("names a platform, runner and statement it does not know by what the certificate says", async () => {
    renderWithProviders(
      <ProvenanceSection
        artifact={pypi({
          issuer: "https://oidc.example.com/tenant",
          runner: "custom-runner",
          predicate_type: "https://example.com/predicate/v3",
        })}
      />,
    );
    await screen.findByRole("heading", { name: "Provenance" });
    const p = section();
    expect(p.getByText("oidc.example.com")).toBeInTheDocument();
    expect(p.getByText("custom-runner")).toBeInTheDocument();
    expect(p.getByText("https://example.com/predicate/v3")).toBeInTheDocument();
  });
});
