import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type { JsonDetail } from "./code-input.json";

export type CodeInputMessages = {
  invalidUrl: string;
  credentialsInUrl: string;
  /** `detail` is the localized phrase from `jsonDetail`. */
  jsonError: (
    position: { line: number; column: number },
    detail: string,
  ) => string;
  /** What the JSON scanner found wrong, as a lowercase phrase that follows the position. */
  jsonDetail: (detail: JsonDetail) => string;
  formatLabel: string;
  tooLarge: string;
  /** Names the Copy control when the field has no label text: "Copy value". */
  copyNounFallback: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCodeInputMessages(): CodeInputMessages {
  const { t } = useLingui();
  return useMemo<CodeInputMessages>(
    () => ({
      invalidUrl: t({
        id: "code-input.invalid-url",
        message:
          "Enter a URL that starts with https://, for example https://registry.npmjs.org.",
        comment:
          "Validation message under a URL field when the value isn't an https URL. The URLs are examples and stay as written.",
      }),
      credentialsInUrl: t({
        id: "code-input.credentials-in-url",
        message: "Remove the username and password from the URL.",
        comment:
          "Validation message under a URL field when the URL contains a username or password.",
      }),
      jsonError: ({ line, column }, detail) =>
        t({
          id: "code-input.json-error",
          message: `Line ${line}, column ${column}: ${detail}.`,
          comment:
            "Validation message for invalid JSON. The first two placeholders are the line and column numbers of the problem. The last is a short lowercase phrase that says what is wrong, for example expected a comma.",
        }),
      jsonDetail: (detail) => {
        switch (detail) {
          case "endOfInput":
            return t({
              id: "code-input.json-detail-end-of-input",
              message: "unexpected end of input",
              comment:
                "Lowercase phrase after the line and column of a JSON error: the text stops before the JSON is complete.",
            });
          case "value":
            return t({
              id: "code-input.json-detail-value",
              message: "expected a value",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a value is missing.",
            });
          case "key":
            return t({
              id: "code-input.json-detail-key",
              message: "expected a property name in double quotes",
              comment:
                "Lowercase phrase after the line and column of a JSON error: an object key must be a quoted string.",
            });
          case "trailingComma":
            return t({
              id: "code-input.json-detail-trailing-comma",
              message: "remove the trailing comma",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a comma comes before a closing bracket or brace.",
            });
          case "colon":
            return t({
              id: "code-input.json-detail-colon",
              message: "expected a colon",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a colon is missing after an object key.",
            });
          case "comma":
            return t({
              id: "code-input.json-detail-comma",
              message: "expected a comma",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a comma is missing between items.",
            });
          case "commaOrBrace":
            return t({
              id: "code-input.json-detail-comma-or-brace",
              message: "expected a comma or a closing brace",
              comment:
                "Lowercase phrase after the line and column of a JSON error: the object isn't closed. The brace is the curly bracket character.",
            });
          case "commaOrBracket":
            return t({
              id: "code-input.json-detail-comma-or-bracket",
              message: "expected a comma or a closing bracket",
              comment:
                "Lowercase phrase after the line and column of a JSON error: the array isn't closed. The bracket is the square bracket character.",
            });
          case "extra":
            return t({
              id: "code-input.json-detail-extra",
              message: "unexpected content after the value",
              comment:
                "Lowercase phrase after the line and column of a JSON error: there is more text after the complete JSON value.",
            });
          case "unterminated":
            return t({
              id: "code-input.json-detail-unterminated",
              message: "the string isn't closed",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a string has no closing quote.",
            });
          case "control":
            return t({
              id: "code-input.json-detail-control",
              message: "control characters in a string must be escaped",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a raw control character such as a line break appears inside a string.",
            });
          case "escape":
            return t({
              id: "code-input.json-detail-escape",
              message: "invalid escape sequence",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a backslash is followed by an unsupported character.",
            });
          case "number":
            return t({
              id: "code-input.json-detail-number",
              message: "invalid number",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a number is malformed.",
            });
          case "literal":
            return t({
              id: "code-input.json-detail-literal",
              message: "unexpected character",
              comment:
                "Lowercase phrase after the line and column of a JSON error: a word that is not true, false or null.",
            });
          case "depth":
            return t({
              id: "code-input.json-detail-depth",
              message: "nested too deeply",
              comment:
                "Lowercase phrase after the line and column of a JSON error: objects or arrays are nested more than 100 levels deep.",
            });
        }
      },
      formatLabel: t({
        id: "code-input.format-label",
        message: "Format JSON",
        comment:
          "Button under a JSON field that rewrites the text with standard indentation. Format is a verb.",
      }),
      tooLarge: t({
        id: "code-input.too-large",
        message: "Too large for this field. Shorten the value.",
        comment:
          "Error shown when pasted or typed text goes past the limit of 200 lines or 100 KB.",
      }),
      copyNounFallback: t({
        id: "code-input.copy-noun-fallback",
        message: "value",
        comment:
          "Lowercase noun that completes the Copy button name when the field has no label, for example Copy value.",
      }),
    }),
    [t],
  );
}
