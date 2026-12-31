import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type { OCIBuildInfo } from "../../lib/types-package-detail";
import { BuildInfoSection } from "./build-info";
import {
  materialRole,
  pickBuildInfo,
  shortDigest,
  shortRevision,
} from "./build-info-facts";
import type { PackageDetailModel } from "./use-package-detail";

const AMD64 = `sha256:${"5".repeat(64)}`;
const BASE = `sha256:7378260c0a098d27ac206225db5e7d92b8c7c84ea7afccc86eeb513756bbd392`;

const fetched: OCIBuildInfo = {
  registry_id: "r1",
  reported_by: "registry-1.docker.io",
  mode: "cache",
  state: "fetched",
  checked_at: "2026-11-08T12:00:00Z",
  annotations: { base_name: "debian:trixie-slim", base_digest: BASE },
  attestation: {
    attestation_digest: `sha256:${"3".repeat(64)}`,
    statement_digest: `sha256:${"4".repeat(64)}`,
    predicate_type: "https://slsa.dev/provenance/v0.2",
    builder_id: "https://github.com/docker-library",
    source_repository: "https://github.com/nginx/docker-nginx",
    source_ref: "6fabb4c960a02a1e576d2789974c45f4cd2aa854",
    source_path: "mainline/debian/Dockerfile",
    materials: [
      {
        ref: "tianon/buildkit:0.16",
        digest: `sha256:${"2".repeat(64)}`,
        platform: "linux/amd64",
        frontend: true,
      },
      { ref: "oisupport/staging-amd64:30ac6e", digest: BASE, frontend: false },
      { ref: "docker/scout-sbom-indexer:1", frontend: false },
      {
        ref: "https://github.com/nginx/docker-nginx",
        digest: "sha1:6fabb4c960a02a1e576d2789974c45f4cd2aa854",
        frontend: false,
      },
    ],
    dockerfile: "FROM debian:trixie-slim\nRUN apt-get update\n",
    dockerfile_truncated: false,
    subject_matches: true,
  },
};

function model(
  data: OCIBuildInfo[] | undefined,
  over: Partial<PackageDetailModel> = {},
): PackageDetailModel {
  return {
    isImageIndex: false,
    platforms: [],
    platformDigest: "",
    buildInfo: { isLoading: data === undefined, data: data && { data } },
    artifact: {},
    ...over,
  } as unknown as PackageDetailModel;
}

