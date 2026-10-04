// Code whose user-visible text is already wrapped in the Lingui macros. `lingui/no-unlocalized-strings` is an
// error here and nowhere else, so un-migrated code keeps linting clean while migrated code cannot regress.
// Append a glob when an owner is converted; never remove one. The rule's `ignore*` options are in eslint.config.js.
/** @type {string[]} */
export const i18nMigrated = [
  "src/components/pagination/**/*.{ts,tsx}",
  "src/app/lib/api-error-copy.ts",
];
