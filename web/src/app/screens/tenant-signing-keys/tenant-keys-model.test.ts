import { describe, expect, it } from "vitest";

import { APP_BASE } from "../../lib/paths";
import type {
  TenantSigningKey,
  TenantSigningKeyRegistry,
} from "../../lib/types-registries";
import { registryKeysUrl } from "../registry-common/signing-keys-model";
import {
  findTenantKey,
  liveRegistrations,
  matchesTenantKeyQuery,
  sortTenantKeys,
  tenantKeyName,
  tenantKeyStatus,
  toRow,
} from "./tenant-keys-model";

const on = (
  over: Partial<TenantSigningKeyRegistry> & { key_id: string },
): TenantSigningKeyRegistry => ({
  registry_id: "r1",
  kind: "hosted",
  ecosystem: "maven",
  slug: "internal",
  display_name: "Internal",
  label: "",
  added_at: "2026-02-01T00:00:00Z",
  revoked_at: null,
  ...over,
});

const key = (
  over: Partial<TenantSigningKey> & { registries: TenantSigningKeyRegistry[] },
): TenantSigningKey => ({
  fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
  key_id: "CF4EC4E63970F1E1",
  key_type: "openpgp",
  algorithm: "RSA",
  bits: 4096,
  expires_at_key: null,
  ...over,
});

describe("tenantKeyName", () => {
  it("is the first label a registry gave the key, else its key id", () => {
    expect(
      tenantKeyName(
        key({
          registries: [
            on({ key_id: "a" }),
            on({ key_id: "b", label: "release" }),
          ],
        }),
      ),
    ).toBe("release");
    expect(tenantKeyName(key({ registries: [on({ key_id: "a" })] }))).toBe(
      "CF4EC4E63970F1E1",
    );
  });
});

describe("tenantKeyStatus", () => {
  const now = Date.parse("2026-06-01T00:00:00Z");
  const revoked = "2026-05-01T00:00:00Z";

  it("is active while one registry still trusts the key", () => {
    const k = key({
      registries: [
        on({ key_id: "a", revoked_at: revoked }),
        on({ key_id: "b" }),
      ],
    });
    expect(tenantKeyStatus(k, now)).toBe("active");
    expect(liveRegistrations(k).map((r) => r.key_id)).toEqual(["b"]);
  });

  it("is revoked once every registration is", () => {
    expect(
      tenantKeyStatus(
        key({ registries: [on({ key_id: "a", revoked_at: revoked })] }),
        now,
      ),
    ).toBe("revoked");
  });

  it("is expired when the key's own validity ended", () => {
    expect(
      tenantKeyStatus(
        key({
          expires_at_key: "2026-01-01T00:00:00Z",
          registries: [on({ key_id: "a" })],
        }),
        now,
      ),
    ).toBe("expired");
  });

  it("is revoked, not expired, when it is both", () => {
    expect(
      tenantKeyStatus(
        key({
          expires_at_key: "2026-01-01T00:00:00Z",
          registries: [on({ key_id: "a", revoked_at: revoked })],
        }),
        now,
      ),
    ).toBe("revoked");
  });
});

describe("sortTenantKeys", () => {
  it("puts active keys first, then expired, then revoked, each by name", () => {
    const now = Date.parse("2026-06-01T00:00:00Z");
    const active = (label: string, fingerprint: string) =>
      key({ fingerprint, registries: [on({ key_id: fingerprint, label })] });
    const sorted = sortTenantKeys(
      [
        key({
          fingerprint: "R",
          registries: [
            on({
              key_id: "r",
              label: "a-revoked",
              revoked_at: "2026-05-01T00:00:00Z",
            }),
          ],
        }),
        active("zeta", "Z"),
        key({
          fingerprint: "E",
          expires_at_key: "2026-01-01T00:00:00Z",
          registries: [on({ key_id: "e", label: "expired" })],
        }),
        active("alpha", "A"),
      ],
      now,
    );
    expect(sorted.map((k) => k.fingerprint)).toEqual(["A", "Z", "E", "R"]);
  });
});

describe("matchesTenantKeyQuery", () => {
  const k = key({
    registries: [
      on({ key_id: "a", label: "release" }),
      on({ key_id: "b", display_name: "Debian", slug: "deb-main" }),
    ],
  });

  it("matches everything for empty text", () => {
    expect(matchesTenantKeyQuery(k, undefined)).toBe(true);
    expect(matchesTenantKeyQuery(k, "  ")).toBe(true);
  });

  it("finds the key by name, key id or fingerprint without regard to case", () => {
    expect(matchesTenantKeyQuery(k, "REL")).toBe(true);
    expect(matchesTenantKeyQuery(k, "cf4ec4e6")).toBe(true);
    expect(matchesTenantKeyQuery(k, "dab19c6c")).toBe(true);
  });

  it("finds a fingerprint pasted in groups of four", () => {
    expect(
      matchesTenantKeyQuery(k, "DAB1 9C6C 133B A219 4EA4 5927 CF4E C4E6"),
    ).toBe(true);
  });

  it("finds the key by the name or slug of a registry it is on", () => {
    expect(matchesTenantKeyQuery(k, "debian")).toBe(true);
    expect(matchesTenantKeyQuery(k, "deb-main")).toBe(true);
  });

  it("rejects text that is nowhere on the key", () => {
    expect(matchesTenantKeyQuery(k, "terraform")).toBe(false);
  });
});

describe("findTenantKey and toRow", () => {
  it("finds a key by fingerprint without case or spaces, and ignores an empty value", () => {
    const k = key({ registries: [on({ key_id: "a" })] });
    expect(
      findTenantKey([k], " dab19c6c133ba2194ea45927cf4ec4e63970f1e1 ")?.key_id,
    ).toBe("CF4EC4E63970F1E1");
    expect(findTenantKey([k], "nope")).toBeUndefined();
    expect(findTenantKey([k], undefined)).toBeUndefined();
  });

  it("gives a row an id made of the key's type and fingerprint", () => {
    expect(toRow(key({ registries: [] })).id).toBe(
      "openpgp/DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
    );
  });
});

describe("registryKeysUrl", () => {
  it("opens a registry's keys on its Edit page, on the list its kind belongs to", () => {
    expect(registryKeysUrl("hosted", "r 1")).toBe(
      `${APP_BASE}/registry/hosted?edit=r%201`,
    );
    expect(registryKeysUrl("mirror", "r1", "k1")).toBe(
      `${APP_BASE}/registry/mirrors?edit=r1&key=k1`,
    );
  });
});
