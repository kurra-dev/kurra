import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";
import eslintConfigPrettier from "eslint-config-prettier";

import lingui from "eslint-plugin-lingui";

import kurra from "./eslint-rules/index.js";
import { i18nMigrated } from "./eslint-rules/i18n-migrated.js";

// Component source: everything the contracts' [lint] rows ask for.
const componentSource = ["src/components/**/*.{ts,tsx}"];
// Scaffolding that legitimately re-draws hosts with raw utilities: tests, state files, fixtures.
const scaffolding = [
  "src/components/**/*.test.{ts,tsx}",
  "src/components/**/*.states.tsx",
  "src/components/**/*.fixtures.ts",
  "src/components/**/*.demo.tsx",
];

export default tseslint.config(
  {
    ignores: [
      "dist",
      "dist-app",
      "src/app/routeTree.gen.ts",
      ".visual",
      "test-results",
      "playwright-report",
      "src/styles/tokens.css",
      "src/locales/**/*.js",
    ],
  },
  {
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    files: ["**/*.{ts,tsx}"],
    plugins: {
      "react-hooks": reactHooks,
      "react-refresh": reactRefresh,
      kurra,
    },
    rules: {
      // The plugin's recommended set also carries the React Compiler rules (refs, immutability, set-state-in-effect,
      // ...). The console does not use the compiler and was not written to its constraints, so only the two classic
      // rules apply.
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      "react-refresh/only-export-components": [
        "warn",
        { allowConstantExport: true },
      ],
      "kurra/no-em-dash": "error",
      "kurra/no-secret-announce": "error",
    },
  },
  {
    files: componentSource,
    plugins: { kurra },
    rules: {
      "kurra/no-dark-variant": "error",
      "kurra/no-raw-color": "error",
      "kurra/no-numeric-z": "error",
      "kurra/type-style-alone": "error",
      "kurra/no-viewport-breakpoint": "error",
      "kurra/named-container-query": "error",
      "kurra/space-scale": "error",
      "kurra/no-transform-layout": "error",
      "kurra/no-jsx-literal": "error",
      "kurra/icon-size": "error",
      "kurra/no-icon-color": "error",
      "kurra/icon-registry": "error",
      "kurra/ecosystem-glyph-scope": "error",
      "kurra/verdict-glyph-scope": "error",
      "kurra/no-fixed-position": "error",
      "kurra/no-vh": "error",
      "kurra/primary-in-header": "error",
      "kurra/no-nested-copy": "error",
      "kurra/no-secret-copy": "error",
      "kurra/solid-danger-confirm-only": "error",
      "kurra/no-split-in-footer": "error",
      "kurra/one-split-per-view": "error",
      "kurra/no-nested-table": "error",
      "kurra/icon-meaning": "error",
      "kurra/danger-last": "error",
      "kurra/no-hover-only": "error",
      "kurra/no-verdict-token-in-control": "error",
      "kurra/one-verdict-pill-per-row": "error",
      "kurra/no-container-fixed": "error",
      "kurra/no-literal-shortcut": "error",
      "kurra/field-label": "error",
      "kurra/no-secret-textarea": "error",
    },
  },
  {
    // The library never depends on the application layer.
    files: [
      "src/components/**/*.{ts,tsx}",
      "src/hooks/**/*.{ts,tsx}",
      "src/lib/**/*.{ts,tsx}",
    ],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              group: ["@/app", "@/app/*", "**/app/**"],
              message:
                "The design-system library must not import from src/app.",
            },
          ],
        },
      ],
    },
  },
  {
    // Scaffolding keeps the token, breakpoint and container rules but may use off-scale spacing and literal text.
    files: scaffolding,
    rules: {
      "kurra/space-scale": "off",
      "kurra/no-jsx-literal": "off",
      "kurra/no-transform-layout": "off",
      "kurra/no-fixed-position": "off",
      "kurra/primary-in-header": "off",
      "kurra/no-nested-copy": "off",
      "kurra/no-secret-copy": "off",
      "kurra/solid-danger-confirm-only": "off",
      "kurra/no-split-in-footer": "off",
      "kurra/one-split-per-view": "off",
      "kurra/no-nested-table": "off",
      "kurra/icon-meaning": "off",
      "kurra/danger-last": "off",
      "kurra/no-hover-only": "off",
      "kurra/no-verdict-token-in-control": "off",
      "kurra/one-verdict-pill-per-row": "off",
      "kurra/no-literal-shortcut": "off",
      "kurra/field-label": "off",
      "kurra/no-secret-textarea": "off",
    },
  },
  {
    // Gallery, tests helpers, e2e and scripts are not design-system components: only the token rules that still make sense.
    files: [
      "src/gallery/**/*.{ts,tsx}",
      "src/test/**/*.{ts,tsx}",
      "src/lib/**/*.{ts,tsx}",
      "src/hooks/**/*.{ts,tsx}",
    ],
    plugins: { kurra },
    rules: {
      "kurra/no-dark-variant": "error",
      "kurra/no-numeric-z": "error",
      "kurra/type-style-alone": "error",
    },
  },
  {
    // Files that are not fast-refresh boundaries.
    files: [
      ...scaffolding,
      "src/gallery/**/*.{ts,tsx}",
      "src/test/**/*.{ts,tsx}",
      "src/app/lib/**/*.{ts,tsx}",
    ],
    rules: { "react-refresh/only-export-components": "off" },
  },
  {
    // Lingui macro hygiene applies everywhere it can (it only fires on code that uses the macros).
    files: ["src/**/*.{ts,tsx}"],
    plugins: { lingui },
    rules: {
      "lingui/t-call-in-function": "error",
      "lingui/no-single-variables-to-translate": "error",
      "lingui/no-expression-in-message": "error",
      "lingui/no-trans-inside-trans": "error",
      "lingui/consistent-plural-format": "error",
    },
  },
  {
    // Formatting follows the active locale (src/lib/i18n/README.md): `toLocale*String` uses the browser's locale,
    // which disagrees with the app's.
    files: ["src/**/*.{ts,tsx}"],
    ignores: [
      "src/lib/i18n/**",
      "**/*.test.{ts,tsx}",
      "**/*.states.tsx",
      "**/*.fixtures.ts",
    ],
    rules: {
      "no-restricted-syntax": [
        "error",
        {
          selector:
            "CallExpression[callee.property.name=/^toLocale(Date|Time)?String$/]",
          message:
            "Use useFormat() or formatNumber() from @/lib/i18n: toLocaleString uses the browser's locale, not the app's.",
        },
      ],
    },
  },
  // The ratchet: user-visible text must go through the macros in migrated code. New paths are added to
  // eslint-rules/i18n-migrated.js as their owner is converted; the list only grows (src/lib/i18n/README.md).
  // (A flat-config block cannot have an empty `files`, so no block at all until there is something to ratchet.)
  ...(i18nMigrated.length > 0
    ? [
        {
          files: i18nMigrated,
          ignores: [
            "**/*.test.{ts,tsx}",
            "**/*.states.tsx",
            "**/*.fixtures.ts",
            "**/*.demo.tsx",
          ],
          plugins: { lingui },
          rules: {
            "lingui/no-unlocalized-strings": [
              "error",
              {
                // Code is full of identifiers, class lists and keys. Only text that reads as a sentence or a
                // label (a capital followed by a lowercase letter) is treated as copy that must be translated.
                ignore: ["^(?![A-Z][a-z])"],
                ignoreNames: [
                  "className",
                  "key",
                  "id",
                  "type",
                  "role",
                  "variant",
                  "size",
                  "data-*",
                ],
                ignoreFunctions: [
                  "warnOnce",
                  "console.*",
                  "Error",
                  "RegExp",
                  "cva",
                  "cn",
                ],
              },
            ],
          },
        },
      ]
    : []),
  {
    // The plugin itself and Node scripts: plain JavaScript.
    files: ["eslint-rules/**/*.js", "scripts/**/*.mjs"],
    languageOptions: {
      ecmaVersion: 2022,
      sourceType: "module",
      globals: { process: "readonly", console: "readonly" },
    },
  },
  eslintConfigPrettier,
);
