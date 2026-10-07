import type { ReactNode } from "react";
import { renderHook, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { AppProviders } from "@/lib/app-providers";
import { renderWithProviders } from "@/test/render";

import type {
  ArtifactDetail,
  ReleaseAge,
} from "../../lib/types-package-detail";
import { HashItem } from "./parts";
import { governanceEntries, governanceKind } from "./governance-entries";
import {
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { ArtifactFacts } from "./sidebar";
import { TrustSection } from "./trust";
import type { PackageDetailModel } from "./use-package-detail";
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

const NOW_ISO = new Date().toISOString();

const detail = (over: Partial<ArtifactDetail> = {}): ArtifactDetail => ({
  ecosystem: "npm",
  name: "lodash",
  version: "4.17.21",
  path: "lodash/-/lodash-4.17.21.tgz",
  size_bytes: 1,
  cached_at: NOW_ISO,
  last_accessed_at: NOW_ISO,
  download_count: 1,
  checksums: { sha256: "a".repeat(64), sha1: "b".repeat(40), sri: "sha512-x" },
  vulnerabilities: { status: "not_checked", reason: "" },
  attestations: { kind: "not_available", status: "not_available", reason: "" },
  governance: { decision: "allow", source: "allow" },
  ...over,
});

function trust(a: ArtifactDetail, minimumAge = true, loading = false) {
  const m = {
    ecosystem: a.ecosystem,
    isNpm: false,
    isNpmPublished: false,
    advisoryVerdict: undefined,
    entitlements: {
      isLoading: loading,
      data: loading ? undefined : { minimum_age: minimumAge },
    },
  } as unknown as PackageDetailModel;
  return renderWithProviders(<TrustSection m={m} artifact={a} />);
}

const age = (release_age: ReleaseAge, over: Partial<ArtifactDetail> = {}) =>
  detail({ release_age, ...over });

describe("minimum release age row", () => {
  it("allowed: the allowed pill and the server reason", async () => {
    trust(
      age({
        state: "allowed",
        blocked: false,
        reason: "released 30 days ago; policy requires 7 days",
      }),
    );
    expect(await screen.findByText("Minimum release age")).toBeInTheDocument();
    expect(screen.getByText(/released 30 days ago/)).toBeInTheDocument();
    expect(screen.getByText("Allowed")).toBeInTheDocument();
  });

  it("allowed by a waiver: says why", async () => {
    trust(
      age({
        state: "allowed",
        blocked: false,
        reason: "released 1 day ago",
        waived: "fixes a known advisory",
      }),
    );
    expect(
      await screen.findByText("Waived: fixes a known advisory"),
    ).toBeInTheDocument();
  });

  it("blocked: the blocked pill, the reason and the date it clears", async () => {
    trust(
      age({
        state: "blocked",
        blocked: true,
        reason: "released 2 days ago; policy requires 7 days",
        available_at: "2026-10-12T00:00:00Z",
      }),
    );
    // The pill carries the reason too, so it is found more than once.
    expect((await screen.findAllByText(/released 2 days ago/)).length).toBeGreaterThan(0);
    expect(screen.getByText("Blocked")).toBeInTheDocument();
    expect(screen.getByText(/Available from/)).toHaveTextContent("Oct 12, 2026");
  });

  it("unknown: says the publish time is missing and that it blocks", async () => {
    trust(age({ state: "unknown", blocked: true }));
    expect(
      await screen.findByText(/no publish time.*blocks versions of unknown age/),
    ).toBeInTheDocument();
    expect(screen.getByText("Blocked")).toBeInTheDocument();
  });

  it("unknown: says it is still allowed when the policy does not block", async () => {
    trust(age({ state: "unknown", blocked: false }));
    expect(
      await screen.findByText(/no publish time.*still allows it/),
    ).toBeInTheDocument();
    expect(screen.queryByText("Blocked")).toBeNull();
  });

  it("no policy: says none is configured", async () => {
    trust(age({ state: "no_policy", blocked: false }));
    expect(
      await screen.findByText("No minimum release age is configured."),
    ).toBeInTheDocument();
  });

  it("locked: names the missing Enterprise feature", async () => {
    trust(age({ state: "locked", blocked: false }));
    expect(
      await screen.findByText(
        "Minimum release age requires the Enterprise plan.",
      ),
    ).toBeInTheDocument();
  });

  it("locked by the entitlement flag even when the state says otherwise", async () => {
    trust(age({ state: "allowed", blocked: false }), false);
    expect(
      await screen.findByText(
        "Minimum release age requires the Enterprise plan.",
      ),
    ).toBeInTheDocument();
  });

  it("not applicable: explains, with no backdating note for npm", async () => {
    trust(age({ state: "not_applicable", blocked: false }));
    expect(
      await screen.findByText(/does not publish a trustworthy release time/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/can be backdated/)).toBeNull();
  });

  it.each(["go", "composer"])(
    "not applicable on %s: adds the backdating sentence",
    async (ecosystem) => {
      trust(age({ state: "not_applicable", blocked: false }, { ecosystem }));
      expect(await screen.findByText(/can be backdated/)).toBeInTheDocument();
    },
  );

  it("error: says it is temporarily unavailable", async () => {
    trust(age({ state: "error", blocked: false }));
    expect(
      await screen.findByText("The release age is temporarily unavailable."),
    ).toBeInTheDocument();
  });

  it("is absent without release_age (no governance:read)", async () => {
    trust(detail());
    await screen.findByText("Trust");
    expect(screen.queryByText("Minimum release age")).toBeNull();
  });

  it("shows no sentence while entitlements load", async () => {
    trust(age({ state: "allowed", blocked: false, reason: "old" }), true, true);
    await screen.findByText("Minimum release age");
    expect(screen.queryByText("old")).toBeNull();
  });
});

describe("published date", () => {
  const source = { ecosystem: "npm", name: "lodash", tenantId: "t1" };
  it("shows Published when the version has a release time", async () => {
    renderWithProviders(
      <ArtifactFacts
        artifact={detail({ released_at: "2026-09-29T19:21:12Z" })}
        source={source}
      />,
    );
    expect(await screen.findByText("Published")).toBeInTheDocument();
  });
  it("shows each date as a plain relative time, with no label of its own", async () => {
    const daysAgo = (n: number) =>
      new Date(Date.now() - n * 24 * 60 * 60 * 1000).toISOString();
    renderWithProviders(
      <ArtifactFacts
        artifact={detail({
          released_at: daysAgo(113),
          cached_at: daysAgo(5),
          last_accessed_at: daysAgo(7),
        })}
        source={source}
      />,
    );
    expect(await screen.findByText("113 days ago")).toBeInTheDocument();
    expect(screen.getByText("5 days ago")).toBeInTheDocument();
    expect(screen.getByText("7 days ago")).toBeInTheDocument();
    // "Last accessed" is only ever the label of its own row.
    expect(screen.queryByText(/Last accessed .*ago/)).toBeNull();
  });
  it("omits it, with no placeholder, when there is none", async () => {
    renderWithProviders(<ArtifactFacts artifact={detail()} source={source} />);
    // "Cached" heads more than one block, so wait on a fact only this list has.
    await screen.findByText("Last accessed");
    expect(screen.queryByText("Published")).toBeNull();
  });
});
