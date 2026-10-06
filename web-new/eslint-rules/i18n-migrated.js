// Code whose user-visible text is already wrapped in the Lingui macros. `lingui/no-unlocalized-strings` is an
// error here and nowhere else, so un-migrated code keeps linting clean while migrated code cannot regress.
// Append a glob when an owner is converted; never remove one. The rule's `ignore*` options are in eslint.config.js.
/** @type {string[]} */
export const i18nMigrated = [
  "src/components/pagination/**/*.{ts,tsx}",
  "src/app/lib/api-error-copy.ts",
  // shell, navigation, command palette
  "src/components/shell/**/*.{ts,tsx}",
  "src/components/command-palette/**/*.{ts,tsx}",
  "src/components/keyboard-shortcut-sheet/**/*.{ts,tsx}",
  "src/app/layout/**/*.{ts,tsx}",
  "src/app/routes/**/*.{ts,tsx}",
  "src/app/screens/error-pages/**/*.{ts,tsx}",
  "src/app/main.tsx",
  "src/app/providers.tsx",
  "src/app/lib/auth.tsx",
  "src/app/lib/time.ts",
  "src/app/lib/timestamp.tsx",
  "src/app/lib/query-client.ts",
  // actions
  "src/components/link/**/*.{ts,tsx}",
  "src/components/kbd/**/*.{ts,tsx}",
  "src/components/copy-control/**/*.{ts,tsx}",
  "src/components/dropdown-menu/**/*.{ts,tsx}",
  "src/components/segmented-control/**/*.{ts,tsx}",
  "src/components/lens-switcher/**/*.{ts,tsx}",
  "src/components/tabs/**/*.{ts,tsx}",
  "src/components/breadcrumbs/**/*.{ts,tsx}",
  "src/components/anchor-nav/**/*.{ts,tsx}",
  // overlays
  "src/components/dialog/**/*.{ts,tsx}",
  "src/components/confirm-dialog/**/*.{ts,tsx}",
  "src/components/destructive-confirm/**/*.{ts,tsx}",
  "src/components/drawer/**/*.{ts,tsx}",
  "src/components/popover/**/*.{ts,tsx}",
  "src/components/anchored-overlay/**/*.{ts,tsx}",
  "src/components/overlay-stack/**/*.{ts,tsx}",
  "src/components/panel/**/*.{ts,tsx}",
  "src/components/wizard/**/*.{ts,tsx}",
  // data tables
  "src/components/table/**/*.{ts,tsx}",
  "src/components/data-grid/**/*.{ts,tsx}",
  "src/components/list/**/*.{ts,tsx}",
  "src/components/bulk-bar/**/*.{ts,tsx}",
  "src/components/filter-bulk/**/*.{ts,tsx}",
  "src/components/toolbar/**/*.{ts,tsx}",
  "src/components/tree-view/**/*.{ts,tsx}",
  // feedback and status
  "src/components/{empty-state,first-run-empty,inline-alert,banner,toast,inline-validation,loading-indicator,skeleton,progress-meter,count-badge,verdict-pill,severity-pill,badge,tag,chip-scoped-label}/**/*.{ts,tsx}",
  // display and layout components
  "src/components/{page-header,section-header,card,avatar,description-list,stat-tile,ecosystem-tile,code-block,timeline,log-viewer,diff-view,chart-container,governance-review}/**/*.{ts,tsx}",
  // composite form components
  "src/components/{search-field,query-input,secret-input,secret-reveal,code-input,file-upload,datetime-picker,inline-edit,form-layout,create-edit-form,settings-row,settings-inheritance}/**/*.{ts,tsx}",
  // screens
  "src/app/screens/package-browser/**/*.{ts,tsx}",
  "src/app/screens/package-detail/**/*.{ts,tsx}",
  "src/app/screens/registry-common/**/*.{ts,tsx}",
  "src/app/screens/mirrors/**/*.{ts,tsx}",
  "src/app/screens/hosted/**/*.{ts,tsx}",
  "src/app/screens/roles/**/*.{ts,tsx}",
  "src/app/screens/account/**/*.{ts,tsx}",
  "src/app/screens/governance/**/*.{ts,tsx}",
  "src/app/screens/policies/**/*.{ts,tsx}",
  "src/app/screens/security-advisories/**/*.{ts,tsx}",
  "src/app/screens/activity/**/*.{ts,tsx}",
  "src/app/screens/credentials/**/*.{ts,tsx}",
  "src/app/screens/members/**/*.{ts,tsx}",
  "src/app/screens/terraform-authorize/**/*.{ts,tsx}",
  "src/app/screens/org-members/**/*.{ts,tsx}",
  "src/app/screens/service-principals/**/*.{ts,tsx}",
  "src/app/lib/queries/members.ts",
  "src/app/lib/queries/org-members.ts",
  "src/app/lib/search-query.ts",
  "src/app/lib/cvss.ts",
  "src/app/lib/queries/activity.ts",
  // basic form controls
  "src/components/{field,textarea,number-input,numeric-stepper,combobox,multi-select,checkbox,switch,tag-input,affix-input}/**/*.{ts,tsx}",
];
