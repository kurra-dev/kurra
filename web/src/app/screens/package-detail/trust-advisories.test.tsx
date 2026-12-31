import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import type {
  AdvisoryDetail,
  ArtifactDetail,
} from "../../lib/types-package-detail";
import { MATCHED_ADVISORIES_SHOWN, summariseMatched } from "./advisory-summary";
import { TrustSection } from "./trust";
import type { PackageDetailModel } from "./use-package-detail";

const NOW = new Date().toISOString();

function advisory(id: number, severity: string): AdvisoryDetail {
  return {
    id: `GHSA-${id}`,
    title: `Advisory title ${id}`,
    severity,
    url: `https://example.com/${id}`,
  };
}

// Cycles low, high, critical, high, so the server's order is not the severity order.
const SEVERITIES = ["low", "high", "critical", "high"];
function advisories(count: number): AdvisoryDetail[] {
  return Array.from({ length: count }, (_, i) =>
    advisory(i + 1, SEVERITIES[i % SEVERITIES.length]!),
  );
}

function artifact(list: AdvisoryDetail[], reasons: string[]): ArtifactDetail {
  return {
    ecosystem: "npm",
    hosted: false,
    name: "lodash",
    version: "4.17.21",
    path: "lodash/-/lodash-4.17.21.tgz",
    size_bytes: 1,
    cached_at: NOW,
    last_accessed_at: NOW,
    download_count: 1,
    checksums: { sha256: "a".repeat(64), sha1: "b".repeat(40), sri: "x" },
    vulnerabilities: { status: "checked", checked_at: NOW, advisories: list },
    attestations: {
      kind: "not_available",
      status: "not_available",
      reason: "",
    },
    governance: { decision: "block", source: "automated", reasons },
  };
}

function render(list: AdvisoryDetail[], reasons: string[] = []) {
  const a = artifact(list, reasons.length ? reasons : list.map((x) => x.title));
  const m = {
    ecosystem: "npm",
    isNpm: true,
    hasPublishedProvenance: false,
    advisoryVerdict: {
      decision: "block",
      ecosystem: "npm",
      name: "lodash",
      version: "4.17.21",
      evaluated_at: NOW,
      matched_advisory_ids: list.map((x) => x.id),
      reasons: list.map((x) => x.title),
    },
    entitled: () => true,
    entitlements: { isLoading: false, data: { advisory_block: true } },
  } as unknown as PackageDetailModel;
  return renderWithProviders(<TrustSection m={m} artifact={a} />);
}

async function waitForRow(id: string): Promise<HTMLElement> {
  await screen.findByText("Advisory check");
  return document.getElementById(id)!;
}

describe("summariseMatched", () => {
  it("groups by severity, most severe first, and orders the ids the same way", () => {
    const s = summariseMatched(
      ["GHSA-1", "GHSA-2", "GHSA-3", "GHSA-4"],
      advisories(4),
    );
    expect(s.total).toBe(4);
    // 1 low, 2 high, 3 critical, 4 high
    expect(s.byLevel.map((b) => [b.level, b.count])).toEqual([
      ["critical", 1],
      ["high", 2],
      ["low", 1],
    ]);
    expect(s.ids).toEqual(["GHSA-3", "GHSA-2", "GHSA-4", "GHSA-1"]);
  });

  it("counts an id the advisory list does not know as unknown, and ignores repeats", () => {
    const s = summariseMatched(["GHSA-1", "GHSA-1", "GHSA-9"], advisories(2));
    expect(s.total).toBe(2);
    expect(s.byLevel.map((b) => [b.level, b.count])).toEqual([
      ["low", 1],
      ["unknown", 1],
    ]);
  });
});

