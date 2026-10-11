import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// A production build skips Lingui's built-in compiler, so a message that is not in a catalog (every message in the
// source locale) printed its raw ICU text. Lingui decides this when its module loads, so each test loads a fresh
// copy under NODE_ENV=production, as the built app runs.
async function freshI18n(withCompiler: boolean) {
  vi.stubEnv("NODE_ENV", "production");
  vi.resetModules();
  const { i18n } = await import("@lingui/core");
  if (withCompiler) {
    const { compileMessage } = await import(
      "@lingui/message-utils/compileMessage"
    );
    i18n.setMessagesCompiler(compileMessage);
  }
  i18n.loadAndActivate({ locale: "en", messages: {} });
  return i18n;
}

const PLURAL = "{n, plural, one {# day} other {# days}} left for {tenant}";

describe("messages without a compiled catalog entry", () => {
  beforeEach(() => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
  });
  afterEach(() => {
    vi.unstubAllEnvs();
    vi.restoreAllMocks();
  });

  it("control: a production build prints the raw ICU text with no compiler", async () => {
    const i18n = await freshI18n(false);
    expect(
      i18n._({
        id: "compiler.test.control",
        message: PLURAL,
        values: { n: 2, tenant: "acme" },
      }),
    ).toBe(PLURAL);
  });

  it("the provider's module registers the compiler that fixes it", async () => {
    vi.stubEnv("NODE_ENV", "production");
    vi.resetModules();
    await import("./compiler");
    const { i18n } = await import("@lingui/core");
    i18n.loadAndActivate({ locale: "en", messages: {} });
    expect(
      i18n._({
        id: "compiler.test.placeholder",
        message: "Registry {tenant} is ready",
        values: { tenant: "acme" },
      }),
    ).toBe("Registry acme is ready");
    expect(
      i18n._({
        id: "compiler.test.plural",
        message: PLURAL,
        values: { n: 1, tenant: "acme" },
      }),
    ).toBe("1 day left for acme");
    expect(
      i18n._({
        id: "compiler.test.plural",
        message: PLURAL,
        values: { n: 1204, tenant: "acme" },
      }),
    ).toBe("1,204 days left for acme");
  });
});
