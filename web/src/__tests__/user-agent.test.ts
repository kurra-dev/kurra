import { describe, expect, it } from "vitest";

import { describeUserAgent } from "@/lib/user-agent";

describe("describeUserAgent", () => {
  it("labels Chrome on macOS", () => {
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
      ),
    ).toBe("Chrome on macOS");
  });

  it("labels Safari on iOS", () => {
    expect(
      describeUserAgent(
        "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1",
      ),
    ).toBe("Safari on iOS");
  });

  it("labels Firefox on Windows", () => {
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:121.0) Gecko/20100101 Firefox/121.0",
      ),
    ).toBe("Firefox on Windows");
  });

  it("falls back to the raw string rather than guessing", () => {
    expect(describeUserAgent("some-cli/1.0")).toBe("some-cli/1.0");
  });

  it("falls back to a placeholder for an empty user agent", () => {
    expect(describeUserAgent("")).toBe("Unknown device");
  });
});
