// Finds copy that was never put through the message catalog. Render the tree with
// `renderWithProviders(ui, { locale: "en-XA" })`: the pseudo-locale turns every translated message into accented
// text, so any English words left in the DOM are hardcoded, concatenated or read from a plain constant.
//
//   const { container } = renderWithProviders(<Thing />, { locale: "en-XA" });
//   expect(untranslatedText(container, { allow: [/^Fixture name$/] })).toEqual([]);

const ATTRIBUTES = [
  "aria-label",
  "aria-description",
  "aria-roledescription",
  "aria-placeholder",
  "title",
  "alt",
  "placeholder",
] as const;

export type UntranslatedOptions = {
  /** Text that is data rather than copy: fixture names, versions, identifiers the screen shows verbatim. */
  allow?: (string | RegExp)[];
};

// Pseudo-localized text always carries accented letters. Plain text that reads like a sentence or a label (a capital
// followed by lowercase letters, or two or more lowercase words) is English that bypassed the catalog.
const looksLikeEnglish = (text: string): boolean =>
  !/[^\u0000-\u007f]/.test(text) &&
  (/^[A-Z][a-z]/.test(text) || /[a-z]{2,}\s+[a-z]{2,}/.test(text));

export function untranslatedText(
  root: ParentNode,
  { allow = [] }: UntranslatedOptions = {},
): string[] {
  const found = new Set<string>();
  const check = (raw: string | null) => {
    const text = raw?.replace(/\s+/g, " ").trim();
    if (!text || !looksLikeEnglish(text)) return;
    const allowed = allow.some((rule) =>
      typeof rule === "string" ? rule === text : rule.test(text),
    );
    if (!allowed) found.add(text);
  };

  const doc = (root as Node).ownerDocument ?? (root as Document);
  const walker = doc.createTreeWalker(
    root as Node,
    NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT,
  );
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node.nodeType === Node.TEXT_NODE) {
      const tag = (node.parentElement?.tagName ?? "").toLowerCase();
      if (tag !== "style" && tag !== "script") check(node.textContent);
    } else {
      for (const name of ATTRIBUTES)
        check((node as Element).getAttribute(name));
    }
  }
  return [...found];
}
