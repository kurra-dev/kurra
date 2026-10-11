import { describe, expect, it } from "vitest";

import type { UpstreamCredential } from "../../lib/types-registries";
import { reg } from "../registry-common/registries-stub";
import {
  activeUses,
  mirrorLink,
  mirrorUseLabel,
  serverSendsUsage,
  usageFromCredentials,
} from "./credentials-model";

const cred = (
  id: string,
  registries?: { id: string; state: "active" | "removed" | "purged" }[],
) =>
  ({
    id,
    tenant_id: "t1",
    name: id,
    scheme: "bearer" as const,
    created_at: "2026-03-01T10:00:00Z",
    updated_at: "2026-03-01T10:00:00Z",
    secret_rotated_at: "2026-03-01T10:00:00Z",
    // An older server sends no usage, which the types do not allow for.
    ...(registries ? { registries, used_by_count: registries.length } : {}),
  }) as UpstreamCredential;

describe("serverSendsUsage", () => {
  it("is true only when every credential carries the list, and an empty list proves nothing", () => {
    expect(serverSendsUsage([])).toBe(false);
    expect(serverSendsUsage([cred("a", [])])).toBe(true);
    expect(serverSendsUsage([cred("a", []), cred("b")])).toBe(false);
    expect(serverSendsUsage([cred("a")])).toBe(false);
  });
});

describe("usageFromCredentials", () => {
  it("names the active ones it can, orders active first, and keeps removed and purged with their state", () => {
    const usage = usageFromCredentials(
      [
        cred("c1", [
          { id: "gone", state: "purged" },
          { id: "z", state: "active" },
          { id: "a", state: "active" },
          { id: "old", state: "removed" },
        ]),
        cred("c2", []),
      ],
      [
        reg({ id: "a", display_name: "Alpha", ecosystem: "pypi" }),
        reg({ id: "z", display_name: "Zed" }),
      ],
    );
    const list = usage.get("c1")!;
    expect(list.map((m) => m.id)).toEqual(["a", "z", "old", "gone"]);
    expect(list[0]).toMatchObject({ name: "Alpha", ecosystem: "pypi" });
    expect(list[2]).toEqual({ id: "old", state: "removed" });
    expect(usage.get("c2")).toEqual([]);
    expect(activeUses(list)).toBe(2);
    expect(activeUses(undefined)).toBe(0);
  });

  it("labels an unnamed mirror by a short id", () => {
    const fallback = (id: string) => `Mirror ${id.slice(0, 8)}`;
    expect(
      mirrorUseLabel({ id: "0123456789abcdef", state: "removed" }, fallback),
    ).toBe("Mirror 01234567");
    expect(
      mirrorUseLabel({ id: "x", state: "active", name: "Named" }, fallback),
    ).toBe("Named");
  });

  it("links a removed mirror with its state so the Mirrors page can find it", () => {
    expect(mirrorLink("/m", { id: "a b", state: "removed" })).toBe(
      "/m?mirror=a%20b&state=removed",
    );
    expect(mirrorLink("/m", { id: "a", state: "active" })).toBe("/m?mirror=a");
  });
});
