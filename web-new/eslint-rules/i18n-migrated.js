// Code whose user-visible text is already wrapped in the Lingui macros. `lingui/no-unlocalized-strings` is an
// error here and nowhere else, so un-migrated code keeps linting clean while migrated code cannot regress.
// Append a glob when an owner is converted; never remove one. Empty until the first owner is converted (the i18n
// library itself is all machine strings, so it is not a useful target). Tune the rule's `ignore*` options in
// eslint.config.js when the first glob is added.
/** @type {string[]} */
export const i18nMigrated = [];
