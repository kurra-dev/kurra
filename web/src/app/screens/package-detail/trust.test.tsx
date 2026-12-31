import type { ReactNode } from "react";
import { renderHook, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { AppProviders } from "@/lib/app-providers";
import { renderWithProviders } from "@/test/render";

import { catalogEcosystem } from "../../lib/ecosystem-id";

import type {
  ArtifactDetail,
  RegistrySignature,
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
  it("offers only Block on an allowed package, in danger", async () => {
    const t = await messages();
    const e = governanceEntries(
      { decision: "allow", source: "allow" },
      "version",
      t,
    );
    expect(e.map((x) => x.label)).toEqual(["Block version"]);
    expect(e.map((x) => !!x.danger)).toEqual([true]);
  });
  it("names the package when the ecosystem records no version", async () => {
    const t = await messages();
    const e = governanceEntries({ decision: "allow" }, "package", t);
    expect(e.map((x) => x.label)).toEqual(["Block package"]);
  });
  it("offers only Clear on a manual block", async () => {
    const t = await messages();
    const e = governanceEntries(
      { decision: "block", source: "manual" },
      "version",
      t,
    );
    expect(e.map((x) => x.action)).toEqual(["clear"]);
    expect(e.map((x) => x.label)).toEqual(["Clear manual decision"]);
  });
  it("offers Add exception on an automatic block", async () => {
    const t = await messages();
    const e = governanceEntries(
      { decision: "block", source: "automated" },
      "version",
      t,
    );
    expect(e.map((x) => x.action)).toEqual(["exception"]);
    expect(e.map((x) => x.label)).toEqual(["Add exception"]);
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
  it("gives every entry its own glyph", async () => {
    const t = await messages();
    const all = [
      ...governanceEntries({ decision: "allow" }, "version", t),
      ...governanceEntries(
        { decision: "block", source: "manual" },
        "version",
        t,
      ),
      ...governanceEntries(
        { decision: "block", source: "automated" },
        "version",
        t,
      ),
    ];
    const icons = all.map((e) => e.icon);
    expect(new Set(icons).size).toBe(icons.length);
    expect(all.find((e) => e.action === "clear")?.icon).toBe("undo");
    expect(all.find((e) => e.action === "block")?.icon).toBe("octagon-stop");
    expect(all.find((e) => e.action === "exception")?.icon).toBe("plus");
  });
});

const NOW_ISO = new Date().toISOString();

// The signature fixtures name a scheme only when it is not the registry-metadata signature (npm's).
type SignatureFixture = Omit<RegistrySignature, "scheme"> &
  Partial<Pick<RegistrySignature, "scheme">>;
const signed = (rs: SignatureFixture): RegistrySignature => ({
  scheme: "signature",
  ...rs,
});

const detail = ({
  registry_signature,
  upstream_attestation,
  ...over
}: Partial<
  Omit<ArtifactDetail, "registry_signature" | "upstream_attestation">
> & {
  registry_signature?: SignatureFixture;
  upstream_attestation?: SignatureFixture;
} = {}): ArtifactDetail => ({
  ecosystem: "npm",
  hosted: false,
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
  ...(registry_signature && { registry_signature: signed(registry_signature) }),
  ...(upstream_attestation && {
    upstream_attestation: signed(upstream_attestation),
  }),
  ...over,
});

function trust(a: ArtifactDetail, minimumAge = true, loading = false) {
  const m = {
    ecosystem: catalogEcosystem(a.ecosystem, a.hosted),
    isNpm: false,
    hasPublishedProvenance: false,
    advisoryVerdict: undefined,
    entitled: () => true,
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

  it("skipped: no policy and no signature check show a Skipped pill", async () => {
    trust(age({ state: "no_policy", blocked: false }));
    await screen.findByText("Minimum release age");
    // Minimum age (no policy), advisory (not evaluated) and signature (none).
    expect(screen.getAllByText("Skipped")).toHaveLength(3);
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
    expect(
      (await screen.findAllByText(/released 2 days ago/)).length,
    ).toBeGreaterThan(0);
    expect(screen.getByText("Blocked")).toBeInTheDocument();
    expect(screen.getByText(/Available from/)).toHaveTextContent(
      "Oct 12, 2026",
    );
  });

  it("unknown: says the publish time is missing and that it blocks", async () => {
    trust(age({ state: "unknown", blocked: true }));
    expect(
      await screen.findByText(
        /no publish time.*blocks versions of unknown age/,
      ),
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

describe("reputation check row", () => {
  const rep = (decision: string) =>
    detail({
      reputation: {
        status: "evaluated",
        decision,
        source: "automated_detector",
        reasons: [],
      },
    });

  it("allowed: says no strong typosquatting signs were found, not that the name differs from others", async () => {
    trust(rep("allow"));
    expect(
      await screen.findByText(
        "This package doesn't show strong signs of a typosquatting attempt.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/closely resemble/)).toBeNull();
  });

  it("warn and block keep their own wording", async () => {
    trust(rep("warn"));
    expect(await screen.findByText(/^Suspicious\./)).toBeInTheDocument();
  });

  it("no popular names for the ecosystem: says it was not checked, not that it is clear", async () => {
    trust(
      detail({
        reputation: {
          status: "no_data",
          reason:
            "no popular package names for this ecosystem to compare against",
        },
      }),
    );
    expect(
      await screen.findByText(/^Not checked\. Kurra has no list of popular/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/doesn't show strong signs/)).toBeNull();
    expect(
      screen.queryByText("No reputation check ran for this package."),
    ).toBeNull();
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
          released_at: daysAgo(12),
          cached_at: daysAgo(5),
          last_accessed_at: daysAgo(7),
        })}
        source={source}
      />,
    );
    expect(await screen.findByText("12 days ago")).toBeInTheDocument();
    expect(screen.getByText("5 days ago")).toBeInTheDocument();
    expect(screen.getByText("7 days ago")).toBeInTheDocument();
    // "Last accessed" is only ever the label of its own row.
    expect(screen.queryByText(/Last accessed .*ago/)).toBeNull();
  });
  it("shows the published date, not a relative time, once it is older than 30 days", async () => {
    renderWithProviders(
      <ArtifactFacts
        artifact={detail({ released_at: "2026-01-05T10:00:00Z" })}
        source={source}
      />,
    );
    expect(await screen.findByText("Jan 5, 2026")).toBeInTheDocument();
  });
  it("omits it, with no placeholder, when there is none", async () => {
    renderWithProviders(<ArtifactFacts artifact={detail()} source={source} />);
    // "Cached" heads more than one block, so wait on a fact only this list has.
    await screen.findByText("Last accessed");
    expect(screen.queryByText("Published")).toBeNull();
  });
});

function trustWithPlan(a: ArtifactDetail, entitled: boolean) {
  const m = {
    ecosystem: catalogEcosystem(a.ecosystem, a.hosted),
    isNpm: false,
    hasPublishedProvenance: false,
    advisoryVerdict: undefined,
    entitled: () => entitled,
    entitlements: { isLoading: false, data: { registry_signatures: entitled } },
  } as unknown as PackageDetailModel;
  return renderWithProviders(<TrustSection m={m} artifact={a} />);
}

function trustWithProvenance(
  a: ArtifactDetail,
  { entitled = true, published = true } = {},
) {
  const m = {
    ecosystem: catalogEcosystem(a.ecosystem, a.hosted),
    isNpm: false,
    hasPublishedProvenance: published,
    advisoryVerdict: undefined,
    entitled: (feature: string) => entitled && feature === "slsa_provenance",
    entitlements: { isLoading: false, data: { slsa_provenance: entitled } },
  } as unknown as PackageDetailModel;
  return renderWithProviders(<TrustSection m={m} artifact={a} />);
}

describe("build provenance row", () => {
  const slsa = (over: Partial<ArtifactDetail["attestations"]> = {}) =>
    ({
      kind: "slsa_provenance",
      status: "verified",
      reason: "",
      verified_at: NOW_ISO,
      ...over,
    }) as ArtifactDetail["attestations"];

  it.each(["npm", "pypi", "maven"])(
    "hosted %s: a verified bundle names the repository, the builder and the trust root",
    async (ecosystem) => {
      trustWithProvenance(
        detail({
          ecosystem,
          hosted: true,
          attestations: slsa({
            slsa: {
              predicate_type: "https://slsa.dev/provenance/v1",
              builder_id: "https://token.actions.githubusercontent.com",
              source_repository: "https://github.com/acme/widget",
              source_ref: "refs/tags/v1.0.0",
              trust_root: "sigstore_public_good",
            },
          }),
        }),
      );
      expect(await screen.findByText("Build provenance")).toBeInTheDocument();
      expect(
        screen.getByText(
          "Provenance verified for a build from https://github.com/acme/widget.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByText("Verified")).toBeInTheDocument();
      expect(
        screen.getByText("https://token.actions.githubusercontent.com"),
      ).toBeInTheDocument();
      expect(screen.getByText("sigstore_public_good")).toBeInTheDocument();
      expect(screen.queryByText(/didn't verify/)).toBeNull();
    },
  );

  it("a failed bundle shows the reason and the identity it claimed, as unverified", async () => {
    trustWithProvenance(
      detail({
        ecosystem: "pypi",
        hosted: true,
        attestations: slsa({
          status: "failed",
          reason: "certificate chain is not trusted",
          claimed: {
            builder_id: "https://token.actions.githubusercontent.com",
            source_repository: "https://github.com/acme/widget",
            workflow_ref:
              "https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0",
          },
        }),
      }),
    );
    expect(
      await screen.findByText("Provenance verification failed."),
    ).toBeInTheDocument();
    expect(screen.getByText("Failed")).toBeInTheDocument();
    expect(
      screen.getByText("certificate chain is not trusted"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "The bundle states this identity, which Kurra didn't verify.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("https://github.com/acme/widget"),
    ).toBeInTheDocument();
    expect(screen.getByText("Repository")).toBeInTheDocument();
    // A failed bundle has no trust root: nothing was verified against one.
    expect(screen.queryByText("Trust root")).toBeNull();
  });

  it("a failed bundle that stated no identity shows the reason alone", async () => {
    trustWithProvenance(
      detail({
        ecosystem: "maven",
        hosted: true,
        attestations: slsa({ status: "failed", reason: "malformed bundle" }),
      }),
    );
    expect(await screen.findByText("malformed bundle")).toBeInTheDocument();
    expect(screen.queryByText(/didn't verify\./)).toBeNull();
  });

  it("says none was supplied when the file has no bundle", async () => {
    trustWithProvenance(detail({ ecosystem: "maven", hosted: true }));
    expect(await screen.findByText("Build provenance")).toBeInTheDocument();
    expect(
      screen.getByText("No provenance has been supplied for this version."),
    ).toBeInTheDocument();
  });

  it("is locked without the plan", async () => {
    trustWithProvenance(detail({ ecosystem: "pypi", hosted: true }), {
      entitled: false,
    });
    expect(await screen.findByText("Build provenance")).toBeInTheDocument();
    expect(
      screen.getByText("Provenance verification requires the Enterprise plan."),
    ).toBeInTheDocument();
  });

  it("has no row for an ecosystem that does not check a bundle at publish", async () => {
    trustWithProvenance(detail({ ecosystem: "cargo" }), { published: false });
    // The muted signature line stands in for it.
    await screen.findByText("Signature verification");
    expect(screen.queryByText("Build provenance")).toBeNull();
  });
});

describe("registry signature row", () => {
  it("verified: one sentence, with no signing key or last-checked time", async () => {
    trustWithPlan(
      detail({
        registry_signature: {
          state: "verified",
          key_id: "SHA256:DhQ8wR5",
          verified_at: NOW_ISO,
          blocked: false,
        },
      }),
      true,
    );
    expect(await screen.findByText("Registry signature")).toBeInTheDocument();
    expect(
      screen.getByText(
        /signature the registry published for this version was verified/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Allowed")).toBeInTheDocument();
    expect(screen.queryByText("SHA256:DhQ8wR5")).toBeNull();
    expect(screen.queryByText("Signing key")).toBeNull();
    expect(screen.queryByText(/Last checked/)).toBeNull();
  });

  it("hosted file: worded as checked at publish, with the key, and no plan lock", async () => {
    trustWithPlan(
      detail({
        ecosystem: "maven",
        hosted: true,
        registry_signature: {
          state: "verified",
          key_id: "4A5B6C7D",
          verified_at: NOW_ISO,
          blocked: false,
          enforced_at: "publish",
        },
      }),
      false,
    );
    expect(await screen.findByText("Signature at publish")).toBeInTheDocument();
    expect(
      screen.getByText(
        /\.asc signature published with this file was verified against a signing key registered on this registry when it was published/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("4A5B6C7D")).toBeInTheDocument();
    expect(screen.queryByText(/requires the Enterprise plan/)).toBeNull();
    expect(screen.queryByText("Registry signature")).toBeNull();
  });

  // The sentence says what carried the signature: a sidecar file, the package itself, or the SHA256SUMS that lists it.
  it.each([
    [
      "terraform",
      /listed in the version's SHA256SUMS, whose signature was verified.*no signature of its own/,
    ],
    [
      "helm",
      /provenance \(\.prov\) file published with this chart was verified/,
    ],
    [
      "rpm",
      /signature this file carries was verified against a signing key registered on this registry/,
    ],
    [
      "apk",
      /signature this file carries was verified against a signing key registered on this registry/,
    ],
  ])(
    "hosted %s file: says what carried the verified signature",
    async (ecosystem, words) => {
      trustWithPlan(
        detail({
          ecosystem,
          hosted: true,
          registry_signature: {
            state: "verified",
            key_id: "4A5B6C7D",
            verified_at: NOW_ISO,
            blocked: false,
            enforced_at: "publish",
          },
        }),
        false,
      );
      expect(
        await screen.findByText("Signature at publish"),
      ).toBeInTheDocument();
      expect(screen.getByText(words)).toBeInTheDocument();
      expect(screen.getByText("4A5B6C7D")).toBeInTheDocument();
    },
  );

  it.each([
    ["unsigned", /published without a signature/, "Unsigned"],
    ["invalid", /does not verify against the keys registered/, "Invalid"],
    ["unverifiable", /could not be verified/, "Unverified"],
    ["not_recorded", /No signature check was recorded/, "Not checked"],
  ] as const)("hosted file, %s", async (state, words, badge) => {
    trustWithPlan(
      detail({
        ecosystem: "rpm-published",
        registry_signature: { state, blocked: false, enforced_at: "publish" },
      }),
      true,
    );
    expect(await screen.findByText(words)).toBeInTheDocument();
    expect(screen.getByText(badge)).toBeInTheDocument();
  });

  it("is not specific to npm: any ecosystem whose registry signs gets the row", async () => {
    trustWithPlan(
      detail({
        ecosystem: "pypi",
        registry_signature: { state: "verified", blocked: false },
      }),
      true,
    );
    expect(await screen.findByText("Registry signature")).toBeInTheDocument();
  });

  it("without the plan: still shows what was found, and a lock for enforcing it", async () => {
    trustWithPlan(
      detail({
        registry_signature: {
          state: "unsigned",
          reason: "no signature",
          blocked: false,
        },
      }),
      false,
    );
    expect(
      await screen.findByText(
        /registry published no signature for this version/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Unsigned")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Enforcing upstream verification requires the Enterprise plan.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("Blocked")).toBeNull();
  });

  it("with the plan and no policy: no lock, no policy line", async () => {
    trustWithPlan(
      detail({ registry_signature: { state: "unsigned", blocked: false } }),
      true,
    );
    await screen.findByText("Registry signature");
    expect(screen.queryByText(/requires the Enterprise plan/)).toBeNull();
    expect(
      screen.queryByText(/enforced|are blocked|with a warning/),
    ).toBeNull();
  });

  it("blocked by a require policy: the blocked pill, the server's reason and the policy", async () => {
    trustWithPlan(
      detail({
        registry_signature: {
          state: "invalid",
          reason:
            "the signing key had expired by the time this version was published",
          policy: "require",
          blocked: true,
        },
      }),
      true,
    );
    expect(await screen.findByText("Blocked")).toBeInTheDocument();
    expect(
      screen.getByText(
        /signing key had expired by the time this version was published/,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /Versions that are not verified against their upstream are blocked/,
      ),
    ).toBeInTheDocument();
  });

  it("warn policy: a failing signature is flagged but not blocked", async () => {
    trustWithPlan(
      detail({
        registry_signature: {
          state: "invalid",
          policy: "warn",
          blocked: false,
        },
      }),
      true,
    );
    await screen.findByText("Registry signature");
    expect(screen.getByText("Invalid")).toBeInTheDocument();
    expect(screen.queryByText("Blocked")).toBeNull();
    expect(
      screen.getByText(/allowed, with a warning in the log/),
    ).toBeInTheDocument();
  });

  it("cached before signatures were checked: says it is checked on the next pull when the policy will", async () => {
    trustWithPlan(
      detail({
        registry_signature: {
          state: "not_recorded",
          policy: "require",
          blocked: false,
          pending: true,
        },
      }),
      true,
    );
    expect(
      await screen.findByText(/checks it the next time it is pulled/),
    ).toBeInTheDocument();
    expect(screen.getByText("Not checked")).toBeInTheDocument();
    expect(screen.queryByText("Blocked")).toBeNull();
  });

  it("a private registry that signs nothing is skipped, not a failure", async () => {
    trustWithPlan(
      detail({
        registry_signature: { state: "not_applicable", blocked: false },
      }),
      true,
    );
    expect(
      await screen.findByText(
        /publishes no signing keys, so there is nothing to verify/,
      ),
    ).toBeInTheDocument();
    // The advisory row is skipped too, so look inside this row only.
    const row = document.getElementById("registry-signature-panel");
    expect(row).not.toBeNull();
    expect(within(row as HTMLElement).getByText("Skipped")).toBeInTheDocument();
  });

  describe("checksum database scheme (Go)", () => {
    const goDetail = (rs: Omit<RegistrySignature, "scheme">) =>
      detail({
        ecosystem: "go",
        name: "example.com/m",
        path: "zip",
        registry_signature: { scheme: "checksum_database", ...rs },
      });

    it("verified: one plain sentence, with no box naming the log", async () => {
      trustWithPlan(
        goDetail({
          state: "verified",
          key_id: "sum.golang.org",
          blocked: false,
        }),
        true,
      );
      expect(await screen.findByText("Checksum database")).toBeInTheDocument();
      expect(
        screen.getByText("Matches the public checksum database."),
      ).toBeInTheDocument();
      expect(screen.queryByText("sum.golang.org")).toBeNull();
      expect(screen.queryByText("Log")).toBeNull();
      // Not worded as a signature: nobody signed this file.
      expect(screen.queryByText("Registry signature")).toBeNull();
      expect(screen.queryByText("Signing key")).toBeNull();
    });

    it("the policy continues the same sentence instead of standing on its own line", async () => {
      trustWithPlan(
        goDetail({
          state: "invalid",
          policy: "off",
          blocked: false,
        }),
        true,
      );
      expect(
        await screen.findByText(
          "Doesn't match the public checksum database. Upstream verification is checked but not required by your organization or tenant policy.",
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText(/^Policy:/)).toBeNull();
    });

    it("a verified version is one sentence, without the policy", async () => {
      trustWithPlan(
        goDetail({
          state: "verified",
          key_id: "sum.golang.org",
          policy: "off",
          blocked: false,
        }),
        true,
      );
      expect(
        await screen.findByText("Matches the public checksum database."),
      ).toBeInTheDocument();
      expect(screen.queryByText(/checked but not required/)).toBeNull();
    });

    it("a hash that differs is a mismatch with a plain warning, not a missing signature", async () => {
      trustWithPlan(goDetail({ state: "invalid", blocked: false }), true);
      expect(await screen.findByText("Mismatch")).toBeInTheDocument();
      expect(
        screen.getByText("Doesn't match the public checksum database."),
      ).toBeInTheDocument();
      expect(screen.queryByText("Invalid")).toBeNull();
      expect(screen.queryByText("Unsigned")).toBeNull();
    });

    it("a version the log does not list is unverified, never 'unsigned'", async () => {
      trustWithPlan(goDetail({ state: "unsigned", blocked: false }), true);
      expect(await screen.findByText("Unverified")).toBeInTheDocument();
      expect(screen.queryByText("Unsigned")).toBeNull();
    });

    it("a private registry is skipped with the right reason", async () => {
      trustWithPlan(
        goDetail({ state: "not_applicable", blocked: false }),
        true,
      );
      expect(
        await screen.findByText("Not listed in a public checksum database."),
      ).toBeInTheDocument();
    });

    it("cached before it was checked: says it is checked on the next pull when the policy will", async () => {
      trustWithPlan(
        goDetail({
          state: "not_recorded",
          pending: true,
          policy: "require",
          blocked: false,
        }),
        true,
      );
      expect(
        await screen.findByText(
          /^Cached before it was checked against the checksum database\. It is checked on its next pull\./,
        ),
      ).toBeInTheDocument();
    });

    it("a block under the policy shows the blocked pill like any other scheme", async () => {
      trustWithPlan(
        goDetail({ state: "invalid", policy: "require", blocked: true }),
        true,
      );
      expect(await screen.findByText("Blocked")).toBeInTheDocument();
    });
  });

  describe("attestation scheme (PyPI)", () => {
    const pypiDetail = (rs: Omit<RegistrySignature, "scheme">) =>
      detail({
        ecosystem: "pypi",
        name: "pip",
        registry_signature: { scheme: "attestation", ...rs },
      });

    it("verified: says the file is attested in plain words, with no publisher or key", async () => {
      trustWithPlan(
        pypiDetail({
          state: "verified",
          key_id:
            "https://github.com/pypa/pip/.github/workflows/release.yml@refs/tags/25.2",
          blocked: false,
        }),
        true,
      );
      expect(
        await screen.findByText("Publisher attestation"),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          "A signed attestation shows this exact file was built and published by its publisher.",
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText("Publisher")).toBeNull();
      expect(screen.queryByText(/pypa\/pip\/.github/)).toBeNull();
      expect(screen.queryByText("Registry signature")).toBeNull();
      expect(screen.queryByText("Signing key")).toBeNull();
    });

    it("a version with no attestation is 'No attestation', not 'Unsigned'", async () => {
      trustWithPlan(pypiDetail({ state: "unsigned", blocked: false }), true);
      expect(await screen.findByText("No attestation")).toBeInTheDocument();
      expect(screen.queryByText("Unsigned")).toBeNull();
    });

    it("npm shows the build attestation as its own row beside the registry signature, each with its own policy", async () => {
      trustWithPlan(
        detail({
          ecosystem: "npm",
          registry_signature: {
            state: "invalid",
            policy: "require",
            blocked: false,
          },
          upstream_attestation: {
            scheme: "attestation",
            state: "unsigned",
            policy: "warn",
            blocked: false,
          },
        }),
        false,
      );
      expect(await screen.findByText("Registry signature")).toBeInTheDocument();
      expect(screen.getByText("Publisher attestation")).toBeInTheDocument();
      const att = within(
        document.getElementById("upstream-attestation-panel") as HTMLElement,
      );
      const sig = within(
        document.getElementById("registry-signature-panel") as HTMLElement,
      );
      // Each row speaks of its own policy and its own plan lock.
      expect(
        att.getByText(/build attestation is not accepted/),
      ).toBeInTheDocument();
      expect(
        sig.getByText(/not verified against their upstream are blocked/),
      ).toBeInTheDocument();
      expect(
        att.getByText(/Enforcing build attestations requires/),
      ).toBeInTheDocument();
      expect(
        sig.getByText(/Enforcing upstream verification requires/),
      ).toBeInTheDocument();
    });

    it("says why the policy refused a version: the publisher is not allowed", async () => {
      trustWithPlan(
        pypiDetail({
          state: "verified",
          key_id:
            "https://github.com/stranger/app/.github/workflows/r.yml@refs/tags/v1",
          policy: "require",
          blocked: true,
          policy_reason:
            "the build attestation is from https://github.com/stranger/app/.github/workflows/r.yml@refs/tags/v1, which the attestation policy does not allow",
        }),
        true,
      );
      expect(await screen.findByText("Blocked")).toBeInTheDocument();
      expect(screen.getByText(/does not allow/)).toBeInTheDocument();
      expect(
        screen.getByText(/Versions whose build attestation/),
      ).toBeInTheDocument();
    });

    it("a failed attestation says the file is not what was attested", async () => {
      trustWithPlan(pypiDetail({ state: "invalid", blocked: false }), true);
      expect(
        await screen.findByText(/not what the publisher attested/),
      ).toBeInTheDocument();
    });
  });

  it("replaces the generic 'no signature' line, which stays for a package with no registry signature", async () => {
    const { unmount } = trustWithPlan(
      detail({ registry_signature: { state: "verified", blocked: false } }),
      true,
    );
    await screen.findByText("Registry signature");
    expect(
      screen.queryByText(/didn't verify a signature for this package/),
    ).toBeNull();
    unmount();

    trustWithPlan(detail(), true);
    expect(
      await screen.findByText(/didn't verify a signature for this package/),
    ).toBeInTheDocument();
    expect(screen.queryByText("Registry signature")).toBeNull();
  });
});
