import { createCssVariablesTheme, createHighlighterCore } from "@shikijs/core";
import type { HighlighterCore, ThemedToken } from "@shikijs/core";
import { createJavaScriptRegexEngine } from "@shikijs/engine-javascript";

import type { CodeLanguage } from "./code-block.types";

export type CodeToken = { content: string; color?: string };

const THEME = "kurra";

const LANGS: Record<
  Exclude<CodeLanguage, "text">,
  { id: string; load: () => Promise<unknown> }
> = {
  shell: {
    id: "shellscript",
    load: () => import("@shikijs/langs/shellscript"),
  },
  ini: { id: "ini", load: () => import("@shikijs/langs/ini") },
  toml: { id: "toml", load: () => import("@shikijs/langs/toml") },
  xml: { id: "xml", load: () => import("@shikijs/langs/xml") },
  json: { id: "json", load: () => import("@shikijs/langs/json") },
  yaml: { id: "yaml", load: () => import("@shikijs/langs/yaml") },
  hcl: { id: "hcl", load: () => import("@shikijs/langs/hcl") },
  docker: { id: "docker", load: () => import("@shikijs/langs/docker") },
};

let core: Promise<HighlighterCore> | null = null;
let instance: HighlighterCore | null = null;
const ready = new Set<string>();
const failed = new Set<string>();
const pending = new Map<string, Promise<void>>();

const highlighter = () => {
  core ??= createHighlighterCore({
    themes: [
      createCssVariablesTheme({
        name: THEME,
        variablePrefix: "--syn-",
        fontStyle: false,
      }),
    ],
    langs: [],
    engine: createJavaScriptRegexEngine(),
  }).then((h) => (instance = h));
  return core;
};

/** Loads the engine and one grammar. Resolves when highlighting for `language` is available (or has failed). */
export function preloadCodeHighlighter(language: CodeLanguage): Promise<void> {
  if (language === "text" || ready.has(language) || failed.has(language)) {
    return Promise.resolve();
  }
  let job = pending.get(language);
  if (!job) {
    const def = LANGS[language];
    job = highlighter()
      .then((h) => h.loadLanguage(def.load() as Promise<never>))
      .then(() => {
        ready.add(language);
      })
      .catch(() => {
        failed.add(language);
      })
      .finally(() => {
        pending.delete(language);
      });
    pending.set(language, job);
  }
  return job;
}

export const isHighlighterReady = (language: CodeLanguage): boolean =>
  language === "text" || ready.has(language) || failed.has(language);

/** Tokens per line, or null while the grammar is loading (or for plain text). */
export function tokenizeCode(
  code: string,
  language: CodeLanguage,
): CodeToken[][] | null {
  if (language === "text" || !instance || !ready.has(language)) return null;
  try {
    const lines: ThemedToken[][] = instance.codeToTokensBase(code, {
      lang: LANGS[language].id,
      theme: THEME,
    });
    return lines.map((line) =>
      line.map((t) => ({ content: t.content, color: t.color })),
    );
  } catch {
    return null;
  }
}
