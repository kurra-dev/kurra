export type CodeInputMessages = {
  invalidUrl: string;
  credentialsInUrl: string;
  jsonError: (
    position: { line: number; column: number },
    detail: string,
  ) => string;
  formatLabel: string;
  tooLarge: string;
};

export const codeInputMessages: CodeInputMessages = {
  invalidUrl: "Enter an https:// URL. Try https://registry.npmjs.org.",
  credentialsInUrl: "Remove the username and password from the URL.",
  jsonError: ({ line, column }, detail) =>
    `Line ${line}, column ${column}: ${detail}`,
  formatLabel: "Format JSON",
  tooLarge: "Too large for this field",
};

/** Detail phrases of the JSON scanner; the message shell is `jsonError`. */
export const codeInputJsonDetails = {
  endOfInput: "unexpected end of input",
  value: "expected a value",
  key: "expected a property name in double quotes",
  trailingComma: "remove the trailing comma",
  colon: "expected a colon",
  comma: "expected a comma",
  commaOrBrace: "expected a comma or a closing brace",
  commaOrBracket: "expected a comma or a closing bracket",
  extra: "unexpected content after the value",
  unterminated: "unterminated string",
  control: "control characters in a string must be escaped",
  escape: "invalid escape sequence",
  number: "invalid number",
  literal: "unexpected character",
  depth: "nested too deeply",
} as const;
