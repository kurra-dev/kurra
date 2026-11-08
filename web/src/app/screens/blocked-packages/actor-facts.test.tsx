import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { DescriptionList } from "@/components/description-list";
import { renderWithProviders } from "@/test/render";

import type { BlockedEntry } from "../../lib/types-blocked";
import { ActorFacts } from "./actor-facts";
import { blockedBy, unblockedBy } from "./blocked-logic";

const entry = (extra: Partial<BlockedEntry> = {}): BlockedEntry => ({
  id: "e1",
  tenant_id: "t1",
  ecosystem: "npm",
  hosted: false,
  name: "left-pad",
  version: "1.0.0",
  gate: "governance",
  status: "active",
  block_count: 1,
  first_blocked_at: "2026-10-01T00:00:00Z",
  last_blocked_at: "2026-10-02T00:00:00Z",
  reasons: [],
  reference_ids: [],
  ...extra,
});

/** The value shown beside a drawer label. */
function factText(term: string): string {
  const dt = screen.getByText(term, { selector: "dt" });
  return dt.nextElementSibling?.textContent ?? "";
}

function renderFacts(e: BlockedEntry) {
  renderWithProviders(
    <DescriptionList variant="stacked">
      <ActorFacts entry={e} />
    </DescriptionList>,
  );
}

describe("blockedBy", () => {
  it("names the person behind a manual block, by name before id", () => {
    expect(
      blockedBy(
        entry({ blocked_by_id: "u1", blocked_by_name: "alice@example.com" }),
      ),
    ).toEqual({ who: { kind: "person", label: "alice@example.com" } });
    expect(blockedBy(entry({ blocked_by_id: "u1" }))).toEqual({
      who: { kind: "person", label: "u1" },
    });
  });

  it("does not guess for a manual block with nobody recorded", () => {
    expect(blockedBy(entry())).toEqual({ who: { kind: "unknown" } });
  });

  it("credits a policy for an automated gate", () => {
    expect(blockedBy(entry({ gate: "advisory" }))).toEqual({
      who: { kind: "policy" },
    });
  });
});

describe("unblockedBy", () => {
  it("is absent while the block applies", () => {
    expect(unblockedBy(entry({ resolved_by_id: "u1" }))).toBeUndefined();
  });

  it("names the person and what they did", () => {
    expect(
      unblockedBy(
        entry({
          status: "resolved",
          resolved_by_id: "u2",
          resolved_by_name: "bob@example.com",
          resolution: "block_removed",
        }),
      ),
    ).toEqual({
      who: { kind: "person", label: "bob@example.com" },
      cause: "block_removed",
    });
  });

  it("says the system did it and why", () => {
    expect(
      unblockedBy(
        entry({
          gate: "min_age",
          status: "resolved",
          resolution: "release_age",
        }),
      ),
    ).toEqual({ who: { kind: "automatic" }, cause: "release_age" });
    expect(
      unblockedBy(
        entry({ gate: "advisory", status: "excepted", resolution: "recheck" }),
      ),
    ).toEqual({ who: { kind: "automatic" }, cause: "auto_recheck_excepted" });
  });

  it("does not guess for an entry changed before this was recorded", () => {
    expect(unblockedBy(entry({ status: "resolved" }))).toEqual({
      who: { kind: "unknown" },
    });
  });
});

describe("ActorFacts", () => {
  it("shows who blocked and who cleared a manual block", () => {
    renderFacts(
      entry({
        status: "resolved",
        blocked_by_id: "u1",
        blocked_by_name: "alice@example.com",
        resolved_by_id: "u2",
        resolved_by_name: "bob@example.com",
        resolution: "block_removed",
      }),
    );
    expect(factText("Blocked by")).toBe("alice@example.com");
    expect(factText("Unblocked by")).toBe(
      "bob@example.comCleared the manual block.",
    );
  });

  it("shows an automated block lifted automatically", () => {
    renderFacts(
      entry({ gate: "advisory", status: "resolved", resolution: "recheck" }),
    );
    expect(factText("Blocked by")).toBe("Policy, automatically");
    expect(factText("Unblocked by")).toBe(
      "AutomaticallyA scheduled re-check found it is no longer refused.",
    );
  });

  it("shows a person's exception", () => {
    renderFacts(
      entry({
        gate: "license",
        status: "excepted",
        resolved_by_id: "service_principal:sp1",
        resolution: "exception",
      }),
    );
    expect(factText("Unblocked by")).toBe(
      "service_principal:sp1Added an exception.",
    );
  });

  it("says not recorded for older entries and hides Unblocked by while active", () => {
    renderFacts(entry({ status: "resolved" }));
    expect(factText("Blocked by")).toBe("Not recorded");
    expect(factText("Unblocked by")).toBe("Not recorded");
  });

  it("has no Unblocked by while the block applies", () => {
    renderFacts(entry({ gate: "advisory" }));
    expect(screen.queryByText("Unblocked by")).toBeNull();
  });
});
