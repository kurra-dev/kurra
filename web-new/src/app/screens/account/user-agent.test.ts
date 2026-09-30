import { describe, expect, it } from "vitest";

import { describeUserAgent } from "./user-agent";

describe("describeUserAgent", () => {
  it("names browser and OS", () => {
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
      ),
    ).toBe("Chrome on macOS");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0",
      ),
    ).toBe("Firefox on Windows");
  });
  it("falls back to the raw value, or a named unknown device", () => {
    expect(describeUserAgent("curl/8.0")).toBe("curl/8.0");
    expect(describeUserAgent("")).toBe("Unknown device");
    expect(describeUserAgent("", "Unbekannt")).toBe("Unbekannt");
  });
});
