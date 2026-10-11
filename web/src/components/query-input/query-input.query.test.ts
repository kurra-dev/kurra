import { describe, expect, it } from "vitest";

import {
  parseTokens,
  removeToken,
  runAt,
  runs,
  segment,
  tokenize,
  type QueryQualifier,
} from "./query-input.query";

const Q: QueryQualifier[] = [
  { key: "ecosystem", label: "Ecosystem", negatable: true },
  { key: "size", label: "Size", isValid: (v) => /^[<>]?\d+(kb|mb)?$/i.test(v) },
  { key: "path", label: "Path" },
];

describe("tokenize", () => {
  it("splits on whitespace and keeps offsets exact", () => {
    expect(tokenize("a  b\tc")).toEqual([
      { start: 0, end: 1, raw: "a", complete: true },
      { start: 3, end: 4, raw: "b", complete: true },
      { start: 5, end: 6, raw: "c", complete: true },
    ]);
  });
  it("keeps a quoted span together and marks an unclosed quote incomplete", () => {
    expect(tokenize('path:"a b" x')[0]?.raw).toBe('path:"a b"');
    const open = tokenize('path:"a b');
    expect(open).toHaveLength(1);
    expect(open[0]?.complete).toBe(false);
  });
});

describe("parseTokens", () => {
  it("classifies qualifiers, negation, unknown keys, bad values and words", () => {
    const kinds = parseTokens(
      "react ecosystem:npm -ecosystem:docker foo:bar -size:1mb size:abc https://x path:",
      Q,
    ).map((t) => [t.raw, t.kind, t.reason]);
    expect(kinds).toEqual([
      ["react", "text", undefined],
      ["ecosystem:npm", "qualifier", undefined],
      ["-ecosystem:docker", "qualifier", undefined],
      ["foo:bar", "invalid", "unknown"],
      ["-size:1mb", "invalid", "negation"],
      ["size:abc", "invalid", "value"],
      ["https://x", "text", undefined],
      ["path:", "text", undefined],
    ]);
  });
  it("emphasizes the key with its dash", () => {
    expect(parseTokens("-ecosystem:docker", Q)[0]?.lead).toBe("-ecosystem:");
  });
  it("treats an unclosed quote as text", () => {
    expect(parseTokens('path:"a b', Q)[0]?.kind).toBe("text");
  });
});

describe("segment", () => {
  it("n chips make n + 1 runs that tile the string", () => {
    const value = "a ecosystem:npm  b size:>1mb";
    const s = segment(value, parseTokens(value, Q), null);
    expect(s.map((x) => x.kind)).toEqual(["run", "chip", "run", "chip", "run"]);
    const r = runs(s);
    expect(r.map((x) => value.slice(x.start, x.end))).toEqual([
      "a ",
      " b ",
      "",
    ]);
  });
  it("leaves the edited token in its run", () => {
    const value = "a ecosystem:npm";
    const tokens = parseTokens(value, Q);
    const s = segment(value, tokens, tokens[1] ?? null);
    expect(s).toHaveLength(1);
  });
  it("runAt is unique at chip boundaries", () => {
    const value = "ecosystem:npm x";
    const r = runs(segment(value, parseTokens(value, Q), null));
    expect(runAt(r, 0).ordinal).toBe(0);
    expect(runAt(r, 13).ordinal).toBe(1);
  });
});

describe("removeToken", () => {
  it("takes the gap after, or before for the last token", () => {
    expect(removeToken("a ecosystem:npm b", { start: 2, end: 15 })).toEqual({
      value: "a b",
      caret: 2,
    });
    expect(removeToken("a ecosystem:npm", { start: 2, end: 15 })).toEqual({
      value: "a",
      caret: 1,
    });
    expect(removeToken("ecosystem:npm", { start: 0, end: 13 })).toEqual({
      value: "",
      caret: 0,
    });
  });
});
