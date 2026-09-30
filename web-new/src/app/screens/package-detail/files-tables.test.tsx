import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { OverlayStack } from "@/components/overlay-stack";
import { TooltipProvider } from "@/components/tooltip";

import type { ArtifactSummary } from "../../lib/types-package-detail";
import { FilesTable } from "./files-tables";

const row = (path: string, platform: string): ArtifactSummary => ({
  ecosystem: "terraform",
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
    render(
      <OverlayStack pathname="/">
        <TooltipProvider>
          <FilesTable
            kind="terraform"
            caption="Platforms"
            rows={rows}
            details={rows.map(() => ({ isLoading: false }))}
            onSelect={() => undefined}
            download={{ onDownload }}
          />
        </TooltipProvider>
      </OverlayStack>,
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
    expect(onDownload).toHaveBeenCalledWith("3.6.0", rows[1]!.path);
  });
});
