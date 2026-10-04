import type { ReactNode } from "react";
import { renderHook, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { AppProviders } from "@/lib/app-providers";
import { renderWithProviders } from "@/test/render";

import { HashItem } from "./parts";
import { governanceEntries, governanceKind } from "./governance-entries";
import {
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { VersionRow } from "./version-controls";

async function messages(): Promise<PackageDetailMessages> {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <AppProviders>{children}</AppProviders>
  );
  const view = renderHook(() => usePackageDetailMessages(), { wrapper });
  await waitFor(() => expect(view.result.current).toBeTruthy());
  return view.result.current;
}

describe("governanceKind", () => {
  it("shows the manual chip only for a real manual decision", async () => {
    const t = await messages();
    expect(governanceKind("manual", t)).toBe("Manual decision");
  });
  it("labels an automatic decision as automatic, not as a manual one", async () => {
    const t = await messages();
    expect(governanceKind("automated", t)).toBe("Automatic decision");
  });
  it("shows no chip for the default allow or an absent source", async () => {
    const t = await messages();
    expect(governanceKind("allow", t)).toBeUndefined();
    expect(governanceKind(undefined, t)).toBeUndefined();
  });
});

describe("detail copy controls (G-21)", () => {
  it("reach the 44px touch target under pointer: coarse", () => {
    renderWithProviders(
      <dl>
        <HashItem
          term="SHA-256"
          value={"sha256:" + "a".repeat(64)}
          noun="SHA-256"
        />
      </dl>,
    );
    const btn = screen.getByRole("button", { name: /copy sha-256/i });
    expect(btn.className).toContain("pointer-coarse:min-target-touch");
  });
});

describe("governanceEntries", () => {
  it("offers Quarantine and Block on an allowed package, block in danger", async () => {
    const t = await messages();
    const e = governanceEntries(
      { decision: "allow", source: "allow" },
      "version",
      t,
    );
    expect(e.map((x) => x.label)).toEqual([
      "Quarantine version",
      "Block version",
    ]);
    expect(e.map((x) => !!x.danger)).toEqual([false, true]);
  });
  it("names the package when the ecosystem records no version", async () => {
    const t = await messages();
    const e = governanceEntries({ decision: "allow" }, "package", t);
    expect(e.map((x) => x.label)).toEqual([
      "Quarantine package",
      "Block package",
    ]);
  });
  it("offers Block and Clear on a manual quarantine", async () => {
    const t = await messages();
    const e = governanceEntries(
      { decision: "quarantine", source: "manual" },
      "version",
      t,
    );
    expect(e.map((x) => x.action)).toEqual(["escalate", "clear"]);
    expect(e.map((x) => x.label)).toEqual([
      "Block version",
      "Clear manual decision",
    ]);
  });
  it("offers only Clear on a manual block and nothing on an automatic block", async () => {
    const t = await messages();
    expect(
      governanceEntries(
        { decision: "block", source: "manual" },
        "version",
        t,
      ).map((x) => x.action),
    ).toEqual(["clear"]);
    expect(
      governanceEntries(
        { decision: "block", source: "automated" },
        "version",
        t,
      ),
    ).toEqual([]);
  });
});

describe("VersionRow", () => {
  const row = (label: string) =>
    renderWithProviders(
      <VersionRow
        label="Version"
        items={[{ key: label, label }]}
        value={label}
        placeholder="Select"
        onSelect={() => undefined}
      />,
    );
  it("always shows the drop-down, even for a lone version, and shows the version once", () => {
    row("4.17.21");
    const box = screen.getByRole("combobox", { name: "Version" });
    expect(box).toBeInTheDocument();
    expect(box).not.toBeDisabled();
    expect(box).toHaveValue("4.17.21");
    expect(screen.queryAllByText("4.17.21")).toHaveLength(0);
  });
  it("keeps the file count label for a lone grouped version", () => {
    row("2.10.1 (3 files)");
    expect(screen.getByRole("combobox", { name: "Version" })).toHaveValue(
      "2.10.1 (3 files)",
    );
  });
});

describe("version labels with a file count", () => {
  it("uses plural forms for the file and platform counts", async () => {
    const t = await messages();
    expect(t.versionWithFiles("2.10.1", 3)).toBe("2.10.1 (3 files)");
    expect(t.versionWithFiles("2.10.1", 1)).toBe("2.10.1 (1 file)");
    expect(t.versionWithPlatforms("3.6.0", 12)).toBe("3.6.0 (12 platforms)");
  });
});

describe("governance entry icons", () => {
  it("gives every entry its own glyph, and Clear is not a pause", async () => {
    const t = await messages();
    const all = [
      ...governanceEntries({ decision: "allow" }, "version", t),
      ...governanceEntries(
        { decision: "quarantine", source: "manual" },
        "version",
        t,
      ),
    ];
    const icons = all.map((e) => e.icon);
    expect(new Set(icons).size).toBe(icons.length);
    expect(all.find((e) => e.action === "clear")?.icon).toBe("undo");
    expect(all.find((e) => e.action === "quarantine")?.icon).toBe("attention");
    expect(all.find((e) => e.action === "block")?.icon).toBe("octagon-stop");
    expect(all.find((e) => e.action === "escalate")?.icon).toBe("warning");
  });
});
