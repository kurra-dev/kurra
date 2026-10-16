import { describe, expect, it } from "vitest";

import { Route } from "./_authenticated.packages.index";

const validate = (search: Record<string, unknown>) =>
  (
    Route.options.validateSearch as (
      s: Record<string, unknown>,
    ) => Record<string, unknown>
  )(search);

describe("the packages route's search", () => {
  it("carries hosted as the URL says it, true or the string true", () => {
    expect(validate({ ecosystem: "npm", hosted: true, name: "x" })).toEqual(
      expect.objectContaining({ ecosystem: "npm", hosted: true, name: "x" }),
    );
    expect(validate({ ecosystem: "npm", hosted: "true", name: "x" })).toEqual(
      expect.objectContaining({ ecosystem: "npm", hosted: true }),
    );
  });

  it("leaves hosted out for a mirror's package, whatever else is there", () => {
    expect(validate({ ecosystem: "npm", name: "x" }).hosted).toBeUndefined();
    expect(
      validate({ ecosystem: "npm", hosted: "false", name: "x" }).hosted,
    ).toBeUndefined();
  });

  it("reads a link made before the URL had hosted, which named the catalog's id", () => {
    expect(validate({ ecosystem: "maven-published", name: "g:a" })).toEqual(
      expect.objectContaining({ ecosystem: "maven", hosted: true, name: "g:a" }),
    );
  });

  it("passes the rest through and drops what is empty", () => {
    expect(
      validate({ q: "ecosystem:npm hosted:true", version: "", path: "p" }),
    ).toEqual({
      ecosystem: undefined,
      hosted: undefined,
      name: undefined,
      version: undefined,
      path: "p",
      storage_key: undefined,
      q: "ecosystem:npm hosted:true",
    });
  });
});
