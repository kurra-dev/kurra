import { defineConfig } from "@lingui/cli";
import { formatter } from "@lingui/format-po";

// Tests, gallery states and fixtures use throwaway strings that are never shipped or translated.
const scaffolding = [
  "**/*.test.{ts,tsx}",
  "**/*.states.tsx",
  "**/*.fixtures.ts",
  "**/*.demo.tsx",
];

// Source copy is English, written inline with the `t` / `<Trans>` macros. Catalogs live in
// src/locales/<locale>/<catalog>.po; the locales are discovered from that directory (src/lib/i18n/catalogs.ts),
// so adding a language is dropping its folder in. See src/lib/i18n/README.md.
export default defineConfig({
  sourceLocale: "en",
  // `en-XA` is the pseudo-locale (accented, expanded English): generated from `en`, never translated by hand.
  locales: ["en", "en-XA"],
  pseudoLocale: "en-XA",
  fallbackLocales: { default: "en" },
  format: formatter({ lineNumbers: false }),
  orderBy: "messageId",
  catalogs: [
    {
      // The design-system library: components, hooks and lib never import from src/app.
      path: "<rootDir>/src/locales/{locale}/components",
      include: [
        "<rootDir>/src/components",
        "<rootDir>/src/hooks",
        "<rootDir>/src/lib",
      ],
      exclude: scaffolding,
    },
    {
      path: "<rootDir>/src/locales/{locale}/app",
      include: ["<rootDir>/src/app"],
      exclude: scaffolding,
    },
  ],
});
