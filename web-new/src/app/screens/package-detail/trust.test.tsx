import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { LiveRegionProvider } from "@/components/live-region";
import { OverlayStack } from "@/components/overlay-stack";
import { TooltipProvider } from "@/components/tooltip";

import { HashItem } from "./parts";
import { governanceKind } from "./trust";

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
          <HashItem term="SHA-256" value={"sha256:" + "a".repeat(64)} noun="SHA-256" />
        </dl>
      </TooltipProvider>
        </LiveRegionProvider>
      </OverlayStack>,
    );
    const btn = screen.getByRole("button", { name: /copy sha-256/i });
    expect(btn.className).toContain("pointer-coarse:min-target-touch");
  });
});
