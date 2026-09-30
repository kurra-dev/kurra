import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { LiveRegionProvider } from "@/components/live-region";
import { OverlayStack } from "@/components/overlay-stack";
import { TooltipProvider } from "@/components/tooltip";

import { HashItem } from "./parts";
import { governanceEntries } from "./governance-entries";
import { governanceKind } from "./trust";
import { VersionRow } from "./version-controls";

describe("governanceKind", () => {
  it("shows the override chip only for a real manual override", () => {
    expect(governanceKind("manual")).toBe("Manual override");
  });
  it("labels an automated decision as automated, not as an override", () => {
    expect(governanceKind("automated")).toBe("Automated");
  });
  it("shows no chip for the default allow or an absent source", () => {
    expect(governanceKind("allow")).toBeUndefined();
    expect(governanceKind(undefined)).toBeUndefined();
  });
});

describe("detail copy controls (G-21)", () => {
  it("reach the 44px touch target under pointer: coarse", () => {
    render(
      <OverlayStack pathname="/">
        <LiveRegionProvider>
          <TooltipProvider>
            <dl>
              <HashItem
                term="SHA-256"
                value={"sha256:" + "a".repeat(64)}
                noun="SHA-256"
              />
            </dl>
          </TooltipProvider>
        </LiveRegionProvider>
      </OverlayStack>,
    );
    const btn = screen.getByRole("button", { name: /copy sha-256/i });
    expect(btn.className).toContain("pointer-coarse:min-target-touch");
  });
});

describe("governanceEntries", () => {
  it("offers Quarantine and Block on an allowed package, block in danger", () => {
    const e = governanceEntries(
      { decision: "allow", source: "allow" },
      "version",
    );
    expect(e.map((x) => x.label)).toEqual([
      "Quarantine version…",
      "Block version…",
    ]);
    expect(e.map((x) => !!x.danger)).toEqual([false, true]);
  });
  it("offers Escalate and Clear on a manual quarantine", () => {
    const e = governanceEntries(
      { decision: "quarantine", source: "manual" },
      "version",
    );
    expect(e.map((x) => x.action)).toEqual(["escalate", "clear"]);
  });
  it("offers only Clear on a manual block and nothing on an automated block", () => {
    expect(
      governanceEntries({ decision: "block", source: "manual" }, "version").map(
        (x) => x.action,
      ),
    ).toEqual(["clear"]);
    expect(
      governanceEntries({ decision: "block", source: "automated" }, "version"),
    ).toEqual([]);
  });
});

describe("VersionRow", () => {
  const item = (label: string) => [{ key: label, label }];
  const row = (label: string, headerVersion?: string) =>
    render(
      <OverlayStack pathname="/">
        <LiveRegionProvider>
          <TooltipProvider>
            <VersionRow
              label="Version"
              items={item(label)}
              value={label}
              placeholder="Select"
              onSelect={() => undefined}
              headerVersion={headerVersion}
            />
          </TooltipProvider>
        </LiveRegionProvider>
      </OverlayStack>,
    );
  it("does not repeat a lone version the header already shows", () => {
    row("4.17.21", "4.17.21");
    expect(screen.queryByText("4.17.21")).toBeNull();
  });
  it("does not repeat it with a file count either", () => {
    row("2.10.1 (3 files)", "2.10.1");
    expect(screen.queryByText(/2\.10\.1/)).toBeNull();
  });
  it("still shows a lone item when the header has another version", () => {
    row("4.17.21", "9.9.9");
    expect(screen.getByText("4.17.21")).toBeInTheDocument();
  });
});
