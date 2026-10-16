import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type {
  ArtifactDetail,
  ArtifactSummary,
} from "../../lib/types-package-detail";
import { FilesTable, type FileDetailsQuery } from "./files-tables";

const row = (path: string, platform: string): ArtifactSummary => ({
  ecosystem: "terraform",
  hosted: false,
  name: "hashicorp/random",
  version: "3.6.0",
  path,
  platform,
  size_bytes: 10,
  cached_at: "2026-01-01T00:00:00Z",
  last_accessed_at: "2026-01-01T00:00:00Z",
  download_count: 1,
});
const rows = [
  row("terraform-provider-random_3.6.0_linux_amd64.zip", "linux_amd64"),
  row("terraform-provider-random_3.6.0_darwin_arm64.zip", "darwin_arm64"),
];

describe("FilesTable per-row download", () => {
  it("has one download button per row that downloads exactly that file", async () => {
    const onDownload = vi.fn();
    renderWithProviders(
      <FilesTable
        kind="terraform"
        caption="Platforms"
        rows={rows}
        details={rows.map(() => ({ isLoading: false }))}
        onSelect={() => undefined}
        download={{ onDownload }}
      />,
    );
    const buttons = screen.getAllByRole("button", { name: /^Download / });
    expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual(
      rows.map((r) => `Download ${r.path}`),
    );
    const second = screen.getByRole("button", {
      name: `Download ${rows[1]!.path}`,
    });
    second.focus();
    await userEvent.keyboard("{Enter}");
    expect(onDownload).toHaveBeenCalledTimes(1);
    expect(onDownload).toHaveBeenCalledWith("3.6.0", rows[1]!.path, undefined);
  });

  it("tells two registries' copies of one file apart", async () => {
    const onDownload = vi.fn();
    const onSelect = vi.fn();
    const path = "terraform-provider-random_3.6.0_linux_amd64.zip";
    const copies = [
      {
        ...row(path, "linux_amd64"),
        storage_key: "key-public",
        upstream: { name: "Public", host: "p", well_known: true },
      },
      {
        ...row(path, "linux_amd64"),
        storage_key: "key-internal",
        upstream: { name: "Internal", host: "i", well_known: false },
      },
    ];
    renderWithProviders(
      <FilesTable
        kind="terraform"
        caption="Platforms"
        rows={copies}
        details={copies.map(() => ({ isLoading: false }))}
        selected={{ version: "3.6.0", path, storageKey: "key-internal" }}
        onSelect={onSelect}
        download={{ onDownload }}
      />,
    );
    expect(screen.getByText("Public")).toBeInTheDocument();
    expect(screen.getByText("Internal")).toBeInTheDocument();
    const [first, second] = screen.getAllByRole("button", {
      name: /^Download /,
    });
    first!.focus();
    await userEvent.keyboard("{Enter}");
    expect(onDownload).toHaveBeenLastCalledWith("3.6.0", path, "key-public");
    second!.focus();
    await userEvent.keyboard("{Enter}");
    expect(onDownload).toHaveBeenLastCalledWith("3.6.0", path, "key-internal");
  });
});

const sized = (
  path: string,
  platform: string,
  size: number,
  served: number,
) => ({
  ...row(path, platform),
  size_bytes: size,
  download_count: served,
});
const detail = (sha256: string, verified: boolean): FileDetailsQuery => ({
  isLoading: false,
  data: {
    checksums: { sha256 },
    attestations: verified
      ? { kind: "terraform_gpg_signature", status: "verified" }
      : { kind: "not_available", status: "not_available" },
  } as unknown as ArtifactDetail,
});

describe("FilesTable sorting", () => {
  const files = [
    sized("b.zip", "linux_amd64", 3000, 5),
    sized("a.zip", "darwin_arm64", 1000, 9),
    sized("c.zip", "windows_amd64", 2000, 1),
  ];

  it("lets every column of every ecosystem's table be sorted", () => {
    for (const kind of ["terraform", "maven", "go", "pypi"] as const) {
      const view = renderWithProviders(
        <FilesTable
          kind={kind}
          caption={`Files ${kind}`}
          rows={files}
          details={files.map(() => ({ isLoading: false }))}
          onSelect={() => undefined}
          download={{ onDownload: () => undefined }}
        />,
      );
      expectEveryColumnSortable(screen.getByRole("table"));
      view.unmount();
    }
  });

  it("sorts by size as a number, and a second click reverses it", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <FilesTable
        kind="terraform"
        caption="Platforms"
        rows={files}
        details={files.map(() => ({ isLoading: false }))}
        onSelect={() => undefined}
        download={{ onDownload: () => undefined }}
      />,
    );
    const table = screen.getByRole("table");
    const names = () =>
      [
        ...table.querySelectorAll('[data-slot="table-row"] [data-identity]'),
      ].map((el) => el.textContent);
    expect(names()).toEqual(["linux_amd64", "darwin_arm64", "windows_amd64"]);
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(names()).toEqual(["darwin_arm64", "windows_amd64", "linux_amd64"]);
    await user.click(within(table).getByRole("button", { name: /Size/ }));
    expect(names()).toEqual(["linux_amd64", "windows_amd64", "darwin_arm64"]);
  });

  it("keeps rows whose checksum is still loading last, in either direction", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <FilesTable
        kind="terraform"
        caption="Platforms"
        rows={files}
        details={[detail("bb", true), { isLoading: true }, detail("aa", false)]}
        onSelect={() => undefined}
        download={{ onDownload: () => undefined }}
      />,
    );
    const table = screen.getByRole("table");
    const names = () =>
      [
        ...table.querySelectorAll('[data-slot="table-row"] [data-identity]'),
      ].map((el) => el.textContent);
    const header = (name: RegExp) =>
      within(within(table).getByRole("columnheader", { name })).getByRole(
        "button",
      );
    await user.click(header(/SHA-256/));
    expect(names()).toEqual(["windows_amd64", "linux_amd64", "darwin_arm64"]);
    await user.click(header(/SHA-256/));
    expect(names()).toEqual(["linux_amd64", "windows_amd64", "darwin_arm64"]);
    await user.click(header(/Signature/));
    expect(names()).toEqual(["windows_amd64", "linux_amd64", "darwin_arm64"]);
  });
});
