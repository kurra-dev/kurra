import { describe, expect, it } from "vitest";

import { APP_BASE } from "../../lib/paths";
import type { SigningKey } from "../../lib/types-registries";
import {
  findSigningKey,
  hostedKeyUrl,
  registryIdOfStorageKey,
  signingKeyName,
  signingKeyTypesFor,
  signingKeysApply,
  sortSigningKeys,
} from "./signing-keys-model";

const key = (over: Partial<SigningKey> & { id: string }): SigningKey => ({
  tenant_id: "t1",
  registry_id: "r1",
  key_type: "openpgp",
  label: "",
  public_key: "",
  fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
  key_id: "CF4EC4E63970F1E1",
  algorithm: "RSA",
  bits: 4096,
  created_at_key: "2026-01-01T00:00:00Z",
  expires_at_key: null,
  added_by: "u1",
  added_at: "2026-02-01T00:00:00Z",
  revoked_at: null,
  ...over,
});

describe("which registries take signing keys", () => {
  it("takes every hosted registry", () => {
    for (const ecosystem of [
      "npm",
      "pypi",
      "maven",
      "terraform",
      "go",
      "docker",
    ])
      expect(signingKeysApply({ kind: "hosted", ecosystem })).toBe(true);
  });
  it("takes a mirror only where the upstream publishes no key list of its own", () => {
    for (const ecosystem of ["apt", "rpm", "apk", "maven", "helm", "docker"])
      expect(signingKeysApply({ kind: "mirror", ecosystem })).toBe(true);
    for (const ecosystem of [
      "npm",
      "pypi",
      "nuget",
      "go",
      "cargo",
      "terraform",
    ])
      expect(signingKeysApply({ kind: "mirror", ecosystem })).toBe(false);
  });
});

describe("which kinds of key a registry takes", () => {
  const types = (
    kind: "hosted" | "mirror",
    ecosystem: string,
    addressing: "path" | "hostname" = "path",
  ) => signingKeyTypesFor({ kind, ecosystem, addressing });

  it("takes RSA keys only on apk, hosted or mirrored", () => {
    expect(types("hosted", "apk")).toEqual(["rsa"]);
    expect(types("mirror", "apk")).toEqual(["rsa"]);
  });
  it("takes cosign keys and Notation certificates only on a Docker mirror", () => {
    expect(types("mirror", "docker", "hostname")).toEqual([
      "cosign",
      "notation",
    ]);
    expect(types("hosted", "docker", "hostname")).toEqual(["openpgp"]);
  });
  it("adds image keys to a Helm mirror only when it is an OCI registry", () => {
    expect(types("mirror", "helm", "hostname")).toEqual([
      "openpgp",
      "cosign",
      "notation",
    ]);
    expect(types("mirror", "helm", "path")).toEqual(["openpgp"]);
  });
  it("takes OpenPGP keys everywhere else", () => {
    for (const ecosystem of ["maven", "apt", "rpm", "terraform", "npm"])
      expect(types("hosted", ecosystem)).toEqual(["openpgp"]);
  });
});

describe("finding the key a verified file names", () => {
  const keys = [
    key({ id: "a", label: "release" }),
    key({
      id: "b",
      fingerprint: "B0A76B47127C120BE8B01EAFC46F11BF730DDF94",
      key_id: "C46F11BF730DDF94",
      label: "corp@example.com-5f3a9c10.rsa.pub",
    }),
  ];
  it("matches the full fingerprint, the long key id and the label, ignoring case and spaces", () => {
    expect(
      findSigningKey(keys, "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1")?.id,
    ).toBe("a");
    expect(findSigningKey(keys, "cf4e c4e6 3970 f1e1")?.id).toBe("a");
    expect(findSigningKey(keys, "corp@example.com-5f3a9c10.rsa.pub")?.id).toBe(
      "b",
    );
  });
  it("matches the tail of a fingerprint only from 16 digits", () => {
    expect(findSigningKey(keys, "4EA45927CF4EC4E63970F1E1")?.id).toBe("a");
    expect(findSigningKey(keys, "3970F1E1")).toBeUndefined();
  });
  it("finds nothing for an unknown or empty id", () => {
    expect(findSigningKey(keys, "FFFFFFFFFFFFFFFF")).toBeUndefined();
    expect(findSigningKey(keys, "")).toBeUndefined();
    expect(findSigningKey(keys, undefined)).toBeUndefined();
  });
});

describe("listing keys", () => {
  it("puts active keys first, then revoked ones, newest first within each", () => {
    const sorted = sortSigningKeys([
      key({ id: "old", added_at: "2026-01-01T00:00:00Z" }),
      key({
        id: "revoked",
        revoked_at: "2026-03-01T00:00:00Z",
        added_at: "2026-06-01T00:00:00Z",
      }),
      key({ id: "new", added_at: "2026-05-01T00:00:00Z" }),
    ]);
    expect(sorted.map((k) => k.id)).toEqual(["new", "old", "revoked"]);
  });
  it("names a key by its label, else its key id", () => {
    expect(signingKeyName({ label: "release", key_id: "CF4E" })).toBe(
      "release",
    );
    expect(signingKeyName({ label: "", key_id: "CF4E" })).toBe("CF4E");
  });
});

describe("the registry a stored file belongs to", () => {
  const id = "bb45ff9b-d0da-4771-99dd-b9af5a0b5feb";
  it("reads it from the front of the storage key", () => {
    expect(registryIdOfStorageKey(`${id}/oci/blobs/e909bc6a`)).toBe(id);
  });
  it("gives nothing for a key that does not begin with a registry id", () => {
    expect(registryIdOfStorageKey("k1/maven/file")).toBeUndefined();
    expect(registryIdOfStorageKey("")).toBeUndefined();
    expect(registryIdOfStorageKey(undefined)).toBeUndefined();
  });
  it("links to a hosted registry's Edit page with the key marked", () => {
    expect(hostedKeyUrl(id, "k 1")).toBe(
      `${APP_BASE}/registry/hosted?edit=${id}&key=k%201`,
    );
  });
});
