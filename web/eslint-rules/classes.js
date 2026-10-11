// Helpers shared by the class-string rules. A "class string" is any string literal or template
// quasi: the rules are pattern checks on Tailwind tokens, cheap and deliberately conservative.

/** Split `hover:@max-cq-sm/vp:data-[state=open]:p-3` into variants and the utility, ignoring `:` inside brackets. */
export function splitToken(token) {
  const parts = [];
  let depth = 0;
  let current = "";
  for (const ch of token) {
    if (ch === "[" || ch === "(") depth++;
    if (ch === "]" || ch === ")") depth--;
    if (ch === ":" && depth === 0) {
      parts.push(current);
      current = "";
    } else current += ch;
  }
  parts.push(current);
  const utility = parts.pop() ?? "";
  return {
    variants: parts,
    utility: utility.replace(/^!/, "").replace(/!$/, ""),
  };
}

export function tokensOf(str) {
  return str
    .split(/\s+/)
    .filter(Boolean)
    .map((raw) => ({ raw, ...splitToken(raw) }));
}

/** Call `visit(text, node)` for every string literal and template quasi. */
export function onStrings(visit) {
  return {
    Literal(node) {
      if (typeof node.value === "string") visit(node.value, node);
    },
    TemplateElement(node) {
      if (node.value.cooked) visit(node.value.cooked, node);
    },
  };
}

export const TYPE_STYLES = new Set([
  "text-page",
  "text-section",
  "text-sub",
  "text-body",
  "text-body-strong",
  "text-small",
  "text-overline",
  "text-mono",
  "text-mono-small",
  "text-kbd",
  "text-kbd-lg",
  "text-crumb",
  "text-input",
  "text-input-lg",
  "text-body-tabular",
  "text-small-tabular",
  "text-small-strong",
  "text-small-strong-tabular",
  "text-body-medium",
  "text-count",
  "text-page-mono",
  "text-small-strong-mono",
  "text-mono-medium",
  "text-small-semibold",
]);