describe("matched advisories with an exploit-likelihood score", () => {
  const scored = (id: number, tier: "very_high" | "moderate") => ({
    ...advisory(id, "high"),
    epss: {
      cve: `CVE-2026-${id}`,
      probability: tier === "moderate" ? 0.3 : 0.95,
      percentile: 0.9,
      tier,
      score_date: "2026-10-22",
    },
  });
  const list = [
    scored(1, "very_high"),
    scored(2, "moderate"),
    scored(3, "very_high"),
    advisory(4, "high"),
  ];

  it("counts only the matched advisories in the top two tiers", () => {
    expect(
      summariseMatched(["GHSA-1", "GHSA-2", "GHSA-4"], list).elevated,
    ).toBe(1);
    expect(summariseMatched([], list).elevated).toBe(0);
  });

  it("says so in the Advisory check row, hedged because the score is per CVE", async () => {
    render(list);
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(
        "2 advisories with a high exploit-likelihood score",
      ),
    ).toBeInTheDocument();
  });

  it("says nothing when no matched advisory is scored", async () => {
    render(advisories(3));
    const row = await waitForRow("advisory-panel");
    expect(row.querySelector("[data-slot=advisory-elevated]")).toBeNull();
  });
});

describe("matched advisories on the known-exploited list", () => {
  const known = (id: number) => ({
    ...advisory(id, "low"),
    kev: [
      {
        cve: `CVE-2026-${id}`,
        vulnerability_name: "Flaw",
        vendor_project: "Vendor",
        product: "Product",
        date_added: "2025-01-23",
        required_action: "Apply updates.",
        known_ransomware_use: false,
        reference_urls: [],
      },
    ],
  });
  const list = [known(1), known(2), advisory(3, "high"), known(4)];

  it("counts only the matched advisories that have an entry", () => {
    expect(
      summariseMatched(["GHSA-1", "GHSA-3", "GHSA-4"], list).kevCount,
    ).toBe(2);
    expect(summariseMatched(["GHSA-3"], list).kevCount).toBe(0);
    expect(summariseMatched([], list).kevCount).toBe(0);
  });

  it("says so in the Advisory check row, hedged to the CVE match and attributed to CISA", async () => {
    render(list);
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(
        "3 advisories have CVEs on CISA's Known Exploited Vulnerabilities list",
      ),
    ).toBeInTheDocument();
  });

  it("says nothing when no matched advisory is on the list", async () => {
    render(advisories(3));
    const row = await waitForRow("advisory-panel");
    expect(row.querySelector("[data-slot=advisory-kev]")).toBeNull();
  });
});

describe("Trust with many matching advisories", () => {
  it("summarises the decision in words, a count and a severity breakdown, not a title each", async () => {
    render(advisories(12));
    // 12 advisories cycle low, high, critical, high: 3 critical, 6 high, 3 low.
    expect(
      await screen.findByText(
        "Blocked by 12 matching advisories: 3 critical, 6 high, and 3 low.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Advisory title/)).toBeNull();
  });

  it("uses plain text only in the Decision and Advisory check rows: no severity pills", async () => {
    render(advisories(12));
    await screen.findByText("Advisory check");
    for (const id of ["governance-panel", "advisory-panel"]) {
      const row = document.getElementById(id)!;
      expect(row.querySelector("[data-slot=severity-pill]")).toBeNull();
    }
  });

  it("replaces the general description with a count in the Advisory check row, with no 'Matching advisories' text", async () => {
    render(advisories(12));
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(
        "12 advisories reach this tenant's severity thresholds.",
      ),
    ).toBeInTheDocument();
    expect(
      within(row).queryByText(/Compares published advisory data/),
    ).toBeNull();
    expect(within(row).queryByText(/Matching advisories/)).toBeNull();
    expect(within(row).getByText("Most severe:")).toBeInTheDocument();
  });

  it("bounds the advisory check row: the most severe ids and a link to the rest", async () => {
    render(advisories(12));
    await screen.findByText("Advisory check");
    const row = document.getElementById("advisory-panel")!;
    const links = within(row)
      .getAllByRole("link")
      .map((l) => l.textContent);
    // Five ids, critical first (3, 7, 11 are critical), then the link to the panel.
    expect(links.slice(0, MATCHED_ADVISORIES_SHOWN)).toEqual([
      "#GHSA-3",
      "#GHSA-7",
      "#GHSA-11",
      "#GHSA-2",
      "#GHSA-4",
    ]);
    expect(links).toHaveLength(MATCHED_ADVISORIES_SHOWN + 1);
    expect(links.at(-1)).toBe("and 7 more in Advisories");
  });

  it("keeps a reason that is not an advisory title next to the summary", async () => {
    render(advisories(12), [
      ...advisories(12).map((x) => x.title),
      "Reported upstream",
    ]);
    expect(
      await screen.findByText(/^Blocked by 12 matching advisories: /),
    ).toBeInTheDocument();
    expect(screen.getByText("Reported upstream")).toBeInTheDocument();
  });
});

describe("Trust with a few matching advisories", () => {
  it("lists the reasons and every id, with no summary and no link to more", async () => {
    render(advisories(3));
    await screen.findByText("Advisory check");
    expect(screen.queryByText(/matching advisor/)).toBeNull();
    expect(
      screen.getByText("Advisory title 1; Advisory title 2; Advisory title 3"),
    ).toBeInTheDocument();
    const row = document.getElementById("advisory-panel")!;
    expect(
      within(row).getByText(
        "3 advisories reach this tenant's severity thresholds.",
      ),
    ).toBeInTheDocument();
    expect(within(row).queryByText("Most severe:")).toBeNull();
    expect(within(row).getAllByRole("link")).toHaveLength(3);
    expect(within(row).queryByText(/more in Advisories/)).toBeNull();
  });

  it("with nothing matched, keeps the general description of what the check does", async () => {
    render([], ["Reported upstream"]);
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(
        "Compares published advisory data with this tenant's severity thresholds.",
      ),
    ).toBeInTheDocument();
    expect(within(row).queryByRole("link")).toBeNull();
  });
});

