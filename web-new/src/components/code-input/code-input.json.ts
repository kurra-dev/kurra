/** What the scanner found wrong. The wording lives in the messages, keyed by this code. */
export type JsonDetail =
  | "endOfInput"
  | "value"
  | "key"
  | "trailingComma"
  | "colon"
  | "comma"
  | "commaOrBrace"
  | "commaOrBracket"
  | "extra"
  | "unterminated"
  | "control"
  | "escape"
  | "number"
  | "literal"
  | "depth";

const D: { [K in JsonDetail]: K } = {
  endOfInput: "endOfInput",
  value: "value",
  key: "key",
  trailingComma: "trailingComma",
  colon: "colon",
  comma: "comma",
  commaOrBrace: "commaOrBrace",
  commaOrBracket: "commaOrBracket",
  extra: "extra",
  unterminated: "unterminated",
  control: "control",
  escape: "escape",
  number: "number",
  literal: "literal",
  depth: "depth",
};

export type JsonResult =
  | { ok: true; text: string }
  | { ok: false; line: number; column: number; detail: JsonDetail };

class JsonFail extends Error {
  constructor(
    readonly index: number,
    readonly detail: JsonDetail,
  ) {
    super(detail);
  }
}

const MAX_DEPTH = 100;
const WS = new Set([" ", "\t", "\n", "\r"]);
const DIGIT = /[0-9]/;
const NUMBER = /-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/y;

/** Scans JSON text once: reports the first error with a position, or re-emits it with two-space indent (COD-05, COD-07). */
export function scanJson(text: string): JsonResult {
  let i = 0;
  const skip = () => {
    while (i < text.length && WS.has(text[i] as string)) i += 1;
  };
  const fail = (detail: JsonDetail, at = i): never => {
    throw new JsonFail(
      at,
      i >= text.length && detail !== D.unterminated ? D.endOfInput : detail,
    );
  };

  const string = (): string => {
    const start = i;
    i += 1;
    for (;;) {
      if (i >= text.length) return fail(D.unterminated, start);
      const c = text[i] as string;
      if (c === '"') {
        i += 1;
        return text.slice(start, i);
      }
      if (c < " ") return fail(D.control);
      if (c === "\\") {
        const e = text[i + 1];
        if (e === "u") {
          if (!/^[0-9a-fA-F]{4}$/.test(text.slice(i + 2, i + 6)))
            return fail(D.escape);
          i += 6;
        } else if (e !== undefined && '"\\/bfnrt'.includes(e)) i += 2;
        else return fail(D.escape, i);
      } else i += 1;
    }
  };

  const value = (depth: number): string => {
    skip();
    const c = text[i];
    if (c === undefined) return fail(D.value);
    if (c === '"') return string();
    if (c === "{" || c === "[") {
      if (depth >= MAX_DEPTH) return fail(D.depth);
      return c === "{" ? object(depth + 1) : array(depth + 1);
    }
    if (c === "-" || DIGIT.test(c)) {
      NUMBER.lastIndex = i;
      const m = NUMBER.exec(text);
      if (!m) return fail(D.number);
      i += m[0].length;
      return m[0];
    }
    for (const word of ["true", "false", "null"]) {
      if (text.startsWith(word, i)) {
        i += word.length;
        return word;
      }
    }
    return fail(c.match(/[a-zA-Z]/) ? D.literal : D.value);
  };

  const pad = (depth: number) => "  ".repeat(depth);

  const object = (depth: number): string => {
    i += 1;
    skip();
    if (text[i] === "}") {
      i += 1;
      return "{}";
    }
    const parts: string[] = [];
    for (;;) {
      skip();
      if (text[i] === "}" && parts.length > 0) return fail(D.trailingComma);
      if (text[i] !== '"') return fail(D.key);
      const key = string();
      skip();
      if (text[i] !== ":") return fail(D.colon);
      i += 1;
      parts.push(`${pad(depth)}${key}: ${value(depth)}`);
      skip();
      const c = text[i];
      if (c === ",") {
        i += 1;
        continue;
      }
      if (c === "}") {
        i += 1;
        return `{\n${parts.join(",\n")}\n${pad(depth - 1)}}`;
      }
      return fail(c === '"' ? D.comma : D.commaOrBrace);
    }
  };

  const array = (depth: number): string => {
    i += 1;
    skip();
    if (text[i] === "]") {
      i += 1;
      return "[]";
    }
    const parts: string[] = [];
    for (;;) {
      skip();
      if (text[i] === "]" && parts.length > 0) return fail(D.trailingComma);
      parts.push(`${pad(depth)}${value(depth)}`);
      skip();
      const c = text[i];
      if (c === ",") {
        i += 1;
        continue;
      }
      if (c === "]") {
        i += 1;
        return `[\n${parts.join(",\n")}\n${pad(depth - 1)}]`;
      }
      return fail(
        c !== undefined &&
          (c === '"' || c === "{" || c === "[" || DIGIT.test(c))
          ? D.comma
          : D.commaOrBracket,
      );
    }
  };

  try {
    skip();
    if (i >= text.length) return { ok: true, text };
    const out = value(0);
    skip();
    if (i < text.length) return fail(D.extra);
    return { ok: true, text: out };
  } catch (error) {
    if (!(error instanceof JsonFail)) throw error;
    const before = text.slice(0, error.index);
    const line = before.split("\n").length;
    const column = error.index - (before.lastIndexOf("\n") + 1) + 1;
    return { ok: false, line, column, detail: error.detail };
  }
}

const encoder = new TextEncoder();
export const MAX_LINES = 200;
export const MAX_BYTES = 100 * 1024;

export const lineCount = (text: string) => text.split("\n").length;
export const byteCount = (text: string) => encoder.encode(text).length;
export const exceedsLimit = (text: string) =>
  lineCount(text) > MAX_LINES || byteCount(text) > MAX_BYTES;