describe("BuildInfoSection", () => {
  it("shows what the provenance says, and that the upstream reported it unverified", () => {
    renderWithProviders(<BuildInfoSection m={model([fetched])} />);
    expect(
      screen.getByRole("heading", { name: "Build info" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Reported by registry-1.docker.io. The provenance is unsigned: Kurra checks it belongs to this image, not who wrote it.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("debian:trixie-slim")).toBeInTheDocument();
    // The Source fact, and the same repository among the build's inputs.
    const repoLinks = screen.getAllByRole("link", {
      name: /github\.com\/nginx\/docker-nginx/,
    });
    expect(repoLinks).toHaveLength(2);
    for (const link of repoLinks)
      expect(link).toHaveAttribute(
        "href",
        "https://github.com/nginx/docker-nginx",
      );
    expect(screen.getByText("6fabb4c960a0")).toBeInTheDocument();
    expect(screen.getByText("SLSA provenance v0.2")).toBeInTheDocument();
    expect(screen.getByText(/FROM debian:trixie-slim/)).toBeInTheDocument();
  });

  it("says what the Dockerfile is and why it differs from Layers, and labels it with its path", () => {
    renderWithProviders(<BuildInfoSection m={model([fetched])} />);
    const part = screen
      .getByRole("heading", { name: "Dockerfile" })
      .closest("section") as HTMLElement;
    expect(
      within(part).getByText(/The Dockerfile as the build recorded it/),
    ).toHaveTextContent(/Layers shows only what ended up in the image/);
    // The path is both a fact and the code block's label.
    expect(screen.getAllByText("mainline/debian/Dockerfile")).toHaveLength(2);
    expect(
      within(part).getByText("mainline/debian/Dockerfile"),
    ).toBeInTheDocument();
  });

  it("lists the build's inputs in a table, with what each was to the build", () => {
    renderWithProviders(<BuildInfoSection m={model([fetched])} />);
    const table = screen.getByRole("table", { name: "Pulled into the build" });
    const roleOf = (name: string) =>
      within(
        within(table)
          .getByText(name, { selector: "*" })
          .closest('[data-slot="table-row"]') as HTMLElement,
      );
    expect(
      roleOf("tianon/buildkit:0.16").getByText("Dockerfile syntax"),
    ).toBeInTheDocument();
    // Pinned to the digest the annotations name as the base: the base image, whatever its name.
    expect(
      roleOf("oisupport/staging-amd64:30ac6e").getByText("Base image"),
    ).toBeInTheDocument();
    expect(
      roleOf("docker/scout-sbom-indexer:1").queryByText(
        /Base image|Dockerfile syntax|Source repository/,
      ),
    ).not.toBeInTheDocument();
    const repo = within(table).getByRole("link", {
      name: /github\.com\/nginx\/docker-nginx/,
    });
    expect(
      within(repo.closest('[data-slot="table-row"]') as HTMLElement).getByText(
        "Source repository",
      ),
    ).toBeInTheDocument();
    expectEveryColumnSortable(table);
  });

  it("names the platform shown on a multi-platform image", () => {
    renderWithProviders(
      <BuildInfoSection
        m={model([fetched], {
          isImageIndex: true,
          platformDigest: AMD64,
          platforms: [{ digest: AMD64, platform: "linux/amd64" }],
        } as unknown as Partial<PackageDetailModel>)}
      />,
    );
    expect(screen.getByText(/Shown for linux\/amd64\./)).toBeInTheDocument();
  });

  it("links only https sources", () => {
    const http = structuredClone(fetched);
    http.attestation!.source_repository = "http://git.example.com/app";
    http.attestation!.builder_id = "javascript:alert(1)";
    http.attestation!.materials = [
      {
        ref: "http://git.example.com/app",
        digest: "sha1:abc",
        frontend: false,
      },
    ];
    renderWithProviders(<BuildInfoSection m={model([http])} />);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(
      screen.getAllByText("http://git.example.com/app").length,
    ).toBeGreaterThan(0);
  });

  it("says why there is no provenance and still shows the annotations", () => {
    const notCached: OCIBuildInfo = {
      ...fetched,
      state: "not_cached",
      attestation: undefined,
      annotations: {
        base_name: "alpine:3.23",
        source: "https://github.com/acme/app",
      },
    };
    renderWithProviders(<BuildInfoSection m={model([notCached])} />);
    expect(
      screen.getByText(/only when a client's pull brings it in/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Reported by registry-1.docker.io in the image's annotations, which are unsigned.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("alpine:3.23")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /github\.com\/acme\/app/ }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/FROM/)).not.toBeInTheDocument();
  });

  it("explains a missing Dockerfile and a statement for another image", () => {
    const min = structuredClone(fetched);
    min.attestation!.dockerfile = undefined;
    min.attestation!.subject_matches = false;
    renderWithProviders(<BuildInfoSection m={model([min])} />);
    expect(screen.getByText(/carries no Dockerfile/)).toBeInTheDocument();
    expect(screen.getByText(/may belong to another build/)).toBeInTheDocument();
  });

  it("shows the server's reason for a failed read", () => {
    const failed: OCIBuildInfo = {
      ...fetched,
      state: "error",
      reason: "the upstream does not have the manifest",
      attestation: undefined,
    };
    renderWithProviders(<BuildInfoSection m={model([failed])} />);
    expect(
      screen.getByText(
        "Couldn't read the build provenance: the upstream does not have the manifest",
      ),
    ).toBeInTheDocument();
  });

  it("points to the Provenance panel when the image's signed provenance verified", () => {
    const signed = (state: string) =>
      ({
        artifact: {
          data: {
            registry_signature: {
              scheme: "attestation",
              state,
              provenance: {
                repository: "https://github.com/actions/runner",
                predicate_type: "https://slsa.dev/provenance/v1",
              },
            },
          },
        },
      }) as unknown as Partial<PackageDetailModel>;
    const view = renderWithProviders(
      <BuildInfoSection m={model([fetched], signed("verified"))} />,
    );
    expect(
      screen.getByText(/build provenance its publisher signed/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "See Provenance" }),
    ).toHaveAttribute("href", "#provenance-panel");
    view.unmount();

    renderWithProviders(
      <BuildInfoSection m={model([fetched], signed("invalid"))} />,
    );
    expect(
      screen.queryByText(/build provenance its publisher signed/),
    ).not.toBeInTheDocument();
  });

  it("is absent for an image no Docker mirror recorded", () => {
    renderWithProviders(<BuildInfoSection m={model([])} />);
    expect(
      screen.queryByRole("heading", { name: "Build info" }),
    ).not.toBeInTheDocument();
  });
});

describe("build info facts", () => {
  it("names an input's role only when something says it", () => {
    const image = { ref: "golang:1.26-alpine", digest: BASE, frontend: false };
    expect(materialRole(image, BASE)).toBe("base");
    expect(materialRole(image, undefined)).toBeUndefined();
    expect(materialRole({ ...image, frontend: true }, BASE)).toBe("frontend");
    expect(
      materialRole(
        { ref: "https://github.com/a/b", digest: "sha1:abc", frontend: false },
        BASE,
      ),
    ).toBe("source");
  });

  it("prefers the mirror that read the provenance", () => {
    const pending = {
      ...fetched,
      registry_id: "r0",
      state: "pending" as const,
    };
    expect(pickBuildInfo([pending, fetched])?.registry_id).toBe("r1");
    expect(pickBuildInfo([pending])?.registry_id).toBe("r0");
    expect(pickBuildInfo([])).toBeUndefined();
  });

  it("shortens digests and commits, not refs", () => {
    expect(shortDigest(BASE)).toBe("sha256:7378260c0a09");
    expect(shortRevision("6fabb4c960a02a1e576d2789974c45f4cd2aa854")).toBe(
      "6fabb4c960a0",
    );
    expect(shortRevision("refs/tags/v0.34.2")).toBe("refs/tags/v0.34.2");
  });
});