describe("a skipped advisory check", () => {
  function renderSkipped(opts: {
    list: AdvisoryDetail[];
    check?: ArtifactDetail["advisory_check"];
    verdict?: boolean;
  }) {
    const a: ArtifactDetail = {
      ...artifact(opts.list, []),
      governance: { decision: "allow" },
      advisory_check: opts.check,
    };
    const m = {
      ecosystem: "npm",
      isNpm: true,
      hasPublishedProvenance: false,
      advisoryVerdict: opts.verdict
        ? {
            decision: "allow",
            ecosystem: "npm",
            name: "lodash",
            version: "4.17.21",
            evaluated_at: NOW,
            matched_advisory_ids: [],
            reasons: [],
          }
        : undefined,
      entitled: () => true,
      entitlements: { isLoading: false, data: { advisory_block: true } },
    } as unknown as PackageDetailModel;
    return renderWithProviders(<TrustSection m={m} artifact={a} />);
  }
  const warning = (row: HTMLElement) =>
    within(row).getByText("Skipped").parentElement!.querySelector("svg");

  it("says blocking is off and ignores the verdict stored while it was", async () => {
    renderSkipped({
      list: advisories(6),
      check: { enabled: false, first_pull: false },
      verdict: true,
    });
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(
        "Advisory blocking is off for this tenant, so Kurra doesn't check versions against severity thresholds.",
      ),
    ).toBeInTheDocument();
    expect(within(row).queryByText(/No advisory for this version/)).toBeNull();
    expect(within(row).queryByText(/Last evaluated/)).toBeNull();
    expect(
      within(row).getByText("6 known advisories affect this version."),
    ).toBeInTheDocument();
    expect(
      within(row).getByRole("link", { name: "See Advisories" }),
    ).toHaveAttribute("href", "#advisories-panel");
    expect(warning(row)).not.toBeNull();
  });

  it("says a version cached since the last pass has not been checked yet", async () => {
    renderSkipped({
      list: advisories(1),
      check: { enabled: true, first_pull: false },
    });
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText(/^Not checked yet\. Kurra checks cached versions/),
    ).toBeInTheDocument();
    expect(
      within(row).getByText("1 known advisory affects this version."),
    ).toBeInTheDocument();
    expect(within(row).queryByText(/hasn't evaluated/)).toBeNull();
  });

  it("falls back to the general sentence when the server doesn't say why", async () => {
    renderSkipped({ list: advisories(2) });
    const row = await waitForRow("advisory-panel");
    expect(
      within(row).getByText("Kurra hasn't evaluated this exact version yet."),
    ).toBeInTheDocument();
    expect(warning(row)).not.toBeNull();
  });

  it("has no warning when no advisory is known", async () => {
    renderSkipped({ list: [], check: { enabled: false, first_pull: false } });
    const row = await waitForRow("advisory-panel");
    expect(warning(row)).toBeNull();
    expect(within(row).queryByText(/known advisor/)).toBeNull();
  });
});
