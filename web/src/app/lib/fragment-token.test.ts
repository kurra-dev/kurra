import { describe, expect, it } from "vitest";

import { readFragmentToken } from "./fragment-token";

describe("readFragmentToken", () => {
  it("reads the token from the fragment", () => {
    expect(readFragmentToken("#token=abc.def_-")).toBe("abc.def_-");
    expect(readFragmentToken("token=abc")).toBe("abc");
  });

  it("decodes what the server escaped", () => {
    expect(readFragmentToken("#token=a%2Bb%2Fc%3Dd")).toBe("a+b/c=d");
  });

  it("is empty when there is no token", () => {
    expect(readFragmentToken("")).toBe("");
    expect(readFragmentToken("#")).toBe("");
    expect(readFragmentToken("#other=1")).toBe("");
  });
});
