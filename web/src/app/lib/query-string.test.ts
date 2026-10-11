import { describe, expect, it } from "vitest";

import { queryString } from "./query-string";

describe("queryString", () => {
  it("is empty when nothing is set", () => {
    expect(queryString({})).toBe("");
    expect(queryString({ a: undefined, b: "", c: null })).toBe("");
  });

  it("writes scalars and leaves out undefined, null and empty values", () => {
    expect(queryString({ limit: 50, q: "left pad", cursor: undefined })).toBe(
      "?limit=50&q=left+pad",
    );
    expect(queryString({ on: true, off: false })).toBe("?on=true&off=false");
    expect(queryString({ zero: 0 })).toBe("?zero=0");
  });

  it("repeats the key for an array and skips empty members", () => {
    expect(queryString({ role: ["admin", "", "reader"] })).toBe(
      "?role=admin&role=reader",
    );
    expect(queryString({ role: [] })).toBe("");
  });

  it("escapes what needs it", () => {
    expect(queryString({ q: "a&b=c" })).toBe("?q=a%26b%3Dc");
  });
});
